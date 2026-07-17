package bolt

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	coordination "github.com/justusschock/go-distributed-coordination"
	resources "github.com/justusschock/go-resources"
	bbolt "go.etcd.io/bbolt"
)

const claimVersion uint64 = 1

var (
	claimsBucket           = []byte("claims")
	activeByResourceBucket = []byte("active_by_resource")
	fenceByResourceBucket  = []byte("fence_by_resource")
)

type ClaimStore struct {
	db *bbolt.DB
}

type storedClaim struct {
	Version uint64          `json:"version"`
	Claim   resources.Claim `json:"claim"`
}

func Open(path string, timeout time.Duration) (*ClaimStore, error) {
	if path == "" {
		return nil, fmt.Errorf("resources bolt: path is empty")
	}
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("resources bolt: open: %w", err)
	}
	store := &ClaimStore{db: db}
	if err := db.Update(func(tx *bbolt.Tx) error {
		for _, name := range [][]byte{claimsBucket, activeByResourceBucket, fenceByResourceBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("resources bolt: create buckets: %w", err)
	}
	return store, nil
}

func (store *ClaimStore) Close() error {
	return store.db.Close()
}

func (store *ClaimStore) Create(ctx context.Context, claim resources.Claim) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if err := validateClaim(claim); err != nil {
		return resources.Claim{}, err
	}

	err := store.db.Update(func(tx *bbolt.Tx) error {
		claims := tx.Bucket(claimsBucket)
		active := tx.Bucket(activeByResourceBucket)
		fences := tx.Bucket(fenceByResourceBucket)
		if claims.Get(claimKey(claim.ID)) != nil {
			return fmt.Errorf("%w: claim %q already exists", resources.ErrClaimConflict, claim.ID)
		}
		if activeID := active.Get(resourceKey(claim.ResourceID)); activeID != nil {
			return fmt.Errorf("%w: resource %q is active under claim %q", resources.ErrClaimConflict, claim.ResourceID, activeID)
		}
		maxFence, err := decodeFence(fences.Get(resourceKey(claim.ResourceID)))
		if err != nil {
			return err
		}
		if claim.Fence <= maxFence {
			return fmt.Errorf("%w: resource %q fence %d is not greater than %d", resources.ErrStaleFence, claim.ResourceID, claim.Fence, maxFence)
		}

		claim.Revision = 1
		encoded, err := encodeClaim(claim)
		if err != nil {
			return err
		}
		if err := claims.Put(claimKey(claim.ID), encoded); err != nil {
			return err
		}
		if err := active.Put(resourceKey(claim.ResourceID), claimKey(claim.ID)); err != nil {
			return err
		}
		return fences.Put(resourceKey(claim.ResourceID), encodeFence(claim.Fence))
	})
	if err != nil {
		return resources.Claim{}, err
	}
	return cloneClaim(claim), nil
}

func (store *ClaimStore) Get(ctx context.Context, id resources.ClaimID) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if id == "" {
		return resources.Claim{}, fmt.Errorf("%w: claim ID is empty", resources.ErrInvalidClaim)
	}

	var claim resources.Claim
	err := store.db.View(func(tx *bbolt.Tx) error {
		encoded := tx.Bucket(claimsBucket).Get(claimKey(id))
		if encoded == nil {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
		}
		var err error
		claim, err = decodeClaim(encoded)
		return err
	})
	if err != nil {
		return resources.Claim{}, err
	}
	return claim, nil
}

func (store *ClaimStore) ActiveForResource(ctx context.Context, resourceID resources.ResourceID) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if resourceID == "" {
		return resources.Claim{}, fmt.Errorf("%w: resource ID is empty", resources.ErrInvalidClaim)
	}

	var claim resources.Claim
	err := store.db.View(func(tx *bbolt.Tx) error {
		id := tx.Bucket(activeByResourceBucket).Get(resourceKey(resourceID))
		if id == nil {
			return fmt.Errorf("%w: active claim for resource %q", resources.ErrClaimNotFound, resourceID)
		}
		encoded := tx.Bucket(claimsBucket).Get(id)
		if encoded == nil {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
		}
		var err error
		claim, err = decodeClaim(encoded)
		return err
	})
	if err != nil {
		return resources.Claim{}, err
	}
	return claim, nil
}

func (store *ClaimStore) Transfer(ctx context.Context, request resources.TransferRequest) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if err := validateTransfer(request); err != nil {
		return resources.Claim{}, err
	}

	var claim resources.Claim
	err := store.db.Update(func(tx *bbolt.Tx) error {
		claims := tx.Bucket(claimsBucket)
		encoded := claims.Get(claimKey(request.ClaimID))
		if encoded == nil {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotFound, request.ClaimID)
		}
		var err error
		claim, err = decodeClaim(encoded)
		if err != nil {
			return err
		}
		if claim.State != resources.ClaimActive || !claim.LeaseExpiresAt.After(request.At) {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, request.ClaimID)
		}
		if request.Fence != claim.Fence {
			return fmt.Errorf("%w: claim %q has fence %d, got %d", resources.ErrStaleFence, request.ClaimID, claim.Fence, request.Fence)
		}
		if request.From != claim.Owner {
			return fmt.Errorf("%w: claim %q is owned by %q", resources.ErrClaimConflict, request.ClaimID, claim.Owner)
		}
		if !rightsSubset(request.Rights, claim.Rights) {
			return fmt.Errorf("%w: transferred rights are not owned by %q", resources.ErrClaimConflict, claim.Owner)
		}

		claim.Owner = request.To
		claim.Rights = slices.Clone(request.Rights)
		claim.Revision++
		updated, err := encodeClaim(claim)
		if err != nil {
			return err
		}
		return claims.Put(claimKey(claim.ID), updated)
	})
	if err != nil {
		return resources.Claim{}, err
	}
	return cloneClaim(claim), nil
}

