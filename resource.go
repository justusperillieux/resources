package resources

import (
	"fmt"
	"maps"
	"slices"

	"github.com/justusperillieux/selection"
)

type ResourceID string

type Quantity int64

type State string

const (
	StateAvailable   State = "available"
	StateClaimed     State = "claimed"
	StateUnavailable State = "unavailable"
)

type Descriptor struct {
	ID         ResourceID
	Kind       string
	Provider   string
	Facts      selection.Facts
	Capacity   map[string]Quantity
	Generation uint64
	State      State
}

func (descriptor Descriptor) Validate() error {
	if descriptor.ID == "" {
		return fmt.Errorf("%w: ID is empty", ErrInvalidDescriptor)
	}
	if descriptor.Kind == "" {
		return fmt.Errorf("%w: kind is empty", ErrInvalidDescriptor)
	}
	if descriptor.Provider == "" {
		return fmt.Errorf("%w: provider is empty", ErrInvalidDescriptor)
	}
	if err := descriptor.Facts.Validate(); err != nil {
		return fmt.Errorf("%w: facts: %w", ErrInvalidDescriptor, err)
	}
	if descriptor.State != "" && descriptor.State != StateAvailable && descriptor.State != StateClaimed && descriptor.State != StateUnavailable {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidDescriptor, descriptor.State)
	}

	keys := make([]string, 0, len(descriptor.Capacity))
	for key := range descriptor.Capacity {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if key == "" {
			return fmt.Errorf("%w: capacity key is empty", ErrInvalidDescriptor)
		}
		if descriptor.Capacity[key] < 0 {
			return fmt.Errorf("%w: capacity %q is negative", ErrInvalidDescriptor, key)
		}
	}
	return nil
}

func (descriptor Descriptor) clone() Descriptor {
	descriptor.Facts = descriptor.Facts.Clone()
	descriptor.Capacity = maps.Clone(descriptor.Capacity)
	return descriptor
}
