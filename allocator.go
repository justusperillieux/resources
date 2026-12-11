package resources

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"
)

const (
	leaseCleanupTimeout    = 5 * time.Second
	leaseWatcherRetryDelay = 10 * time.Millisecond
)

// AllocationRequest asks an Allocator for a claim with the caller-chosen
// ClaimID, held by Owner with Rights, on a resource matching Resource. TTL
// is the lifetime of the coordination lease behind the claim.
type AllocationRequest struct {
	ClaimID  ClaimID
	Owner    string
	Resource Request
	Rights   []Right
	TTL      time.Duration
}

// Allocator selects resources from an inventory and claims them under a
// coordination lease and a durable claim. While a claim's lease is held,
// the Allocator keeps it; when the lease ends, it releases the claim in the
// store. An Allocator is safe for concurrent use.
type Allocator struct {
	inventory Inventory
	store     ClaimStore
	backend   coordination.Backend
	clock     Clock

	mu     sync.Mutex
	leases map[ClaimID]*trackedLease
}

type trackedLease struct {
	claim Claim
	lease coordination.Lease
}

// NewAllocator returns an Allocator over inventory, store and the
// coordination backend. It returns an error wrapping ErrInvalidAllocator if
// any of them is nil, including a typed nil. A nil clock means the system
// clock.
func NewAllocator(inventory Inventory, store ClaimStore, backend coordination.Backend, clock Clock) (*Allocator, error) {
	if nilLike(inventory) || nilLike(store) || nilLike(backend) {
		return nil, fmt.Errorf("%w: inventory, claim store, and coordination backend are required", ErrInvalidAllocator)
	}
	if nilLike(clock) {
		clock = realClock{}
	}
	return &Allocator{
		inventory: inventory,
		store:     store,
		backend:   backend,
		clock:     clock,
		leases:    make(map[ClaimID]*trackedLease),
	}, nil
}

func nilLike(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

// Allocate selects a resource with Select, waits for its coordination lease
// under the key "resources/<resource ID>" and persists an active claim with
// the lease's fencing token and expiry. If the resource is still occupied
// by a claim whose lease has expired, that claim is released first. If the
// claim cannot be persisted, the lease is released again and the error is
// returned, joined with any release error.
//
// Allocate returns an error wrapping ErrInvalidClaim for a request without
// claim ID, owner, positive TTL or a non-empty set of unique, known rights;
// otherwise it returns the error of Select, the backend or the store.
// Cancelling ctx stops the wait for the lease.
func (allocator *Allocator) Allocate(ctx context.Context, request AllocationRequest) (Claim, error) {
	if err := ctx.Err(); err != nil {
		return Claim{}, err
	}
	if err := validateAllocation(request); err != nil {
		return Claim{}, err
	}

	ranked, err := Select(ctx, allocator.inventory, request.Resource)
	if err != nil {
		return Claim{}, err
	}
	lease, err := allocator.backend.Acquire(ctx, coordination.AcquireRequest{
		Key:   "resources/" + string(ranked.Descriptor.ID),
		Owner: request.Owner,
		TTL:   request.TTL,
		Wait:  true,
	})
	if err != nil {
		return Claim{}, err
	}

	allocator.mu.Lock()
	defer allocator.mu.Unlock()
	info := lease.Info()
	claim, err := allocator.createClaim(ctx, Claim{
		ID:             request.ClaimID,
		ResourceID:     ranked.Descriptor.ID,
		Owner:          request.Owner,
		Rights:         request.Rights,
		Fence:          info.Token,
		LeaseExpiresAt: info.ExpiresAt,
		State:          ClaimActive,
	})
	if err != nil {
		cleanupCtx, cancel := leaseCleanupContext(ctx)
		defer cancel()
		if releaseErr := lease.Release(cleanupCtx); releaseErr != nil && !errors.Is(releaseErr, coordination.ErrLeaseLost) {
			return Claim{}, errors.Join(err, fmt.Errorf("resources: release unpersisted claim lease: %w", releaseErr))
		}
		return Claim{}, err
	}

	record := &trackedLease{claim: claim, lease: lease}
	allocator.leases[claim.ID] = record
	go allocator.watchLease(claim.ID, record)
	return claim, nil
}

// Release releases the claim in the store first and then its coordination
// lease, which is released even if ctx is cancelled, within a bounded
// timeout. It returns an error wrapping ErrInvalidClaim for an empty ID and
// the store's error for an unknown claim. It returns ErrClaimNotActive if
// the claim is not active and this Allocator holds no lease for it, or if
// the claim's lease had already expired; such a claim is still released and
// its lease cleaned up. A failed lease release is reported and may be
// retried by calling Release again.
func (allocator *Allocator) Release(ctx context.Context, id ClaimID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("%w: claim ID is empty", ErrInvalidClaim)
	}

	allocator.mu.Lock()
	defer allocator.mu.Unlock()
	record := allocator.leases[id]
	claim, err := allocator.store.Get(ctx, id)
	if err != nil {
		return err
	}
	var semanticErr error
	if claim.State == ClaimActive {
		if err := allocator.store.Release(ctx, id, claim.Fence, allocator.clock.Now()); err != nil {
			if !errors.Is(err, ErrClaimNotActive) {
				return err
			}
			semanticErr = err
		}
	} else if record == nil {
		return fmt.Errorf("%w: %q", ErrClaimNotActive, id)
	}

	if record == nil {
		return semanticErr
	}
	cleanupCtx, cancel := leaseCleanupContext(ctx)
	defer cancel()
	if err := record.lease.Release(cleanupCtx); err != nil && !errors.Is(err, coordination.ErrLeaseLost) {
		cleanupErr := fmt.Errorf("resources: release coordination lease for claim %q: %w", id, err)
		return errors.Join(semanticErr, cleanupErr)
	}
	if allocator.leases[id] == record {
		delete(allocator.leases, id)
	}
	return semanticErr
}

