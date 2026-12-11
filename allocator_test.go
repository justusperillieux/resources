package resources_test

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"

	resources "github.com/justusperillieux/resources"
	"github.com/justusperillieux/resources/backend/memory"
)

// FR-RES-10, NFR-RES-01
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

// FR-RES-11
func TestAllocatorDoesNotReclaimExpiredClaimForDuplicateClaimID(t *testing.T) {
	ctx := context.Background()
	store := memory.NewClaimStore()
	for _, claim := range []resources.Claim{
		{
			ID:             "duplicate",
			ResourceID:     "resource-other",
			Owner:          "owner-other",
			Rights:         []resources.Right{resources.RightUse},
			Fence:          1,
			LeaseExpiresAt: time.Unix(100, 0),
			State:          resources.ClaimActive,
		},
		{
			ID:             "expired",
			ResourceID:     "resource-one",
			Owner:          "owner-expired",
			Rights:         []resources.Right{resources.RightUse},
			Fence:          2,
			LeaseExpiresAt: time.Unix(20, 0),
			State:          resources.ClaimActive,
		},
	} {
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create(%q) error = %v", claim.ID, err)
		}
	}
	backend := &allocatorBackend{now: time.Unix(30, 0), nextToken: 2}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(30, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}

	_, err = allocator.Allocate(ctx, resources.AllocationRequest{
		ClaimID: "duplicate",
		Owner:   "new-owner",
		Rights:  []resources.Right{resources.RightUse},
		TTL:     time.Minute,
	})
	if !errors.Is(err, resources.ErrClaimIDConflict) {
		t.Fatalf("Allocate() error = %v, want ErrClaimIDConflict", err)
	}
	expired, err := store.Get(ctx, "expired")
	if err != nil {
		t.Fatalf("Get(expired) error = %v", err)
	}
	if expired.State != resources.ClaimActive {
		t.Fatalf("expired conflicting claim state = %q, want active", expired.State)
	}
}

// FR-RES-12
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

// FR-RES-09, FR-RES-10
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

// FR-RES-09
func TestAllocatorRejectsTypedNilDependencies(t *testing.T) {
	validInventory := singleResourceInventory()
	validStore := memory.NewClaimStore()
	validBackend := &allocatorBackend{now: time.Now()}
	var nilInventory *staticInventory
	var nilStore *memory.ClaimStore
	var nilBackend *allocatorBackend

	tests := map[string]func() error{
		"inventory": func() error {
			_, err := resources.NewAllocator(nilInventory, validStore, validBackend, nil)
			return err
		},
		"store": func() error {
			_, err := resources.NewAllocator(validInventory, nilStore, validBackend, nil)
			return err
		},
		"backend": func() error {
			_, err := resources.NewAllocator(validInventory, validStore, nilBackend, nil)
			return err
		},
	}
	for name, build := range tests {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("NewAllocator() panicked for typed-nil %s: %v", name, recovered)
				}
			}()
			if err := build(); !errors.Is(err, resources.ErrInvalidAllocator) {
				t.Fatalf("NewAllocator() error = %v, want ErrInvalidAllocator", err)
			}
		})
	}
}

// FR-RES-09
func TestAllocatorDefaultsTypedNilClock(t *testing.T) {
	store := &releaseOrderingStore{ClaimStore: memory.NewClaimStore()}
	backend := &allocatorBackend{now: time.Now()}
	var clock *panicNilClock
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, clock)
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
	if err := allocator.Release(context.Background(), claim.ID); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if store.releaseAt.IsZero() {
		t.Fatal("Release() used a zero clock time")
	}
}

// FR-RES-12, NFR-RES-01
func TestAllocatorSerializesLeasePublicationWithRelease(t *testing.T) {
	previousProcs := runtime.GOMAXPROCS(1)
	t.Cleanup(func() { runtime.GOMAXPROCS(previousProcs) })

	store := newBlockingCreateStore()
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 30}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(20, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}

	allocated := make(chan allocationResult, 1)
	go func() {
		claim, allocateErr := allocator.Allocate(context.Background(), resources.AllocationRequest{
			ClaimID: "claim",
			Owner:   "owner",
			Rights:  []resources.Right{resources.RightUse},
			TTL:     time.Minute,
		})
		allocated <- allocationResult{claim: claim, err: allocateErr}
	}()
	<-store.created

	releaseStarted := make(chan struct{})
	released := make(chan error, 1)
	go func() {
		close(releaseStarted)
		released <- allocator.Release(context.Background(), "claim")
	}()
	<-releaseStarted
	runtime.Gosched()
	close(store.allowCreateReturn)

	result := <-allocated
	if result.err != nil {
		t.Fatalf("Allocate() error = %v", result.err)
	}
	if err := <-released; err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if store.releasedBeforeCreateReturn.Load() {
		t.Fatal("Allocate() resumed after its durable claim had already been released")
	}
	_, leases := backend.snapshot()
	if releasedCount(leases) != 1 {
		t.Fatalf("released leases = %d, want 1", releasedCount(leases))
	}
}

