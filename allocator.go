package resources

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	coordination "github.com/justusschock/go-distributed-coordination"
)

type AllocationRequest struct {
	ClaimID  ClaimID
	Owner    string
	Resource Request
	Rights   []Right
	TTL      time.Duration
}

type Allocator struct {
	inventory Inventory
	store     ClaimStore
	backend   coordination.Backend
	clock     Clock

	mu     sync.Mutex
	leases map[ClaimID]coordination.Lease
}

func NewAllocator(inventory Inventory, store ClaimStore, backend coordination.Backend, clock Clock) (*Allocator, error) {
	if inventory == nil || store == nil || backend == nil {
		return nil, fmt.Errorf("%w: inventory, claim store, and coordination backend are required", ErrInvalidAllocator)
	}
	if clock == nil {
		clock = realClock{}
	}
	return &Allocator{
		inventory: inventory,
		store:     store,
		backend:   backend,
		clock:     clock,
		leases:    make(map[ClaimID]coordination.Lease),
	}, nil
}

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

	info := lease.Info()
	claim, err := allocator.store.Create(ctx, Claim{
		ID:             request.ClaimID,
		ResourceID:     ranked.Descriptor.ID,
		Owner:          request.Owner,
		Rights:         request.Rights,
		Fence:          info.Token,
		LeaseExpiresAt: info.ExpiresAt,
		State:          ClaimActive,
	})
	if err != nil {
		if releaseErr := lease.Release(context.Background()); releaseErr != nil {
			return Claim{}, errors.Join(err, fmt.Errorf("resources: release unpersisted claim lease: %w", releaseErr))
		}
		return Claim{}, err
	}

	allocator.mu.Lock()
	allocator.leases[claim.ID] = lease
	allocator.mu.Unlock()
	return claim, nil
}

func (allocator *Allocator) Release(ctx context.Context, id ClaimID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("%w: claim ID is empty", ErrInvalidClaim)
	}
	claim, err := allocator.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := allocator.store.Release(ctx, id, claim.Fence, allocator.clock.Now()); err != nil {
		return err
	}

	allocator.mu.Lock()
	lease := allocator.leases[id]
	allocator.mu.Unlock()
	if lease == nil {
		return nil
	}
	if err := lease.Release(ctx); err != nil {
		return fmt.Errorf("resources: release coordination lease for claim %q: %w", id, err)
	}
	allocator.mu.Lock()
	if allocator.leases[id] == lease {
		delete(allocator.leases, id)
	}
	allocator.mu.Unlock()
	return nil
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
