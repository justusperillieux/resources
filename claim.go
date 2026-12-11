package resources

import (
	"context"
	"time"

	coordination "github.com/justusperillieux/distributed-coordination"
)

type ClaimID string

type Right string

const (
	RightUse       Right = "use"
	RightConfigure Right = "configure"
	RightRelease   Right = "release"
	RightTransfer  Right = "transfer"
)

type ClaimState string

const (
	ClaimActive   ClaimState = "active"
	ClaimReleased ClaimState = "released"
)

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

type TransferRequest struct {
	ClaimID ClaimID
	From    string
	To      string
	Rights  []Right
	Fence   coordination.FencingToken
	At      time.Time
}

type ClaimStore interface {
	Create(context.Context, Claim) (Claim, error)
	Get(context.Context, ClaimID) (Claim, error)
	ActiveForResource(context.Context, ResourceID) (Claim, error)
	Transfer(context.Context, TransferRequest) (Claim, error)
	Release(context.Context, ClaimID, coordination.FencingToken, time.Time) error
}

type Clock interface {
	Now() time.Time
}