// FR-RES-12, NFR-RES-06
func TestAllocatorRetriesLeaseCleanupAfterDurableRelease(t *testing.T) {
	cleanupErr := errors.New("temporary coordination failure")
	store := memory.NewClaimStore()
	backend := &allocatorBackend{
		now:           time.Unix(10, 0),
		nextToken:     40,
		releaseErrors: []error{cleanupErr, nil},
	}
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

	if err := allocator.Release(context.Background(), claim.ID); !errors.Is(err, cleanupErr) {
		t.Fatalf("first Release() error = %v, want cleanup error", err)
	}
	stored, err := store.Get(context.Background(), claim.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != resources.ClaimReleased {
		t.Fatalf("claim state after failed cleanup = %q, want released", stored.State)
	}

	if err := allocator.Release(context.Background(), claim.ID); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}
	_, leases := backend.snapshot()
	attempts := leases[0].releaseAttemptsSnapshot()
	if len(attempts) != 2 {
		t.Fatalf("lease Release() calls = %d, want 2", len(attempts))
	}
	for index, attempt := range attempts {
		if !attempt.hasDeadline || attempt.canceled {
			t.Fatalf("lease Release() attempt %d context = %+v, want bounded and uncanceled", index+1, attempt)
		}
	}
}

// FR-RES-11, NFR-RES-06
func TestAllocatorBoundsFailedPersistenceCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &cancelingCreateStore{ClaimStore: memory.NewClaimStore(), cancel: cancel}
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 50}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(20, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}
	if _, err := allocator.Allocate(ctx, resources.AllocationRequest{
		ClaimID: "claim",
		Owner:   "owner",
		Rights:  []resources.Right{resources.RightUse},
		TTL:     time.Minute,
	}); !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("Allocate() error = %v, want ErrClaimConflict", err)
	}

	_, leases := backend.snapshot()
	attempts := leases[0].releaseAttemptsSnapshot()
	if len(attempts) != 1 {
		t.Fatalf("lease Release() calls = %d, want 1", len(attempts))
	}
	if !attempts[0].hasDeadline || attempts[0].canceled {
		t.Fatalf("lease Release() context = %+v, want bounded and independent of caller cancellation", attempts[0])
	}
}

// FR-RES-13
func TestAllocatorLeaseLossReclaimsExpiredClaim(t *testing.T) {
	clock := newMutableClock(time.Unix(20, 0))
	store := newReleaseNotifyingStore()
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 60}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, clock)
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
	clock.Set(claim.LeaseExpiresAt)
	_, leases := backend.snapshot()
	leases[0].lose()

	select {
	case <-store.releaseCalled:
	case <-time.After(time.Second):
		t.Fatal("lease loss did not trigger claim reclamation")
	}
	stored, err := store.Get(context.Background(), claim.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != resources.ClaimReleased || stored.Revision != 2 {
		t.Fatalf("claim after lease loss = %+v, want released revision 2", stored)
	}
	if _, err := store.ActiveForResource(context.Background(), claim.ResourceID); !errors.Is(err, resources.ErrClaimNotFound) {
		t.Fatalf("ActiveForResource() error = %v, want ErrClaimNotFound", err)
	}
	if err := allocator.Release(context.Background(), claim.ID); !errors.Is(err, resources.ErrClaimNotActive) {
		t.Fatalf("Release() after watcher cleanup error = %v, want ErrClaimNotActive", err)
	}
}

