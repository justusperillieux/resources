package resources_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	coordination "github.com/justusschock/go-distributed-coordination"
	resources "github.com/justusschock/go-resources"
	"github.com/justusschock/go-resources/backend/memory"
)

func TestAllocatorConcurrentAllocationCreatesOneActiveClaim(t *testing.T) {
	store := memory.NewClaimStore()
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 9}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(20, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}

	start := make(chan struct{})
	requests := []resources.AllocationRequest{
		{ClaimID: "claim-one", Owner: "owner-one", Resource: resources.Request{}, Rights: []resources.Right{resources.RightUse}, TTL: time.Minute},
		{ClaimID: "claim-two", Owner: "owner-two", Resource: resources.Request{}, Rights: []resources.Right{resources.RightUse}, TTL: time.Minute},
	}
	results := make(chan allocationResult, len(requests))
	var callers sync.WaitGroup
	for _, request := range requests {
		callers.Add(1)
		go func(request resources.AllocationRequest) {
			defer callers.Done()
			<-start
			claim, allocateErr := allocator.Allocate(context.Background(), request)
			results <- allocationResult{claim: claim, err: allocateErr}
		}(request)
	}
	close(start)
	callers.Wait()
	close(results)

	var winner resources.Claim
	successes := 0
	conflicts := 0
	for result := range results {
		if result.err == nil {
			successes++
			winner = result.claim
			continue
		}
		if errors.Is(result.err, resources.ErrClaimConflict) {
			conflicts++
			continue
		}
		t.Fatalf("Allocate() unexpected error = %v", result.err)
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("Allocate() successes = %d, conflicts = %d, want 1 each", successes, conflicts)
	}

	active, err := store.ActiveForResource(context.Background(), "resource-one")
	if err != nil {
		t.Fatalf("ActiveForResource() error = %v", err)
	}
	if active.ID != winner.ID {
		t.Fatalf("active claim = %q, winner = %q", active.ID, winner.ID)
	}
	if winner.Fence != 10 && winner.Fence != 11 {
		t.Fatalf("winner Fence = %d, want 10 or 11", winner.Fence)
	}

	acquires, leases := backend.snapshot()
	if len(acquires) != 2 {
		t.Fatalf("Acquire() calls = %d, want 2", len(acquires))
	}
	for _, acquire := range acquires {
		if acquire.Key != "resources/resource-one" || !acquire.Wait || acquire.TTL != time.Minute {
			t.Fatalf("Acquire() request = %+v, want resource key, Wait true, one-minute TTL", acquire)
		}
	}
	if releasedCount(leases) != 1 {
		t.Fatalf("released leases after conflict = %d, want 1", releasedCount(leases))
	}

	if err := allocator.Release(context.Background(), winner.ID); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if releasedCount(leases) != 2 {
		t.Fatalf("released leases after winner release = %d, want 2", releasedCount(leases))
	}
	released, err := store.Get(context.Background(), winner.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if released.State != resources.ClaimReleased || released.Revision != 2 {
		t.Fatalf("released claim = %+v, want released revision 2", released)
	}
}

func TestAllocatorReleasePersistsBeforeReleasingLease(t *testing.T) {
	store := &releaseOrderingStore{ClaimStore: memory.NewClaimStore()}
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 20}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(20, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}
	claim, err := allocator.Allocate(context.Background(), resources.AllocationRequest{
		ClaimID: "claim",
		Owner:   "owner",
		Rights:  []resources.Right{resources.RightUse},
		TTL:     time.Minute,
	})
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	_, leases := backend.snapshot()
	if len(leases) != 1 {
		t.Fatalf("leases = %d, want 1", len(leases))
	}
	leases[0].beforeRelease = func() {
		stored, getErr := store.Get(context.Background(), claim.ID)
		if getErr != nil {
			t.Errorf("Get() during lease release error = %v", getErr)
			return
		}
		if stored.State != resources.ClaimReleased {
			t.Errorf("claim state during lease release = %q, want released", stored.State)
		}
	}

	if err := allocator.Release(context.Background(), claim.ID); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if store.releaseAt != time.Unix(20, 0) {
		t.Fatalf("store Release() time = %v, want fixed clock time", store.releaseAt)
	}
}

