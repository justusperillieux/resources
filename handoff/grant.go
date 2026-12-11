package handoff

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"
	lifecycle "github.com/justusperillieux/lifecycle"
	lifecyclehandoff "github.com/justusperillieux/lifecycle/handoff"

	resources "github.com/justusperillieux/resources"
)

const (
	// MediaType is the media type of grant artifacts.
	MediaType    = "application/vnd.justusperillieux.resource-grant+json"
	mediaVersion = uint64(1)
)

// Sentinel errors of this package; test for them with errors.Is.
var (
	// ErrInvalidGrant reports a malformed grant, artifact or collaborator.
	ErrInvalidGrant = errors.New("resources handoff: invalid grant")
	// ErrGrantConsumed reports a grant that has already been adopted.
	ErrGrantConsumed = errors.New("resources handoff: grant consumed")
	// ErrGrantExpired reports a grant whose expiry has passed.
	ErrGrantExpired = errors.New("resources handoff: grant expired")
)

// Grant is a single-use offer to move claim ClaimID from owner From to owner
// To with Rights. Fence and ExpiresAt are the claim's fence and lease expiry
// when the grant was issued. ID is the hexadecimal Nonce, a random 16-byte
// value that binds the grant to its recipient.
type Grant struct {
	ID        string
	ClaimID   resources.ClaimID
	From      string
	To        string
	Rights    []resources.Right
	Fence     coordination.FencingToken
	ExpiresAt time.Time
	Nonce     [16]byte
}

// TransferSource asks an Exporter to hand claim ClaimID to owner To with
// Rights.
type TransferSource struct {
	ClaimID resources.ClaimID
	To      string
	Rights  []resources.Right
}

// GrantStore records issued grants and consumes them exactly once.
//
// Issue stores a grant after checking, atomically, that its claim is active
// with the grant's owner, fence and lease expiry and holds RightTransfer and
// every granted right.
//
// Consume, given the grant ID, its binding, fence and the current time,
// checks the binding and fence, that neither the grant nor the claim has
// expired, and again that the claim is active with the grant's owner, fence
// and rights. It then moves the claim to the grant's recipient with the
// granted rights and marks the grant consumed, all atomically. It returns an
// error wrapping ErrGrantConsumed for a grant that was already consumed and
// ErrGrantExpired for an expired one.
//
// Implementations are safe for concurrent use.
type GrantStore interface {
	Issue(context.Context, Grant) error
	Consume(context.Context, string, string, coordination.FencingToken, time.Time) (resources.Claim, error)
}

// Exporter issues grants for claims; it implements the lifecycle handoff
// Exporter for TransferSource. Claims and Grants are required; a nil Clock
// means the system clock.
type Exporter struct {
	Claims resources.ClaimStore
	Grants GrantStore
	Clock  resources.Clock
}

// Adopter consumes grants; it implements the lifecycle handoff Adopter for
// resources.Claim. Grants is required; a nil Clock means the system clock.
type Adopter struct {
	Grants GrantStore
	Clock  resources.Clock
}

