package resources_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/justusperillieux/selection"

	resources "github.com/justusperillieux/resources"
)

// FR-RES-04
func TestSelectCombinesFactsAndCapacity(t *testing.T) {
	req := resources.Request{
		Requirements: []selection.Requirement{{
			Key:      "region",
			Operator: selection.Equal,
			Values:   []selection.Value{selection.String("eu")},
		}},
		Capacity: map[string]resources.Quantity{"memory_bytes": 16},
	}
	inv := fixedInventory{
		{ID: "b", Facts: selection.Facts{"region": selection.String("eu")}, Capacity: map[string]resources.Quantity{"memory_bytes": 32}, State: resources.StateAvailable},
		{ID: "a", Facts: selection.Facts{"region": selection.String("eu")}, Capacity: map[string]resources.Quantity{"memory_bytes": 32}, State: resources.StateAvailable},
	}

	got, err := resources.Select(context.Background(), inv, req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Descriptor.ID != "a" {
		t.Fatalf("selected %s", got.Descriptor.ID)
	}
}

// FR-RES-04
func TestSelectRejectsIneligibleCapacityAndState(t *testing.T) {
	inv := fixedInventory{
		{ID: "insufficient", Capacity: map[string]resources.Quantity{"memory_bytes": 15}, State: resources.StateAvailable},
		{ID: "claimed", Capacity: map[string]resources.Quantity{"memory_bytes": 16}, State: resources.StateClaimed},
		{ID: "unavailable", Capacity: map[string]resources.Quantity{"memory_bytes": 16}, State: resources.StateUnavailable},
		{ID: "unspecified", Capacity: map[string]resources.Quantity{"memory_bytes": 16}},
	}

	_, err := resources.Select(context.Background(), inv, resources.Request{Capacity: map[string]resources.Quantity{"memory_bytes": 16}})
	if !errors.Is(err, resources.ErrNoCandidate) {
		t.Fatalf("Select() error = %v, want ErrNoCandidate", err)
	}
}

// FR-RES-04
func TestSelectProjectsRankingExplanation(t *testing.T) {
	req := resources.Request{
		Requirements: []selection.Requirement{{
			Key:      "region",
			Operator: selection.Equal,
			Values:   []selection.Value{selection.String("eu")},
		}},
		Scores: []selection.ScoreRule{{
			Name: "warm",
			Requirement: selection.Requirement{
				Key:      "warm",
				Operator: selection.Equal,
				Values:   []selection.Value{selection.Boolean(true)},
			},
			Weight: 1,
		}},
	}

	got, err := resources.Select(context.Background(), fixedInventory{{
		ID:    "candidate",
		Facts: selection.Facts{"region": selection.String("eu"), "warm": selection.Boolean(false)},
		State: resources.StateAvailable,
	}}, req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Score != 0 {
		t.Fatalf("Score = %d, want 0", got.Score)
	}
	if want := []string{"matched", "not_matched"}; !slices.Equal(got.Explanation, want) {
		t.Fatalf("Explanation = %v, want %v", got.Explanation, want)
	}
}

type fixedInventory []resources.Descriptor

func (inventory fixedInventory) List(context.Context) ([]resources.Descriptor, error) {
	return inventory, nil
}

func (inventory fixedInventory) Get(_ context.Context, id resources.ResourceID) (resources.Descriptor, error) {
	for _, descriptor := range inventory {
		if descriptor.ID == id {
			return descriptor, nil
		}
	}
	return resources.Descriptor{}, resources.ErrResourceNotFound
}
