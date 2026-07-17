package resources

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	coordination "github.com/justusschock/go-distributed-coordination"
)

const leaseCleanupTimeout = 5 * time.Second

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

	allocator.mu.Lock()
	defer allocator.mu.Unlock()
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
		cleanupCtx, cancel := leaseCleanupContext(ctx)
		defer cancel()
		if releaseErr := lease.Release(cleanupCtx); releaseErr != nil && !errors.Is(releaseErr, coordination.ErrLeaseLost) {
			return Claim{}, errors.Join(err, fmt.Errorf("resources: release unpersisted claim lease: %w", releaseErr))
		}
		return Claim{}, err
	}

	allocator.leases[claim.ID] = lease
	return claim, nil
}

func (allocator *Allocator) Release(ctx context.Context, id ClaimID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("%w: claim ID is empty", ErrInvalidClaim)
	}

	allocator.mu.Lock()
	defer allocator.mu.Unlock()
	lease := allocator.leases[id]
	claim, err := allocator.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if claim.State == ClaimActive {
		if err := allocator.store.Release(ctx, id, claim.Fence, allocator.clock.Now()); err != nil {
			return err
		}
	} else if lease == nil {
		return fmt.Errorf("%w: %q", ErrClaimNotActive, id)
	}

	if lease == nil {
		return nil
	}
	cleanupCtx, cancel := leaseCleanupContext(ctx)
	defer cancel()
	if err := lease.Release(cleanupCtx); err != nil && !errors.Is(err, coordination.ErrLeaseLost) {
		return fmt.Errorf("resources: release coordination lease for claim %q: %w", id, err)
	}
	if allocator.leases[id] == lease {
		delete(allocator.leases, id)
	}
	return nil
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