// FR-RES-11
func TestAllocatorReclaimsExpiredClaimAfterRestart(t *testing.T) {
	store := memory.NewClaimStore()
	expired := resources.Claim{
		ID:             "expired",
		ResourceID:     "resource-one",
		Owner:          "old-owner",
		Rights:         []resources.Right{resources.RightUse},
		Fence:          9,
		LeaseExpiresAt: time.Unix(100, 0),
		State:          resources.ClaimActive,
	}
	if _, err := store.Create(context.Background(), expired); err != nil {
		t.Fatalf("Create() expired claim error = %v", err)
	}
	backend := &allocatorBackend{now: time.Unix(101, 0), nextToken: 9}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(101, 0)})
	if err != nil {
		t.Fatalf("NewAllocator() error = %v", err)
	}

	claim, err := allocator.Allocate(context.Background(), resources.AllocationRequest{
		ClaimID: "replacement",
		Owner:   "new-owner",
		Rights:  []resources.Right{resources.RightUse},
		TTL:     time.Minute,
	})
	if err != nil {
		t.Fatalf("Allocate() error = %v", err)
	}
	if claim.Fence != 10 || claim.ResourceID != expired.ResourceID {
		t.Fatalf("replacement claim = %+v, want resource-one fence 10", claim)
	}
	old, err := store.Get(context.Background(), expired.ID)
	if err != nil {
		t.Fatalf("Get() expired claim error = %v", err)
	}
	if old.State != resources.ClaimReleased || old.Revision != 2 {
		t.Fatalf("expired claim = %+v, want released revision 2", old)
	}
	active, err := store.ActiveForResource(context.Background(), expired.ResourceID)
	if err != nil {
		t.Fatalf("ActiveForResource() error = %v", err)
	}
	if active.ID != claim.ID {
		t.Fatalf("active claim = %q, want %q", active.ID, claim.ID)
	}
}

// FR-RES-12
func TestAllocatorReleaseCleansExpiredTrackedLease(t *testing.T) {
	store := memory.NewClaimStore()
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 70}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, fixedClock{now: time.Unix(70, 0)})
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

	if err := allocator.Release(context.Background(), claim.ID); !errors.Is(err, resources.ErrClaimNotActive) {
		t.Fatalf("Release() error = %v, want ErrClaimNotActive", err)
	}
	stored, err := store.Get(context.Background(), claim.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != resources.ClaimReleased || stored.Revision != 2 {
		t.Fatalf("released claim = %+v, want released revision 2", stored)
	}
	_, leases := backend.snapshot()
	if releasedCount(leases) != 1 || len(leases[0].releaseAttemptsSnapshot()) != 1 {
		t.Fatalf("coordination cleanup = released %d, attempts %d; want 1 each", releasedCount(leases), len(leases[0].releaseAttemptsSnapshot()))
	}
	if err := allocator.Release(context.Background(), claim.ID); !errors.Is(err, resources.ErrClaimNotActive) {
		t.Fatalf("second Release() error = %v, want ErrClaimNotActive", err)
	}
	if attempts := len(leases[0].releaseAttemptsSnapshot()); attempts != 1 {
		t.Fatalf("coordination cleanup attempts after second release = %d, want 1", attempts)
	}
}

