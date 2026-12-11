package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"

	resources "github.com/justusperillieux/resources"
)

// Factory returns a new, empty ClaimStore for one subtest.
type Factory func(*testing.T) resources.ClaimStore

// Run checks the resources.ClaimStore contract against stores made by
// factory.
func Run(t *testing.T, factory Factory) {
	t.Helper()

	// FR-RES-05, FR-RES-06
	t.Run("creates and deep-copies claims", func(t *testing.T) {
		store := factory(t)
		claim := validClaim("claim-one", "resource-one", 1)

		created, err := store.Create(context.Background(), claim)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if created.Revision != 1 {
			t.Fatalf("Create() Revision = %d, want 1", created.Revision)
		}

		claim.Rights[0] = resources.RightTransfer
		created.Rights[0] = resources.RightRelease
		got, err := store.Get(context.Background(), claim.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if !slices.Equal(got.Rights, []resources.Right{resources.RightUse, resources.RightRelease}) {
			t.Fatalf("Get() Rights = %v, want [use release]", got.Rights)
		}

		active, err := store.ActiveForResource(context.Background(), claim.ResourceID)
		if err != nil {
			t.Fatalf("ActiveForResource() error = %v", err)
		}
		active.Rights[0] = resources.RightTransfer
		again, err := store.Get(context.Background(), claim.ID)
		if err != nil {
			t.Fatalf("Get() after ActiveForResource() error = %v", err)
		}
		if !slices.Equal(again.Rights, []resources.Right{resources.RightUse, resources.RightRelease}) {
			t.Fatalf("Get() Rights after returned mutation = %v, want [use release]", again.Rights)
		}
	})

	// FR-RES-05
	t.Run("validates create input", func(t *testing.T) {
		tests := map[string]resources.Claim{
			"empty claim ID":    validClaim("", "resource", 1),
			"empty resource ID": validClaim("claim", "", 1),
			"empty owner":       claimWithOwner(validClaim("claim", "resource", 1), ""),
			"zero fence":        validClaim("claim", "resource", 0),
			"zero expiry":       claimWithExpiry(validClaim("claim", "resource", 1), time.Time{}),
			"released state":    claimWithState(validClaim("claim", "resource", 1), resources.ClaimReleased),
			"caller revision":   claimWithRevision(validClaim("claim", "resource", 1), 2),
			"empty rights":      claimWithRights(validClaim("claim", "resource", 1), nil),
			"duplicate rights":  claimWithRights(validClaim("claim", "resource", 1), []resources.Right{resources.RightUse, resources.RightUse}),
			"unknown right":     claimWithRights(validClaim("claim", "resource", 1), []resources.Right{"admin"}),
		}
		for name, claim := range tests {
			t.Run(name, func(t *testing.T) {
				_, err := factory(t).Create(context.Background(), claim)
				if !errors.Is(err, resources.ErrInvalidClaim) {
					t.Fatalf("Create() error = %v, want ErrInvalidClaim", err)
				}
			})
		}
	})

	// FR-RES-05
	t.Run("enforces identity resource and fence conflicts", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		first := validClaim("claim-one", "resource-one", 9)
		if _, err := store.Create(ctx, first); err != nil {
			t.Fatalf("first Create() error = %v", err)
		}
		if _, err := store.Create(ctx, first); !errors.Is(err, resources.ErrClaimConflict) || !errors.Is(err, resources.ErrClaimIDConflict) || errors.Is(err, resources.ErrResourceOccupied) {
			t.Fatalf("duplicate Create() error = %v, want claim ID conflict only", err)
		}
		if _, err := store.Create(ctx, validClaim("claim-two", first.ResourceID, 10)); !errors.Is(err, resources.ErrClaimConflict) || !errors.Is(err, resources.ErrResourceOccupied) || errors.Is(err, resources.ErrClaimIDConflict) {
			t.Fatalf("active resource Create() error = %v, want occupied resource conflict only", err)
		}
		if err := store.Release(ctx, first.ID, first.Fence, time.Unix(20, 0)); err != nil {
			t.Fatalf("Release() error = %v", err)
		}
		if _, err := store.Create(ctx, validClaim("claim-three", first.ResourceID, 9)); !errors.Is(err, resources.ErrStaleFence) {
			t.Fatalf("equal-fence Create() error = %v, want ErrStaleFence", err)
		}
		if _, err := store.Create(ctx, validClaim("claim-four", first.ResourceID, 8)); !errors.Is(err, resources.ErrStaleFence) {
			t.Fatalf("lower-fence Create() error = %v, want ErrStaleFence", err)
		}
		if _, err := store.Create(ctx, validClaim("claim-five", first.ResourceID, 10)); err != nil {
			t.Fatalf("higher-fence Create() error = %v", err)
		}
	})

	// FR-RES-07
	t.Run("transfers a finite rights subset", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		claim := claimWithRights(validClaim("claim", "resource", 7), []resources.Right{
			resources.RightUse,
			resources.RightRelease,
			resources.RightTransfer,
		})
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		transferred, err := store.Transfer(ctx, resources.TransferRequest{
			ClaimID: claim.ID,
			From:    claim.Owner,
			To:      "owner-two",
			Rights:  []resources.Right{resources.RightUse},
			Fence:   claim.Fence,
			At:      time.Unix(20, 0),
		})
		if err != nil {
			t.Fatalf("Transfer() error = %v", err)
		}
		if transferred.Owner != "owner-two" || !slices.Equal(transferred.Rights, []resources.Right{resources.RightUse}) || transferred.Revision != 2 {
			t.Fatalf("Transfer() = %+v, want owner-two, [use], revision 2", transferred)
		}

		transferred.Rights[0] = resources.RightTransfer
		got, err := store.Get(ctx, claim.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if !slices.Equal(got.Rights, []resources.Right{resources.RightUse}) {
			t.Fatalf("Get() Rights = %v, want [use]", got.Rights)
		}
	})

	// FR-RES-07
	t.Run("rejects transfer without current transfer right", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		claim := validClaim("claim", "resource", 7)
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		_, err := store.Transfer(ctx, resources.TransferRequest{
			ClaimID: claim.ID,
			From:    claim.Owner,
			To:      "owner-two",
			Rights:  []resources.Right{resources.RightUse},
			Fence:   claim.Fence,
			At:      time.Unix(20, 0),
		})
		if !errors.Is(err, resources.ErrClaimConflict) {
			t.Fatalf("Transfer() error = %v, want ErrClaimConflict", err)
		}
	})

	// FR-RES-07
	t.Run("rejects invalid conflicting stale and expired transfers", func(t *testing.T) {
		base := resources.TransferRequest{
			ClaimID: "claim",
			From:    "owner-one",
			To:      "owner-two",
			Rights:  []resources.Right{resources.RightUse},
			Fence:   7,
			At:      time.Unix(20, 0),
		}
		tests := []struct {
			name    string
			mutate  func(*resources.TransferRequest)
			wantErr error
		}{
			{name: "missing claim", mutate: func(request *resources.TransferRequest) { request.ClaimID = "missing" }, wantErr: resources.ErrClaimNotFound},
			{name: "empty from", mutate: func(request *resources.TransferRequest) { request.From = "" }, wantErr: resources.ErrInvalidClaim},
			{name: "empty to", mutate: func(request *resources.TransferRequest) { request.To = "" }, wantErr: resources.ErrInvalidClaim},
			{name: "same owner", mutate: func(request *resources.TransferRequest) { request.To = request.From }, wantErr: resources.ErrInvalidClaim},
			{name: "zero fence", mutate: func(request *resources.TransferRequest) { request.Fence = 0 }, wantErr: resources.ErrInvalidClaim},
			{name: "zero time", mutate: func(request *resources.TransferRequest) { request.At = time.Time{} }, wantErr: resources.ErrInvalidClaim},
			{name: "empty rights", mutate: func(request *resources.TransferRequest) { request.Rights = nil }, wantErr: resources.ErrInvalidClaim},
			{name: "duplicate rights", mutate: func(request *resources.TransferRequest) {
				request.Rights = []resources.Right{resources.RightUse, resources.RightUse}
			}, wantErr: resources.ErrInvalidClaim},
			{name: "unknown right", mutate: func(request *resources.TransferRequest) { request.Rights = []resources.Right{"admin"} }, wantErr: resources.ErrInvalidClaim},
			{name: "wrong owner", mutate: func(request *resources.TransferRequest) { request.From = "other" }, wantErr: resources.ErrClaimConflict},
			{name: "rights escalation", mutate: func(request *resources.TransferRequest) { request.Rights = []resources.Right{resources.RightTransfer} }, wantErr: resources.ErrClaimConflict},
			{name: "stale fence", mutate: func(request *resources.TransferRequest) { request.Fence-- }, wantErr: resources.ErrStaleFence},
			{name: "expired", mutate: func(request *resources.TransferRequest) { request.At = time.Unix(101, 0) }, wantErr: resources.ErrClaimNotActive},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				store := factory(t)
				if _, err := store.Create(context.Background(), validClaim("claim", "resource", 7)); err != nil {
					t.Fatalf("Create() error = %v", err)
				}
				request := base
				test.mutate(&request)
				_, err := store.Transfer(context.Background(), request)
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("Transfer() error = %v, want %v", err, test.wantErr)
				}
			})
		}
	})

	// FR-RES-08
	t.Run("releases only an active claim with its exact fence", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		claim := validClaim("claim", "resource", 9)
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence-1, time.Unix(20, 0)); !errors.Is(err, resources.ErrStaleFence) {
			t.Fatalf("stale Release() error = %v, want ErrStaleFence", err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence, time.Unix(20, 0)); err != nil {
			t.Fatalf("Release() error = %v", err)
		}
		got, err := store.Get(ctx, claim.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if got.State != resources.ClaimReleased || got.Revision != 2 {
			t.Fatalf("released claim = %+v, want released revision 2", got)
		}
		if _, err := store.ActiveForResource(ctx, claim.ResourceID); !errors.Is(err, resources.ErrClaimNotFound) {
			t.Fatalf("ActiveForResource() error = %v, want ErrClaimNotFound", err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence, time.Unix(21, 0)); !errors.Is(err, resources.ErrClaimNotActive) {
			t.Fatalf("repeated Release() error = %v, want ErrClaimNotActive", err)
		}
	})

	// FR-RES-08
	t.Run("rejects invalid and missing releases", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		claim := validClaim("claim", "resource", 9)
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := store.Release(ctx, "", claim.Fence, time.Unix(20, 0)); !errors.Is(err, resources.ErrInvalidClaim) {
			t.Fatalf("empty ID Release() error = %v, want ErrInvalidClaim", err)
		}
		if err := store.Release(ctx, claim.ID, 0, time.Unix(20, 0)); !errors.Is(err, resources.ErrInvalidClaim) {
			t.Fatalf("zero fence Release() error = %v, want ErrInvalidClaim", err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence, time.Time{}); !errors.Is(err, resources.ErrInvalidClaim) {
			t.Fatalf("zero time Release() error = %v, want ErrInvalidClaim", err)
		}
		if err := store.Release(ctx, "missing", claim.Fence, time.Unix(20, 0)); !errors.Is(err, resources.ErrClaimNotFound) {
			t.Fatalf("missing Release() error = %v, want ErrClaimNotFound", err)
		}
	})

	// FR-RES-08
	t.Run("reclaims an expired active claim while reporting not active", func(t *testing.T) {
		ctx := context.Background()
		store := factory(t)
		claim := validClaim("claim", "resource", 9)
		if _, err := store.Create(ctx, claim); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence-1, time.Unix(100, 0)); !errors.Is(err, resources.ErrClaimNotActive) {
			t.Fatalf("stale-fence expired Release() error = %v, want ErrClaimNotActive", err)
		}
		unchanged, err := store.Get(ctx, claim.ID)
		if err != nil {
			t.Fatalf("Get() after stale-fence release error = %v", err)
		}
		if unchanged.State != resources.ClaimActive || unchanged.Revision != 1 {
			t.Fatalf("claim after stale-fence release = %+v, want active revision 1", unchanged)
		}
		if active, err := store.ActiveForResource(ctx, claim.ResourceID); err != nil || active.ID != claim.ID {
			t.Fatalf("ActiveForResource() after stale-fence release = %+v, %v", active, err)
		}
		if err := store.Release(ctx, claim.ID, claim.Fence, time.Unix(100, 0)); !errors.Is(err, resources.ErrClaimNotActive) {
			t.Fatalf("expired Release() error = %v, want ErrClaimNotActive", err)
		}
		released, err := store.Get(ctx, claim.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if released.State != resources.ClaimReleased || released.Revision != 2 {
			t.Fatalf("expired claim = %+v, want released revision 2", released)
		}
		if _, err := store.ActiveForResource(ctx, claim.ResourceID); !errors.Is(err, resources.ErrClaimNotFound) {
			t.Fatalf("ActiveForResource() error = %v, want ErrClaimNotFound", err)
		}
		if _, err := store.Create(ctx, validClaim("replacement", claim.ResourceID, claim.Fence+1)); err != nil {
			t.Fatalf("replacement Create() error = %v", err)
		}
	})

	// FR-RES-06
	t.Run("honors context cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		store := factory(t)
		if _, err := store.Create(ctx, validClaim("claim", "resource", 1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("Create() error = %v, want context.Canceled", err)
		}
		if _, err := store.Get(ctx, "claim"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Get() error = %v, want context.Canceled", err)
		}
		if _, err := store.ActiveForResource(ctx, "resource"); !errors.Is(err, context.Canceled) {
			t.Fatalf("ActiveForResource() error = %v, want context.Canceled", err)
		}
		if _, err := store.Transfer(ctx, resources.TransferRequest{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Transfer() error = %v, want context.Canceled", err)
		}
		if err := store.Release(ctx, "claim", 1, time.Unix(1, 0)); !errors.Is(err, context.Canceled) {
			t.Fatalf("Release() error = %v, want context.Canceled", err)
		}
	})
}

func validClaim(id resources.ClaimID, resourceID resources.ResourceID, fence coordination.FencingToken) resources.Claim {
	return resources.Claim{
		ID:             id,
		ResourceID:     resourceID,
		Owner:          "owner-one",
		Rights:         []resources.Right{resources.RightUse, resources.RightRelease},
		Fence:          fence,
		LeaseExpiresAt: time.Unix(100, 0),
		State:          resources.ClaimActive,
	}
}

func claimWithOwner(claim resources.Claim, owner string) resources.Claim {
	claim.Owner = owner
	return claim
}

func claimWithExpiry(claim resources.Claim, expiry time.Time) resources.Claim {
	claim.LeaseExpiresAt = expiry
	return claim
}

func claimWithState(claim resources.Claim, state resources.ClaimState) resources.Claim {
	claim.State = state
	return claim
}

func claimWithRevision(claim resources.Claim, revision uint64) resources.Claim {
	claim.Revision = revision
	return claim
}

func claimWithRights(claim resources.Claim, rights []resources.Right) resources.Claim {
	claim.Rights = rights
	return claim
}
