package memory

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"

	resources "github.com/justusperillieux/resources"
)

// ClaimStore is an in-memory resources.ClaimStore for tests and single
// processes. Its contents are lost when the process exits. It is safe for
// concurrent use.
type ClaimStore struct {
	mu       sync.RWMutex
	claims   map[resources.ClaimID]resources.Claim
	active   map[resources.ResourceID]resources.ClaimID
	maxFence map[resources.ResourceID]coordination.FencingToken
}

// NewClaimStore returns an empty ClaimStore.
func NewClaimStore() *ClaimStore {
	return &ClaimStore{
		claims:   make(map[resources.ClaimID]resources.Claim),
		active:   make(map[resources.ResourceID]resources.ClaimID),
		maxFence: make(map[resources.ResourceID]coordination.FencingToken),
	}
}

// Create implements resources.ClaimStore. The claim must be active, with
// revision 0 and a non-empty set of unique, known rights.
func (store *ClaimStore) Create(ctx context.Context, claim resources.Claim) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if err := validateClaim(claim); err != nil {
		return resources.Claim{}, err
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.claims[claim.ID]; exists {
		return resources.Claim{}, fmt.Errorf("%w: %w: claim %q already exists", resources.ErrClaimConflict, resources.ErrClaimIDConflict, claim.ID)
	}
	if activeID, exists := store.active[claim.ResourceID]; exists {
		return resources.Claim{}, fmt.Errorf("%w: %w: resource %q is active under claim %q", resources.ErrClaimConflict, resources.ErrResourceOccupied, claim.ResourceID, activeID)
	}
	if claim.Fence <= store.maxFence[claim.ResourceID] {
		return resources.Claim{}, fmt.Errorf("%w: resource %q fence %d is not greater than %d", resources.ErrStaleFence, claim.ResourceID, claim.Fence, store.maxFence[claim.ResourceID])
	}

	claim.Revision = 1
	stored := cloneClaim(claim)
	store.claims[claim.ID] = stored
	store.active[claim.ResourceID] = claim.ID
	store.maxFence[claim.ResourceID] = claim.Fence
	return cloneClaim(stored), nil
}

// Get implements resources.ClaimStore.
func (store *ClaimStore) Get(ctx context.Context, id resources.ClaimID) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if id == "" {
		return resources.Claim{}, fmt.Errorf("%w: claim ID is empty", resources.ErrInvalidClaim)
	}

	store.mu.RLock()
	defer store.mu.RUnlock()
	claim, exists := store.claims[id]
	if !exists {
		return resources.Claim{}, fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
	}
	return cloneClaim(claim), nil
}

// ActiveForResource implements resources.ClaimStore.
func (store *ClaimStore) ActiveForResource(ctx context.Context, resourceID resources.ResourceID) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if resourceID == "" {
		return resources.Claim{}, fmt.Errorf("%w: resource ID is empty", resources.ErrInvalidClaim)
	}

	store.mu.RLock()
	defer store.mu.RUnlock()
	id, exists := store.active[resourceID]
	if !exists {
		return resources.Claim{}, fmt.Errorf("%w: active claim for resource %q", resources.ErrClaimNotFound, resourceID)
	}
	claim, exists := store.claims[id]
	if !exists {
		return resources.Claim{}, fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
	}
	return cloneClaim(claim), nil
}

// Transfer implements resources.ClaimStore.
func (store *ClaimStore) Transfer(ctx context.Context, request resources.TransferRequest) (resources.Claim, error) {
	if err := ctx.Err(); err != nil {
		return resources.Claim{}, err
	}
	if err := validateTransfer(request); err != nil {
		return resources.Claim{}, err
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	claim, exists := store.claims[request.ClaimID]
	if !exists {
		return resources.Claim{}, fmt.Errorf("%w: %q", resources.ErrClaimNotFound, request.ClaimID)
	}
	if claim.State != resources.ClaimActive || !claim.LeaseExpiresAt.After(request.At) {
		return resources.Claim{}, fmt.Errorf("%w: %q", resources.ErrClaimNotActive, request.ClaimID)
	}
	if request.Fence != claim.Fence {
		return resources.Claim{}, fmt.Errorf("%w: claim %q has fence %d, got %d", resources.ErrStaleFence, request.ClaimID, claim.Fence, request.Fence)
	}
	if request.From != claim.Owner {
		return resources.Claim{}, fmt.Errorf("%w: claim %q is owned by %q", resources.ErrClaimConflict, request.ClaimID, claim.Owner)
	}
	if !slices.Contains(claim.Rights, resources.RightTransfer) {
		return resources.Claim{}, fmt.Errorf("%w: claim %q lacks transfer right", resources.ErrClaimConflict, request.ClaimID)
	}
	if !rightsSubset(request.Rights, claim.Rights) {
		return resources.Claim{}, fmt.Errorf("%w: transferred rights are not owned by %q", resources.ErrClaimConflict, claim.Owner)
	}

	claim.Owner = request.To
	claim.Rights = slices.Clone(request.Rights)
	claim.Revision++
	store.claims[claim.ID] = claim
	return cloneClaim(claim), nil
}

// Release implements resources.ClaimStore.
func (store *ClaimStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" || fence == 0 || at.IsZero() {
		return fmt.Errorf("%w: release requires claim ID, fence, and time", resources.ErrInvalidClaim)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	claim, exists := store.claims[id]
	if !exists {
		return fmt.Errorf("%w: %q", resources.ErrClaimNotFound, id)
	}
	if claim.State != resources.ClaimActive {
		return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
	}
	expired := !claim.LeaseExpiresAt.After(at)
	if fence != claim.Fence {
		if expired {
			return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
		}
		return fmt.Errorf("%w: claim %q has fence %d, got %d", resources.ErrStaleFence, id, claim.Fence, fence)
	}

	claim.State = resources.ClaimReleased
	claim.Revision++
	store.claims[id] = claim
	delete(store.active, claim.ResourceID)
	if expired {
		return fmt.Errorf("%w: %q", resources.ErrClaimNotActive, id)
	}
	return nil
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

func cloneClaim(claim resources.Claim) resources.Claim {
	claim.Rights = slices.Clone(claim.Rights)
	return claim
}

var _ resources.ClaimStore = (*ClaimStore)(nil)
