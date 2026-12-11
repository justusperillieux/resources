package resources

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/justusperillieux/concurrency"
)

type Driver interface {
	Name() string
	Discover(context.Context) ([]Descriptor, error)
}

type Inventory interface {
	List(context.Context) ([]Descriptor, error)
	Get(context.Context, ResourceID) (Descriptor, error)
}

type Collector struct {
	drivers []Driver
	limit   int
}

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
