package resources

import "errors"

var (
	ErrInvalidDescriptor = errors.New("resources: invalid descriptor")
	ErrInvalidCollector  = errors.New("resources: invalid collector")
	ErrDuplicateResource = errors.New("resources: duplicate resource")
	ErrResourceNotFound  = errors.New("resources: resource not found")
	ErrNoCandidate       = errors.New("resources: no candidate")
)
