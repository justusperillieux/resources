package handoff_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"
	lifecycle "github.com/justusperillieux/lifecycle"
	lifecyclehandoff "github.com/justusperillieux/lifecycle/handoff"

	resources "github.com/justusperillieux/resources"
	"github.com/justusperillieux/resources/backend/bolt"
	resourcehandoff "github.com/justusperillieux/resources/handoff"
)

// FR-RES-15
func TestEncodeRejectsTamperedDigest(t *testing.T) {
	artifact, err := resourcehandoff.Encode(testGrant(time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	artifact.Data[0] ^= 0xff

	if _, err := resourcehandoff.Decode(artifact); !errors.Is(err, lifecycle.ErrIntegrity) {
		t.Fatalf("Decode error = %v, want %v", err, lifecycle.ErrIntegrity)
	}
}

// FR-RES-15
func TestGrantMediaType(t *testing.T) {
	const want = "application/vnd.justusperillieux.resource-grant+json"
	if resourcehandoff.MediaType != want {
		t.Fatalf("MediaType = %q, want %q", resourcehandoff.MediaType, want)
	}
	artifact, err := resourcehandoff.Encode(testGrant(time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	if artifact.MediaType != want || artifact.Version != 1 {
		t.Fatalf("artifact media type %q version %d, want %q version 1", artifact.MediaType, artifact.Version, want)
	}
}

// FR-RES-15
func TestDecodeWrapsGrantCause(t *testing.T) {
	malformed, err := lifecyclehandoff.NewArtifact(resourcehandoff.MediaType, 1, []byte("{"), map[string]string{"grant_id": "grant"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resourcehandoff.Decode(malformed)
	var syntaxErr *json.SyntaxError
	if !errors.Is(err, resourcehandoff.ErrInvalidGrant) || !errors.As(err, &syntaxErr) {
		t.Fatalf("Decode(malformed JSON) error = %v, want ErrInvalidGrant wrapping *json.SyntaxError", err)
	}

	badExpiry, err := lifecyclehandoff.NewArtifact(resourcehandoff.MediaType, 1, []byte(`{"expires_at":"tomorrow"}`), map[string]string{"grant_id": "grant"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = resourcehandoff.Decode(badExpiry)
	var parseErr *time.ParseError
	if !errors.Is(err, resourcehandoff.ErrInvalidGrant) || !errors.As(err, &parseErr) {
		t.Fatalf("Decode(invalid expiry) error = %v, want ErrInvalidGrant wrapping *time.ParseError", err)
	}
}

// FR-RES-16
func TestExporterRejectsRightsEscalation(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	claim := createClaim(t, store, []resources.Right{resources.RightUse}, time.Now().Add(time.Hour))
	exporter := resourcehandoff.Exporter{Claims: store, Grants: store, Clock: fixedClock{at: time.Now()}}

	_, err := exporter.Export(ctx, resourcehandoff.TransferSource{
		ClaimID: claim.ID,
		To:      "bob",
		Rights:  []resources.Right{resources.RightConfigure},
	})
	if !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("Export error = %v, want %v", err, resources.ErrClaimConflict)
	}
}

// FR-RES-16
func TestExporterRequiresCurrentTransferRight(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	claim := createClaim(t, store, []resources.Right{resources.RightUse}, time.Now().Add(time.Hour))
	exporter := resourcehandoff.Exporter{Claims: store, Grants: store, Clock: fixedClock{at: time.Now()}}

	_, err := exporter.Export(ctx, resourcehandoff.TransferSource{
		ClaimID: claim.ID,
		To:      "bob",
		Rights:  []resources.Right{resources.RightUse},
	})
	if !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("Export error = %v, want ErrClaimConflict", err)
	}
}

// FR-RES-16
func TestExporterBindsGrantToActiveClaim(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour).UTC()
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	now := time.Now()
	exporter := resourcehandoff.Exporter{Claims: store, Grants: store, Clock: fixedClock{at: now}}

	artifact, err := exporter.Export(ctx, resourcehandoff.TransferSource{
		ClaimID: "claim-1",
		To:      "bob",
		Rights:  []resources.Right{resources.RightUse},
	})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := resourcehandoff.Decode(artifact)
	if err != nil {
		t.Fatal(err)
	}
	if grant.ID == "" || grant.ID != resourcehandoff.NonceID(grant.Nonce) {
		t.Fatalf("grant ID = %q nonce = %x, want ID bound to nonce", grant.ID, grant.Nonce)
	}
	if grant.ClaimID != "claim-1" || grant.From != "alice" || grant.To != "bob" || grant.Fence != 7 || !grant.ExpiresAt.Equal(expires) {
		t.Fatalf("grant = %+v, want active claim owner/fence/expiry", grant)
	}
	if !sameRights(grant.Rights, []resources.Right{resources.RightUse}) {
		t.Fatalf("grant rights = %v, want use only", grant.Rights)
	}
}

// FR-RES-16
func TestExporterTreatsTypedNilOptionalClockAsDefault(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, time.Now().Add(time.Hour))
	var clock *fixedClock
	exporter := resourcehandoff.Exporter{Claims: store, Grants: store, Clock: clock}

	if _, err := exporter.Export(ctx, resourcehandoff.TransferSource{
		ClaimID: "claim-1",
		To:      "bob",
		Rights:  []resources.Right{resources.RightUse},
	}); err != nil {
		t.Fatalf("Export() error = %v", err)
	}
}

// FR-RES-18, NFR-RES-05
func TestAdoptConsumesGrantOnce(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	artifact, err := resourcehandoff.Encode(grant)
	if err != nil {
		t.Fatal(err)
	}
	adopter := resourcehandoff.Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}

	first, err := adopter.Adopt(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	if first.Owner != "bob" || !sameRights(first.Rights, []resources.Right{resources.RightUse}) {
		t.Fatalf("Adopt claim = %+v, want bob with use right", first)
	}
	if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resourcehandoff.ErrGrantConsumed) {
		t.Fatalf("second Adopt error = %v, want %v", err, resourcehandoff.ErrGrantConsumed)
	}
}

// FR-RES-18
func TestAdoptedFiniteRightsCannotBeHandedOffAgain(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	artifact, err := resourcehandoff.Encode(grant)
	if err != nil {
		t.Fatal(err)
	}
	clock := fixedClock{at: time.Now()}
	if _, err := (resourcehandoff.Adopter{Grants: store, Clock: clock}).Adopt(ctx, artifact); err != nil {
		t.Fatal(err)
	}

	_, err = (resourcehandoff.Exporter{Claims: store, Grants: store, Clock: clock}).Export(ctx, resourcehandoff.TransferSource{
		ClaimID: "claim-1",
		To:      "carol",
		Rights:  []resources.Right{resources.RightUse},
	})
	if !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("second Export error = %v, want ErrClaimConflict", err)
	}
}

// FR-RES-17
func TestGrantStoreIssueRequiresCurrentTransferRight(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse}, expires)

	if err := store.Issue(ctx, testGrant(expires)); !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("Issue error = %v, want ErrClaimConflict", err)
	}
}