type encodedGrant struct {
	ID        string            `json:"id"`
	ClaimID   resources.ClaimID `json:"claim_id"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Rights    []resources.Right `json:"rights"`
	Fence     uint64            `json:"fence"`
	ExpiresAt string            `json:"expires_at"`
	Nonce     string            `json:"nonce"`
}

// Export issues a grant for source and returns it as an artifact. The
// claim must be active and unexpired, owned by someone other than
// source.To, hold RightTransfer and every requested right. Export returns
// an error wrapping ErrInvalidGrant for a nil collaborator or an incomplete
// source, resources.ErrClaimNotActive for an inactive or expired claim,
// resources.ErrClaimConflict for missing rights, or the store's error.
func (exporter Exporter) Export(ctx context.Context, source TransferSource) (lifecyclehandoff.Artifact, error) {
	if isNilCollaborator(exporter.Claims) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: nil claim store", ErrInvalidGrant)
	}
	if isNilCollaborator(exporter.Grants) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: nil grant store", ErrInvalidGrant)
	}
	if source.ClaimID == "" || source.To == "" || !validRights(source.Rights) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: transfer source requires claim, recipient, and rights", ErrInvalidGrant)
	}

	now := now(exporter.Clock)
	claim, err := exporter.Claims.Get(ctx, source.ClaimID)
	if err != nil {
		return lifecyclehandoff.Artifact{}, err
	}
	if claim.State != resources.ClaimActive || !claim.LeaseExpiresAt.After(now) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: %q", resources.ErrClaimNotActive, source.ClaimID)
	}
	if claim.Owner == source.To {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: source and recipient owner are equal", ErrInvalidGrant)
	}
	if !slices.Contains(claim.Rights, resources.RightTransfer) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: claim %q lacks transfer right", resources.ErrClaimConflict, source.ClaimID)
	}
	if !rightsSubset(source.Rights, claim.Rights) {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: requested rights are not owned by %q", resources.ErrClaimConflict, claim.Owner)
	}

	nonce, err := randomNonce()
	if err != nil {
		return lifecyclehandoff.Artifact{}, err
	}
	grant := Grant{
		ID:        NonceID(nonce),
		ClaimID:   claim.ID,
		From:      claim.Owner,
		To:        source.To,
		Rights:    slices.Clone(source.Rights),
		Fence:     claim.Fence,
		ExpiresAt: claim.LeaseExpiresAt.UTC(),
		Nonce:     nonce,
	}
	if err := exporter.Grants.Issue(ctx, grant); err != nil {
		return lifecyclehandoff.Artifact{}, err
	}
	return Encode(grant)
}

// Adopt decodes the grant in artifact, rejects it with ErrGrantExpired if
// it has expired and otherwise consumes it, returning the claim as it now
// belongs to the recipient. A grant can be adopted only once.
func (adopter Adopter) Adopt(ctx context.Context, artifact lifecyclehandoff.Artifact) (resources.Claim, error) {
	if isNilCollaborator(adopter.Grants) {
		return resources.Claim{}, fmt.Errorf("%w: nil grant store", ErrInvalidGrant)
	}
	grant, err := Decode(artifact)
	if err != nil {
		return resources.Claim{}, err
	}
	at := now(adopter.Clock)
	if !grant.ExpiresAt.After(at) {
		return resources.Claim{}, fmt.Errorf("%w: %q", ErrGrantExpired, grant.ID)
	}
	return adopter.Grants.Consume(ctx, grant.ID, consumeBinding(grant), grant.Fence, at)
}

// Encode validates grant and encodes it as an artifact with MediaType,
// version 1 and the grant ID as metadata "grant_id". It returns an error
// wrapping ErrInvalidGrant for an invalid grant.
func Encode(grant Grant) (lifecyclehandoff.Artifact, error) {
	if err := validateGrant(grant); err != nil {
		return lifecyclehandoff.Artifact{}, err
	}
	data, err := json.Marshal(encodedGrant{
		ID:        grant.ID,
		ClaimID:   grant.ClaimID,
		From:      grant.From,
		To:        grant.To,
		Rights:    slices.Clone(grant.Rights),
		Fence:     uint64(grant.Fence),
		ExpiresAt: grant.ExpiresAt.UTC().Format(time.RFC3339Nano),
		Nonce:     hex.EncodeToString(grant.Nonce[:]),
	})
	if err != nil {
		return lifecyclehandoff.Artifact{}, fmt.Errorf("%w: encode: %w", ErrInvalidGrant, err)
	}
	return lifecyclehandoff.NewArtifact(MediaType, mediaVersion, data, map[string]string{"grant_id": grant.ID})
}

// Decode validates artifact and decodes the grant it carries. It returns
// the lifecycle error for an incomplete or tampered artifact, an error
// wrapping lifecycle.ErrInvalidArtifact for another media type or version,
// and ErrInvalidGrant for a malformed
// or invalid grant or a grant ID that does not match the metadata.
func Decode(artifact lifecyclehandoff.Artifact) (Grant, error) {
	if err := artifact.Validate(); err != nil {
		return Grant{}, err
	}
	if artifact.MediaType != MediaType || artifact.Version != mediaVersion {
		return Grant{}, fmt.Errorf("%w: media type %q version %d", lifecycle.ErrInvalidArtifact, artifact.MediaType, artifact.Version)
	}

	var encoded encodedGrant
	if err := json.Unmarshal(artifact.Data, &encoded); err != nil {
		return Grant{}, fmt.Errorf("%w: decode: %w", ErrInvalidGrant, err)
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, encoded.ExpiresAt)
	if err != nil {
		return Grant{}, fmt.Errorf("%w: invalid expiry: %w", ErrInvalidGrant, err)
	}
	nonceBytes, err := hex.DecodeString(encoded.Nonce)
	if err != nil || len(nonceBytes) != 16 {
		return Grant{}, fmt.Errorf("%w: invalid nonce", ErrInvalidGrant)
	}
	var nonce [16]byte
	copy(nonce[:], nonceBytes)
	grant := Grant{
		ID:        encoded.ID,
		ClaimID:   encoded.ClaimID,
		From:      encoded.From,
		To:        encoded.To,
		Rights:    slices.Clone(encoded.Rights),
		Fence:     coordination.FencingToken(encoded.Fence),
		ExpiresAt: expiresAt.UTC(),
		Nonce:     nonce,
	}
	if artifact.Metadata["grant_id"] != grant.ID {
		return Grant{}, fmt.Errorf("%w: metadata grant ID mismatch", ErrInvalidGrant)
	}
	if err := validateGrant(grant); err != nil {
		return Grant{}, err
	}
	return grant, nil
}

// NonceID returns the grant ID for nonce: its lowercase hexadecimal form.
func NonceID(nonce [16]byte) string {
	return hex.EncodeToString(nonce[:])
}

// ConsumeBindingForStore returns the binding that a GrantStore compares in
// Consume: it ties the grant to its recipient and nonce. It returns an
// error wrapping ErrInvalidGrant for an invalid grant.
func ConsumeBindingForStore(grant Grant) (string, error) {
	if err := validateGrant(grant); err != nil {
		return "", err
	}
	return consumeBinding(grant), nil
}

func validateGrant(grant Grant) error {
	if grant.ID == "" || grant.ClaimID == "" || grant.From == "" || grant.To == "" || grant.From == grant.To || grant.Fence == 0 || grant.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: ID, claim, owners, fence, and expiry are required", ErrInvalidGrant)
	}
	if grant.ID != NonceID(grant.Nonce) {
		return fmt.Errorf("%w: grant ID is not bound to nonce", ErrInvalidGrant)
	}
	if !validRights(grant.Rights) {
		return fmt.Errorf("%w: rights must be nonempty, unique, and known", ErrInvalidGrant)
	}
	return nil
}

func consumeBinding(grant Grant) string {
	return grant.To + "\x00" + NonceID(grant.Nonce)
}

func randomNonce() ([16]byte, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nonce, fmt.Errorf("%w: nonce: %w", ErrInvalidGrant, err)
	}
	return nonce, nil
}

func now(clock resources.Clock) time.Time {
	if isNilCollaborator(clock) {
		return time.Now()
	}
	return clock.Now()
}

func validRights(rights []resources.Right) bool {
	if len(rights) == 0 {
		return false
	}
	seen := make(map[resources.Right]struct{}, len(rights))
	for _, right := range rights {
		switch right {
		case resources.RightUse, resources.RightConfigure, resources.RightRelease, resources.RightTransfer:
		default:
			return false
		}
		if _, exists := seen[right]; exists {
			return false
		}
		seen[right] = struct{}{}
	}
	return true
}

func rightsSubset(requested, owned []resources.Right) bool {
	available := make(map[resources.Right]struct{}, len(owned))
	for _, right := range owned {
		available[right] = struct{}{}
	}
	for _, right := range requested {
		if _, exists := available[right]; !exists {
			return false
		}
	}
	return true
}

func isNilCollaborator(collaborator any) bool {
	if collaborator == nil {
		return true
	}
	value := reflect.ValueOf(collaborator)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}
