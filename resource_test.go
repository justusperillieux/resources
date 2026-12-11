package resources_test

import (
	"context"
	"errors"
	"testing"

	"github.com/justusperillieux/selection"

	resources "github.com/justusperillieux/resources"
)

// FR-RES-01
func TestDescriptorValidation(t *testing.T) {
	valid := resources.Descriptor{
		ID:       "gpu-1",
		Kind:     "accelerator",
		Provider: "local",
		Facts:    selection.Facts{"vendor": selection.String("example")},
		Capacity: map[string]resources.Quantity{"memory_bytes": 80 << 30},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}

	valid.Capacity["memory_bytes"] = -1
	if !errors.Is(valid.Validate(), resources.ErrInvalidDescriptor) {
		t.Fatal("expected invalid descriptor")
	}
}

// FR-RES-01
func TestDescriptorValidationRejectsInvalidFields(t *testing.T) {
	valid := resources.Descriptor{ID: "gpu-1", Kind: "accelerator", Provider: "local"}

	for _, descriptor := range []resources.Descriptor{
		{Kind: valid.Kind, Provider: valid.Provider},
		{ID: valid.ID, Provider: valid.Provider},
		{ID: valid.ID, Kind: valid.Kind},
		{ID: valid.ID, Kind: valid.Kind, Provider: valid.Provider, Capacity: map[string]resources.Quantity{"": 1}},
		{ID: valid.ID, Kind: valid.Kind, Provider: valid.Provider, Facts: selection.Facts{"": selection.String("invalid")}},
		{ID: valid.ID, Kind: valid.Kind, Provider: valid.Provider, State: resources.State("unknown")},
	} {
		if !errors.Is(descriptor.Validate(), resources.ErrInvalidDescriptor) {
			t.Fatalf("Validate(%+v) did not return ErrInvalidDescriptor", descriptor)
		}
	}
}

// FR-RES-03
func TestCollectorSortsByID(t *testing.T) {
	c, err := resources.NewCollector([]resources.Driver{
		fakeDriver{descriptors: []resources.Descriptor{{ID: "b", Kind: "accelerator", Provider: "local"}}},
		fakeDriver{descriptors: []resources.Descriptor{{ID: "a", Kind: "accelerator", Provider: "local"}}},
	}, 2)
	if err != nil {
		t.Fatal(err)
	}

	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("%v", got)
	}
}

// FR-RES-03
func TestCollectorCopiesDescriptorsAndFindsByID(t *testing.T) {
	descriptor := resources.Descriptor{
		ID:       "gpu-1",
		Kind:     "accelerator",
		Provider: "local",
		Facts:    selection.Facts{"vendor": selection.String("example")},
		Capacity: map[string]resources.Quantity{"memory_bytes": 80 << 30},
	}
	c, err := resources.NewCollector([]resources.Driver{fakeDriver{descriptors: []resources.Descriptor{descriptor}}}, 1)
	if err != nil {
		t.Fatal(err)
	}

	got, err := c.Get(context.Background(), descriptor.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.Capacity["memory_bytes"] = 0
	got.Facts["vendor"] = selection.String("changed")

	again, err := c.Get(context.Background(), descriptor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Capacity["memory_bytes"] != 80<<30 {
		t.Fatalf("capacity was not copied: %v", again.Capacity)
	}
	if vendor, _ := again.Facts["vendor"].AsString(); vendor != "example" {
		t.Fatalf("facts were not copied: %v", again.Facts)
	}

	if _, err := c.Get(context.Background(), "missing"); !errors.Is(err, resources.ErrResourceNotFound) {
		t.Fatalf("Get(missing) error = %v, want ErrResourceNotFound", err)
	}
}

// FR-RES-02, FR-RES-03
func TestCollectorRejectsInvalidInputAndDuplicateResources(t *testing.T) {
	if _, err := resources.NewCollector(nil, 0); !errors.Is(err, resources.ErrInvalidCollector) {
		t.Fatalf("NewCollector(limit=0) error = %v, want ErrInvalidCollector", err)
	}
	if _, err := resources.NewCollector([]resources.Driver{nil}, 1); !errors.Is(err, resources.ErrInvalidCollector) {
		t.Fatalf("NewCollector(nil driver) error = %v, want ErrInvalidCollector", err)
	}
	var typedNil *fakeDriver
	if _, err := resources.NewCollector([]resources.Driver{typedNil}, 1); !errors.Is(err, resources.ErrInvalidCollector) {
		t.Fatalf("NewCollector(typed nil driver) error = %v, want ErrInvalidCollector", err)
	}

	descriptor := resources.Descriptor{ID: "gpu-1", Kind: "accelerator", Provider: "local"}
	c, err := resources.NewCollector([]resources.Driver{
		fakeDriver{descriptors: []resources.Descriptor{descriptor, descriptor}},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.List(context.Background()); !errors.Is(err, resources.ErrDuplicateResource) {
		t.Fatalf("List() error = %v, want ErrDuplicateResource", err)
	}
}

type fakeDriver struct {
	descriptors []resources.Descriptor
	err         error
}

func (driver fakeDriver) Name() string {
	return "fake"
}

func (driver fakeDriver) Discover(context.Context) ([]resources.Descriptor, error) {
	return driver.descriptors, driver.err
}
