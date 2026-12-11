package resources

import (
	"context"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"
)

// ClaimID identifies a claim. The caller chooses it; a claim store never
// reuses an ID, even after the claim is released.
type ClaimID string

// Right is a permission that a claim grants its owner. The values are stable
// strings that callers may persist.
type Right string

const (
	// RightUse permits using the resource.
	RightUse Right = "use"
	// RightConfigure permits configuring the resource.
	RightConfigure Right = "configure"
	// RightRelease permits releasing the claim.
	RightRelease Right = "release"
	// RightTransfer permits handing the claim to another owner.
	RightTransfer Right = "transfer"
)

// ClaimState is the state of a claim. The values are stable strings that
// callers may persist.
type ClaimState string

const (
	// ClaimActive marks a claim that holds its resource.
	ClaimActive ClaimState = "active"
	// ClaimReleased marks a claim that no longer holds its resource.
	ClaimReleased ClaimState = "released"
)

// Claim records that Owner holds ResourceID with Rights. Fence is the
// coordination fencing token of the lease behind the claim; for each
// resource, every new claim has a greater fence than all earlier ones.
// LeaseExpiresAt is when that lease expires. Revision starts at 1 and grows
// with every change a claim store makes.
type Claim struct {
	ID             ClaimID
	ResourceID     ResourceID
	Owner          string
	Rights         []Right
	Fence          coordination.FencingToken
	LeaseExpiresAt time.Time
	State          ClaimState
	Revision       uint64
}

// TransferRequest asks a ClaimStore to move a claim from owner From to owner
// To with Rights, a subset of the rights From holds. Fence must equal the
// claim's fence, and At is the time against which the lease expiry is
// checked.
type TransferRequest struct {
	ClaimID ClaimID
	From    string
	To      string
	Rights  []Right
	Fence   coordination.FencingToken
	At      time.Time
}

// ClaimStore persists claims and enforces their invariants atomically: one
// active claim per resource, strictly increasing fences per resource, and
// transfers only by the current owner of a claim that holds RightTransfer.
// Implementations return copies that callers may modify, honour
// cancellation of ctx and are safe for concurrent use.
//
// Create stores a new active claim with revision 1. It returns an error
// wrapping ErrInvalidClaim for an incomplete claim, ErrClaimConflict with
// ErrClaimIDConflict for a reused ID, ErrClaimConflict with
// ErrResourceOccupied if the resource has an active claim, and ErrStaleFence
// if the fence is not greater than every earlier fence for the resource.
//
// Get returns a claim by ID, and ActiveForResource the active claim of a
// resource; both wrap ErrClaimNotFound if there is none.
//
// Transfer moves an active, unexpired claim to a new owner. It wraps
// ErrClaimNotActive, ErrStaleFence or ErrClaimConflict when the claim is
// not active, the fence differs, or the owner, transfer right or rights do
// not permit the transfer.
//
// Release marks an active claim released and frees its resource. The fence
// must match unless the lease has expired at the given time. Releasing an
// expired claim still frees the resource but returns an error wrapping
// ErrClaimNotActive, as does releasing a claim that is not active.
type ClaimStore interface {
	Create(context.Context, Claim) (Claim, error)
	Get(context.Context, ClaimID) (Claim, error)
	ActiveForResource(context.Context, ResourceID) (Claim, error)
	Transfer(context.Context, TransferRequest) (Claim, error)
	Release(context.Context, ClaimID, coordination.FencingToken, time.Time) error
}

// Clock supplies the current time. A nil Clock means the system clock
// wherever this package or its sub-packages accept one.
type Clock interface {
	Now() time.Time
}