func (store *ClaimStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" || fence == 0 || at.IsZero() {
		return fmt.Errorf("%w: release requires claim ID, fence, and time", resources.ErrInvalidClaim)
	}

	expired := false
	err := store.db.Update(func(tx *bbolt.Tx) error {
		claims := tx.Bucket(claimsBucket)
		encoded := claims.Get(claimKey(id))
		if encoded == nil {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
		}
		claim, err := decodeClaim(encoded)
		if err != nil {
			return err
		}
		if claim.State != resources.ClaimActive {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
		}
		claimExpired := !claim.LeaseExpiresAt.After(at)
		if fence != claim.Fence {
			if claimExpired {
				return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
			}
			return fmt.Errorf("%w: claim %q has fence %d, got %d", resources.ErrStaleFence, id, claim.Fence, fence)
		}

		expired = claimExpired
		claim.State = resources.ClaimReleased
		claim.Revision++
		updated, err := encodeClaim(claim)
		if err != nil {
			return err
		}
		if err := claims.Put(claimKey(id), updated); err != nil {
			return err
		}
		return tx.Bucket(activeByResourceBucket).Delete(resourceKey(claim.ResourceID))
	})
	if err != nil {
		return err
	}
	if expired {
		return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
	}
	return nil
}

func encodeClaim(claim resources.Claim) ([]byte, error) {
	encoded, err := json.Marshal(storedClaim{Version: claimVersion, Claim: claim})
	if err != nil {
		return nil, fmt.Errorf("resources bolt: encode claim %q: %w", claim.ID, err)
	}
	return encoded, nil
}

func decodeClaim(encoded []byte) (resources.Claim, error) {
	var stored storedClaim
	if err := json.Unmarshal(encoded, &stored); err != nil {
		return resources.Claim{}, fmt.Errorf("resources bolt: decode claim: %w", err)
	}
	if stored.Version != claimVersion {
		return resources.Claim{}, fmt.Errorf("%w: claim version %d", resources.ErrUnsupportedStoreVersion, stored.Version)
	}
	return stored.Claim, nil
}

func decodeFence(encoded []byte) (coordination.FencingToken, error) {
	if encoded == nil {
		return 0, nil
	}
	if len(encoded) != 8 {
		return 0, fmt.Errorf("resources bolt: invalid fence encoding")
	}
	return coordination.FencingToken(binary.BigEndian.Uint64(encoded)), nil
}

func encodeFence(fence coordination.FencingToken) []byte {
	encoded := make([]byte, 8)
	binary.BigEndian.PutUint64(encoded, uint64(fence))
	return encoded
}

func validateClaim(claim resources.Claim) error {
	if claim.ID == "" || claim.ResourceID == "" || claim.Owner == "" || claim.Fence == 0 || claim.LeaseExpiresAt.IsZero() {
		return fmt.Errorf("%w: ID, resource ID, owner, fence, and expiry are required", resources.ErrInvalidClaim)
	}
	if claim.State != resources.ClaimActive {
		return fmt.Errorf("%w: state must be %q", resources.ErrInvalidClaim, resources.ClaimActive)
	}
	if claim.Revision != 0 {
		return fmt.Errorf("%w: revision must be zero", resources.ErrInvalidClaim)
	}
	if !validRights(claim.Rights) {
		return fmt.Errorf("%w: rights must be nonempty, unique, and known", resources.ErrInvalidClaim)
	}
	return nil
}

func validateTransfer(request resources.TransferRequest) error {
	if request.ClaimID == "" || request.From == "" || request.To == "" || request.From == request.To || request.Fence == 0 || request.At.IsZero() {
		return fmt.Errorf("%w: transfer requires claim ID, distinct owners, fence, and time", resources.ErrInvalidClaim)
	}
	if !validRights(request.Rights) {
		return fmt.Errorf("%w: rights must be nonempty, unique, and known", resources.ErrInvalidClaim)
	}
	return nil
}

func validRights(rights []resources.Right) bool {
	if len(rights) == 0 {
		return false
	}
	seen := make(map[resources.Right]struct{}, len(rights))
	for _, right := range rights {
		if !knownRight(right) {
			return false
		}
		if _, exists := seen[right]; exists {
			return false
		}
		seen[right] = struct{}{}
	}
	return true
}

func knownRight(right resources.Right) bool {
	switch right {
	case resources.RightUse, resources.RightConfigure, resources.RightRelease, resources.RightTransfer:
		return true
	default:
		return false
	}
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

func claimKey(id resources.ClaimID) []byte {
	return []byte(id)
}

func resourceKey(id resources.ResourceID) []byte {
	return []byte(id)
}

func cloneClaim(claim resources.Claim) resources.Claim {
	claim.Rights = slices.Clone(claim.Rights)
	return claim
}

var _ resources.ClaimStore = (*ClaimStore)(nil)