// FR-RES-18, NFR-RES-05
func TestAdoptRejectsWrongRecipientAndNonce(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}

	t.Run("recipient", func(t *testing.T) {
		wrong := grant
		wrong.To = "mallory"
		artifact, err := resourcehandoff.Encode(wrong)
		if err != nil {
			t.Fatal(err)
		}
		adopter := resourcehandoff.Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}
		if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resources.ErrClaimConflict) {
			t.Fatalf("Adopt error = %v, want %v", err, resources.ErrClaimConflict)
		}
	})

	t.Run("fence", func(t *testing.T) {
		wrong := grant
		wrong.Fence = 8
		artifact, err := resourcehandoff.Encode(wrong)
		if err != nil {
			t.Fatal(err)
		}
		adopter := resourcehandoff.Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}
		if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resources.ErrStaleFence) {
			t.Fatalf("Adopt error = %v, want %v", err, resources.ErrStaleFence)
		}
	})

	t.Run("nonce", func(t *testing.T) {
		wrong := grant
		wrong.Nonce[0] ^= 0xff
		artifact, err := resourcehandoff.Encode(wrong)
		if errors.Is(err, resourcehandoff.ErrInvalidGrant) {
			return
		}
		adopter := resourcehandoff.Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}
		if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resourcehandoff.ErrInvalidGrant) {
			t.Fatalf("Adopt error = %v, want %v", err, resourcehandoff.ErrInvalidGrant)
		}
	})
}