func TestAllocatorValidatesDependenciesAndRequests(t *testing.T) {
	validInventory := singleResourceInventory()
	validStore := memory.NewClaimStore()
	validBackend := &allocatorBackend{now: time.Unix(10, 0)}
	for name, build := range map[string]func() error{
		"nil inventory": func() error {
			_, err := resources.NewAllocator(nil, validStore, validBackend, nil)
			return err
		},
		"nil store": func() error {
			_, err := resources.NewAllocator(validInventory, nil, validBackend, nil)
			return err
		},
		"nil backend": func() error {
			_, err := resources.NewAllocator(validInventory, validStore, nil, nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := build(); !errors.Is(err, resources.ErrInvalidAllocator) {
				t.Fatalf("NewAllocator() error = %v, want ErrInvalidAllocator", err)
			}
		})
	}

	allocator, err := resources.NewAllocator(validInventory, validStore, validBackend, nil)
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}
	requests := map[string]resources.AllocationRequest{
		"empty claim ID":   {Owner: "owner", Rights: []resources.Right{resources.RightUse}, TTL: time.Minute},
		"empty owner":      {ClaimID: "claim", Rights: []resources.Right{resources.RightUse}, TTL: time.Minute},
		"empty rights":     {ClaimID: "claim", Owner: "owner", TTL: time.Minute},
		"duplicate rights": {ClaimID: "claim", Owner: "owner", Rights: []resources.Right{resources.RightUse, resources.RightUse}, TTL: time.Minute},
		"unknown right":    {ClaimID: "claim", Owner: "owner", Rights: []resources.Right{"admin"}, TTL: time.Minute},
		"zero TTL":         {ClaimID: "claim", Owner: "owner", Rights: []resources.Right{resources.RightUse}},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			if _, err := allocator.Allocate(context.Background(), request); !errors.Is(err, resources.ErrInvalidClaim) {
				t.Fatalf("Allocate() error = %v, want ErrInvalidClaim", err)
			}
		})
	}
	acquires, _ := validBackend.snapshot()
	if len(acquires) != 0 {
		t.Fatalf("Acquire() calls for invalid requests = %d, want 0", len(acquires))
	}
	if err := allocator.Release(context.Background(), ""); !errors.Is(err, resources.ErrInvalidClaim) {
		t.Fatalf("Release() error = %v, want ErrInvalidClaim", err)
	}
}

type allocationResult struct {
	claim resources.Claim
	err   error
}

type staticInventory struct {
	descriptors []resources.Descriptor
}

func singleResourceInventory() staticInventory {
	return staticInventory{descriptors: []resources.Descriptor{{
		ID:       "resource-one",
		Kind:     "device",
		Provider: "test",
		State:    resources.StateAvailable,
	}}}
}

func (inventory staticInventory) List(context.Context) ([]resources.Descriptor, error) {
	return inventory.descriptors, nil
}

func (inventory staticInventory) Get(_ context.Context, id resources.ResourceID) (resources.Descriptor, error) {
	for _, descriptor := range inventory.descriptors {
		if descriptor.ID == id {
			return descriptor, nil
		}
	}
	return resources.Descriptor{}, resources.ErrResourceNotFound
}

type fixedClock struct {
	now time.Time
}

func (clock fixedClock) Now() time.Time {
	return clock.now
}

type allocatorBackend struct {
	mu        sync.Mutex
	now       time.Time
	nextToken coordination.FencingToken
	requests  []coordination.AcquireRequest
	leases    []*allocatorLease
}

func (backend *allocatorBackend) Acquire(_ context.Context, request coordination.AcquireRequest) (coordination.Lease, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.nextToken++
	lease := &allocatorLease{info: coordination.LeaseInfo{
		Key:        request.Key,
		Owner:      request.Owner,
		Token:      backend.nextToken,
		AcquiredAt: backend.now,
		ExpiresAt:  backend.now.Add(request.TTL),
	}}
	backend.requests = append(backend.requests, request)
	backend.leases = append(backend.leases, lease)
	return lease, nil
}

func (backend *allocatorBackend) snapshot() ([]coordination.AcquireRequest, []*allocatorLease) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]coordination.AcquireRequest(nil), backend.requests...), append([]*allocatorLease(nil), backend.leases...)
}

type allocatorLease struct {
	mu            sync.Mutex
	info          coordination.LeaseInfo
	released      bool
	beforeRelease func()
	done          chan struct{}
}

func (lease *allocatorLease) Info() coordination.LeaseInfo {
	return lease.info
}

func (lease *allocatorLease) Done() <-chan struct{} {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.done == nil {
		lease.done = make(chan struct{})
	}
	return lease.done
}

func (lease *allocatorLease) Renew(context.Context, time.Duration) (coordination.LeaseInfo, error) {
	return lease.info, nil
}

func (lease *allocatorLease) Release(context.Context) error {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.beforeRelease != nil {
		lease.beforeRelease()
	}
	lease.released = true
	if lease.done != nil {
		close(lease.done)
		lease.done = nil
	}
	return nil
}

func releasedCount(leases []*allocatorLease) int {
	released := 0
	for _, lease := range leases {
		lease.mu.Lock()
		if lease.released {
			released++
		}
		lease.mu.Unlock()
	}
	return released
}

type releaseOrderingStore struct {
	resources.ClaimStore
	releaseAt time.Time
}

func (store *releaseOrderingStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	store.releaseAt = at
	return store.ClaimStore.Release(ctx, id, fence, at)
}
