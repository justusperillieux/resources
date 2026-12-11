package resources

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/justusperillieux/concurrency"
)

// Driver discovers the resources of one provider. Name identifies the driver
// in errors. Discover returns the provider's current descriptors and must
// honour cancellation of ctx; a Collector may call it concurrently with
// other drivers.
type Driver interface {
	Name() string
	Discover(context.Context) ([]Descriptor, error)
}

// Inventory lists the known resources. List returns every descriptor; Get
// returns the descriptor with the given ID or an error wrapping
// ErrResourceNotFound.
type Inventory interface {
	List(context.Context) ([]Descriptor, error)
	Get(context.Context, ResourceID) (Descriptor, error)
}

// Collector is an Inventory over a fixed set of drivers. Every List and Get
// queries the drivers again; a Collector keeps no cache. It is safe for
// concurrent use if its drivers are.
type Collector struct {
	drivers []Driver
	limit   int
}

// NewCollector returns a Collector that queries at most limit drivers at a
// time. It copies the drivers slice. It returns an error wrapping
// ErrInvalidCollector if limit is not positive or a driver is nil,
// including a typed nil.
func NewCollector(drivers []Driver, limit int) (*Collector, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("%w: limit must be positive", ErrInvalidCollector)
	}
	for _, driver := range drivers {
		if isNil(driver) {
			return nil, fmt.Errorf("%w: nil driver", ErrInvalidCollector)
		}
	}
	return &Collector{drivers: slices.Clone(drivers), limit: limit}, nil
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

// List discovers from every driver, validates each descriptor and returns
// deep copies sorted by ID. It fails if a driver fails (the error names the
// driver and wraps its cause), if a descriptor is invalid (ErrInvalidDescriptor)
// or if two descriptors share an ID (ErrDuplicateResource). Cancelling ctx
// cancels the discovery.
func (collector *Collector) List(ctx context.Context) ([]Descriptor, error) {
	discovered, err := concurrency.ParallelMap(ctx, collector.drivers, collector.limit, func(ctx context.Context, driver Driver) ([]Descriptor, error) {
		descriptors, err := driver.Discover(ctx)
		if err != nil {
			return nil, fmt.Errorf("resources: discover from %q: %w", driver.Name(), err)
		}
		return descriptors, nil
	})
	if err != nil {
		return nil, err
	}

	resources := make([]Descriptor, 0)
	seen := make(map[ResourceID]struct{})
	for _, descriptors := range discovered {
		for _, descriptor := range descriptors {
			if err := descriptor.Validate(); err != nil {
				return nil, err
			}
			if _, ok := seen[descriptor.ID]; ok {
				return nil, fmt.Errorf("%w: %q", ErrDuplicateResource, descriptor.ID)
			}
			seen[descriptor.ID] = struct{}{}
			resources = append(resources, descriptor.clone())
		}
	}
	slices.SortFunc(resources, func(left, right Descriptor) int {
		return strings.Compare(string(left.ID), string(right.ID))
	})
	return resources, nil
}

// Get lists every resource and returns the one with the given ID, or an
// error wrapping ErrResourceNotFound. It fails as List does.
func (collector *Collector) Get(ctx context.Context, id ResourceID) (Descriptor, error) {
	descriptors, err := collector.List(ctx)
	if err != nil {
		return Descriptor{}, err
	}
	for _, descriptor := range descriptors {
		if descriptor.ID == id {
			return descriptor, nil
		}
	}
	return Descriptor{}, fmt.Errorf("%w: %q", ErrResourceNotFound, id)
}