// FR-RES-18
func TestAdoptRejectsExpiredGrant(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	artifact, err := resourcehandoff.Encode(grant)
	if err != nil {
		t.Fatal(err)
	}
	adopter := resourcehandoff.Adopter{Grants: store, Clock: fixedClock{at: expires}}

	if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resourcehandoff.ErrGrantExpired) {
		t.Fatalf("Adopt error = %v, want %v", err, resourcehandoff.ErrGrantExpired)
	}
}

// FR-RES-19
func TestProtocolTransfersThroughLifecycleTransport(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	clock := fixedClock{at: time.Now()}
	transport := &recordingTransport{}
	protocol, err := resourcehandoff.NewProtocol(
		resourcehandoff.Exporter{Claims: store, Grants: store, Clock: clock},
		transport,
		resourcehandoff.Adopter{Grants: store, Clock: clock},
	)
	if err != nil {
		t.Fatal(err)
	}

	claim, receipt, err := protocol.Transfer(ctx, resourcehandoff.TransferSource{
		ClaimID: "claim-1",
		To:      "bob",
		Rights:  []resources.Right{resources.RightUse},
	})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Owner != "bob" || receipt.ArtifactID == "" || receipt.Location != "memory" {
		t.Fatalf("Transfer = (%+v,%+v), want bob and memory receipt", claim, receipt)
	}
	if transport.sends != 1 || transport.receives != 1 {
		t.Fatalf("transport calls = send:%d receive:%d, want 1 each", transport.sends, transport.receives)
	}
}

func openStore(t *testing.T) *bolt.ClaimStore {
	t.Helper()
	store, err := bolt.Open(t.TempDir()+"/claims.db", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	})
	return store
}

func createClaim(t *testing.T, store resources.ClaimStore, rights []resources.Right, expires time.Time) resources.Claim {
	t.Helper()
	claim, err := store.Create(context.Background(), resources.Claim{
		ID:             "claim-1",
		ResourceID:     "resource-1",
		Owner:          "alice",
		Rights:         rights,
		Fence:          7,
		LeaseExpiresAt: expires,
		State:          resources.ClaimActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func testGrant(expires time.Time) resourcehandoff.Grant {
	nonce := [16]byte{1, 2, 3, 4}
	return resourcehandoff.Grant{
		ID:        resourcehandoff.NonceID(nonce),
		ClaimID:   "claim-1",
		From:      "alice",
		To:        "bob",
		Rights:    []resources.Right{resources.RightUse},
		Fence:     coordination.FencingToken(7),
		ExpiresAt: expires,
		Nonce:     nonce,
	}
}

func sameRights(got, want []resources.Right) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type fixedClock struct {
	at time.Time
}

func (clock fixedClock) Now() time.Time {
	return clock.at
}

type recordingTransport struct {
	artifact lifecyclehandoff.Artifact
	sends    int
	receives int
}

func (transport *recordingTransport) Send(_ context.Context, artifact lifecyclehandoff.Artifact) (lifecyclehandoff.Receipt, error) {
	transport.sends++
	transport.artifact = artifact.Clone()
	return lifecyclehandoff.Receipt{ArtifactID: artifact.ID, Location: "memory"}, nil
}

func (transport *recordingTransport) Receive(_ context.Context, receipt lifecyclehandoff.Receipt) (lifecyclehandoff.Artifact, error) {
	transport.receives++
	if receipt.ArtifactID != transport.artifact.ID {
		return lifecyclehandoff.Artifact{}, lifecycle.ErrIntegrity
	}
	return transport.artifact.Clone(), nil
}