// FR-RES-13
func TestAllocatorLeaseWatcherRetriesTransientStoreFailure(t *testing.T) {
	transientErr := errors.New("temporary store failure")
	clock := newMutableClock(time.Unix(20, 0))
	store := newTransientReleaseStore(transientErr)
	backend := &allocatorBackend{now: time.Unix(10, 0), nextToken: 80}
	allocator, err := resources.NewAllocator(singleResourceInventory(), store, backend, clock)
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
	clock.Set(claim.LeaseExpiresAt)
	_, leases := backend.snapshot()
	leases[0].lose()

	first := <-store.calls
	if !errors.Is(first.err, transientErr) {
		t.Fatalf("first store Release() error = %v, want transient error", first.err)
	}
	select {
	case second := <-store.calls:
		t.Fatalf("watcher retried without bounded delay after %v", second.at.Sub(first.at))
	case <-time.After(2 * time.Millisecond):
	}

	var second releaseCall
	select {
	case second = <-store.calls:
	case <-time.After(time.Second):
		t.Fatal("watcher did not retry transient store failure")
	}
	if !errors.Is(second.err, resources.ErrClaimNotActive) {
		t.Fatalf("second store Release() error = %v, want ErrClaimNotActive", second.err)
	}
	if delay := second.at.Sub(first.at); delay < 5*time.Millisecond {
		t.Fatalf("watcher retry delay = %v, want at least 5ms", delay)
	}
	stored, err := store.Get(context.Background(), claim.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if stored.State != resources.ClaimReleased || stored.Revision != 2 {
		t.Fatalf("claim after retry = %+v, want released revision 2", stored)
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

type panicNilClock struct{}

func (*panicNilClock) Now() time.Time {
	panic("typed-nil clock was not defaulted")
}

func (clock fixedClock) Now() time.Time {
	return clock.now
}

type allocatorBackend struct {
	mu            sync.Mutex
	now           time.Time
	nextToken     coordination.FencingToken
	requests      []coordination.AcquireRequest
	leases        []*allocatorLease
	releaseErrors []error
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
	}, done: make(chan struct{}), releaseErrors: append([]error(nil), backend.releaseErrors...)}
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
	mu              sync.Mutex
	info            coordination.LeaseInfo
	released        bool
	beforeRelease   func()
	done            chan struct{}
	releaseErrors   []error
	releaseAttempts []releaseAttempt
}

type releaseAttempt struct {
	hasDeadline bool
	canceled    bool
}

func (lease *allocatorLease) Info() coordination.LeaseInfo {
	return lease.info
}

func (lease *allocatorLease) Done() <-chan struct{} {
	return lease.done
}

func (lease *allocatorLease) Renew(context.Context, time.Duration) (coordination.LeaseInfo, error) {
	return lease.info, nil
}

func (lease *allocatorLease) Release(ctx context.Context) error {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	_, hasDeadline := ctx.Deadline()
	lease.releaseAttempts = append(lease.releaseAttempts, releaseAttempt{hasDeadline: hasDeadline, canceled: ctx.Err() != nil})
	if lease.beforeRelease != nil {
		lease.beforeRelease()
	}
	if len(lease.releaseErrors) > 0 {
		err := lease.releaseErrors[0]
		lease.releaseErrors = lease.releaseErrors[1:]
		if err != nil {
			return err
		}
	}
	lease.released = true
	select {
	case <-lease.done:
	default:
		close(lease.done)
	}
	return nil
}

func (lease *allocatorLease) releaseAttemptsSnapshot() []releaseAttempt {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	return append([]releaseAttempt(nil), lease.releaseAttempts...)
}

func (lease *allocatorLease) lose() {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	select {
	case <-lease.done:
	default:
		close(lease.done)
	}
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

type blockingCreateStore struct {
	resources.ClaimStore
	created                    chan struct{}
	allowCreateReturn          chan struct{}
	releaseCompleted           atomic.Bool
	releasedBeforeCreateReturn atomic.Bool
}

func newBlockingCreateStore() *blockingCreateStore {
	return &blockingCreateStore{
		ClaimStore:        memory.NewClaimStore(),
		created:           make(chan struct{}),
		allowCreateReturn: make(chan struct{}),
	}
}

func (store *blockingCreateStore) Create(ctx context.Context, claim resources.Claim) (resources.Claim, error) {
	created, err := store.ClaimStore.Create(ctx, claim)
	if err != nil {
		return resources.Claim{}, err
	}
	close(store.created)
	<-store.allowCreateReturn
	if store.releaseCompleted.Load() {
		store.releasedBeforeCreateReturn.Store(true)
	}
	return created, nil
}

func (store *blockingCreateStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	err := store.ClaimStore.Release(ctx, id, fence, at)
	if err == nil {
		store.releaseCompleted.Store(true)
	}
	return err
}

type cancelingCreateStore struct {
	resources.ClaimStore
	cancel context.CancelFunc
}

func (store *cancelingCreateStore) Create(context.Context, resources.Claim) (resources.Claim, error) {
	store.cancel()
	return resources.Claim{}, resources.ErrClaimConflict
}

type mutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func newMutableClock(now time.Time) *mutableClock {
	return &mutableClock{now: now}
}

func (clock *mutableClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *mutableClock) Set(now time.Time) {
	clock.mu.Lock()
	clock.now = now
	clock.mu.Unlock()
}

type releaseNotifyingStore struct {
	resources.ClaimStore
	releaseCalled chan struct{}
	once          sync.Once
}

func newReleaseNotifyingStore() *releaseNotifyingStore {
	return &releaseNotifyingStore{ClaimStore: memory.NewClaimStore(), releaseCalled: make(chan struct{})}
}

func (store *releaseNotifyingStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	err := store.ClaimStore.Release(ctx, id, fence, at)
	store.once.Do(func() { close(store.releaseCalled) })
	return err
}

type releaseCall struct {
	at  time.Time
	err error
}

type transientReleaseStore struct {
	resources.ClaimStore
	mu        sync.Mutex
	remaining int
	err       error
	calls     chan releaseCall
}

func newTransientReleaseStore(err error) *transientReleaseStore {
	return &transientReleaseStore{
		ClaimStore: memory.NewClaimStore(),
		remaining:  1,
		err:        err,
		calls:      make(chan releaseCall, 2),
	}
}

func (store *transientReleaseStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	calledAt := time.Now()
	store.mu.Lock()
	if store.remaining > 0 {
		store.remaining--
		err := store.err
		store.mu.Unlock()
		store.calls <- releaseCall{at: calledAt, err: err}
		return err
	}
	store.mu.Unlock()
	err := store.ClaimStore.Release(ctx, id, fence, at)
	store.calls <- releaseCall{at: calledAt, err: err}
	return err
}

func (store *releaseOrderingStore) Release(ctx context.Context, id resources.ClaimID, fence coordination.FencingToken, at time.Time) error {
	store.releaseAt = at
	return store.ClaimStore.Release(ctx, id, fence, at)
}
