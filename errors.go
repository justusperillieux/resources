package resources

import "errors"

var (
	ErrInvalidDescriptor       = errors.New("resources: invalid descriptor")
	ErrInvalidCollector        = errors.New("resources: invalid collector")
	ErrDuplicateResource       = errors.New("resources: duplicate resource")
	ErrResourceNotFound        = errors.New("resources: resource not found")
	ErrNoCandidate             = errors.New("resources: no candidate")
	ErrInvalidClaim            = errors.New("resources: invalid claim")
	ErrClaimNotFound           = errors.New("resources: claim not found")
	ErrClaimNotActive          = errors.New("resources: claim not active")
	ErrClaimConflict           = errors.New("resources: claim conflict")
	ErrClaimIDConflict         = errors.New("resources: claim ID conflict")
	ErrResourceOccupied        = errors.New("resources: resource occupied")
	ErrStaleFence              = errors.New("resources: stale fence")
	ErrInvalidAllocator        = errors.New("resources: invalid allocator")
	ErrUnsupportedStoreVersion = errors.New("resources: unsupported store version")
)
