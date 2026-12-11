package resources

import "errors"

// Sentinel errors. Errors returned by this module wrap them; test for them
// with errors.Is.
var (
	// ErrInvalidDescriptor reports a descriptor that fails Validate.
	ErrInvalidDescriptor = errors.New("resources: invalid descriptor")
	// ErrInvalidCollector reports invalid NewCollector arguments.
	ErrInvalidCollector = errors.New("resources: invalid collector")
	// ErrDuplicateResource reports two descriptors with the same ID.
	ErrDuplicateResource = errors.New("resources: duplicate resource")
	// ErrResourceNotFound reports an unknown resource ID.
	ErrResourceNotFound = errors.New("resources: resource not found")
	// ErrNoCandidate reports that no resource satisfies a Request.
	ErrNoCandidate = errors.New("resources: no candidate")
	// ErrInvalidClaim reports an incomplete or malformed claim, transfer or
	// release request.
	ErrInvalidClaim = errors.New("resources: invalid claim")
	// ErrClaimNotFound reports an unknown claim, or a resource without an
	// active claim.
	ErrClaimNotFound = errors.New("resources: claim not found")
	// ErrClaimNotActive reports a claim that is released or whose lease has
	// expired.
	ErrClaimNotActive = errors.New("resources: claim not active")
	// ErrClaimConflict reports a change that conflicts with an existing claim:
	// its ID, its resource, its owner or its rights.
	ErrClaimConflict = errors.New("resources: claim conflict")
	// ErrClaimIDConflict accompanies ErrClaimConflict when a claim ID is
	// already used.
	ErrClaimIDConflict = errors.New("resources: claim ID conflict")
	// ErrResourceOccupied accompanies ErrClaimConflict when the resource
	// already has an active claim.
	ErrResourceOccupied = errors.New("resources: resource occupied")
	// ErrStaleFence reports a fencing token that is not current.
	ErrStaleFence = errors.New("resources: stale fence")
	// ErrInvalidAllocator reports invalid NewAllocator arguments.
	ErrInvalidAllocator = errors.New("resources: invalid allocator")
	// ErrUnsupportedStoreVersion reports a stored record with an unknown
	// format version.
	ErrUnsupportedStoreVersion = errors.New("resources: unsupported store version")
)