func (allocator *Allocator) createClaim(ctx context.Context, claim Claim) (Claim, error) {
	created, err := allocator.store.Create(ctx, claim)
	if !errors.Is(err, ErrResourceOccupied) {
		return created, err
	}

	at := allocator.clock.Now()
	active, activeErr := allocator.store.ActiveForResource(ctx, claim.ResourceID)
	if activeErr != nil || active.LeaseExpiresAt.After(at) {
		return Claim{}, err
	}
	releaseErr := allocator.store.Release(ctx, active.ID, active.Fence, at)
	if releaseErr != nil && !errors.Is(releaseErr, ErrClaimNotActive) {
		return Claim{}, errors.Join(err, releaseErr)
	}
	return allocator.store.Create(ctx, claim)
}

func (allocator *Allocator) watchLease(id ClaimID, record *trackedLease) {
	<-record.lease.Done()

	ctx, cancel := context.WithTimeout(context.Background(), leaseCleanupTimeout)
	defer cancel()
	for {
		allocator.mu.Lock()
		if allocator.leases[id] != record {
			allocator.mu.Unlock()
			return
		}
		err := allocator.store.Release(ctx, id, record.claim.Fence, allocator.clock.Now())
		if err == nil || errors.Is(err, ErrClaimNotActive) {
			delete(allocator.leases, id)
			allocator.mu.Unlock()
			return
		}
		allocator.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-time.After(leaseWatcherRetryDelay):
		}
	}
}

func leaseCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), leaseCleanupTimeout)
}

func validateAllocation(request AllocationRequest) error {
	if request.ClaimID == "" || request.Owner == "" || request.TTL <= 0 {
		return fmt.Errorf("%w: claim ID, owner, and positive TTL are required", ErrInvalidClaim)
	}
	if !validAllocationRights(request.Rights) {
		return fmt.Errorf("%w: rights must be nonempty, unique, and known", ErrInvalidClaim)
	}
	return nil
}

func validAllocationRights(rights []Right) bool {
	if len(rights) == 0 {
		return false
	}
	seen := make(map[Right]struct{}, len(rights))
	for _, right := range rights {
		switch right {
		case RightUse, RightConfigure, RightRelease, RightTransfer:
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

type realClock struct{}

func (realClock) Now() time.Time {
	return time.Now()
}
