package resources

import (
	"fmt"
	"maps"
	"slices"

	"github.com/justusperillieux/selection"
)

// ResourceID identifies a resource uniquely across all drivers of an
// inventory.
type ResourceID string

// Quantity is an amount of one capacity dimension, such as bytes of memory
// or a number of slots. Descriptors never carry negative quantities.
type Quantity int64

// State is the availability of a resource as reported by its driver. The
// values are stable strings that callers may persist.
type State string

const (
	// StateAvailable marks a resource that Select may choose.
	StateAvailable State = "available"
	// StateClaimed marks a resource that its driver reports as in use.
	StateClaimed State = "claimed"
	// StateUnavailable marks a resource that cannot be used, for example
	// because it is offline.
	StateUnavailable State = "unavailable"
)

// Descriptor is the neutral description of one resource returned by a
// Driver. Facts are matched and scored by Select; Capacity maps a capacity
// name to the quantity the resource offers. Generation is an opaque,
// driver-defined version of the description. An empty State is valid but is
// never selected.
type Descriptor struct {
	ID         ResourceID
	Kind       string
	Provider   string
	Facts      selection.Facts
	Capacity   map[string]Quantity
	Generation uint64
	State      State
}

// Validate reports whether the descriptor is well formed: ID, Kind and
// Provider are set, the facts are valid selection facts, the state is empty
// or known, and every capacity has a non-empty name and a non-negative
// quantity. The error wraps ErrInvalidDescriptor and, for invalid facts, the
// selection error.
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
