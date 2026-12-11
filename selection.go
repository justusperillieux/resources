package resources

import (
	"context"

	"github.com/justusperillieux/selection"
)

// Request describes the resource a caller needs. Every requirement must
// match the descriptor's facts, every score rule that matches adds its
// weight, and the descriptor must offer at least each requested capacity.
type Request struct {
	Requirements []selection.Requirement
	Scores       []selection.ScoreRule
	Capacity     map[string]Quantity
}

// Ranked is the outcome of Select: the chosen descriptor, its total score
// and the explanation codes of its admission reasons followed by those of
// its score rules.
type Ranked struct {
	Descriptor  Descriptor
	Score       int64
	Explanation []string
}

// Select lists the inventory, keeps the descriptors in StateAvailable that
// offer every requested capacity, ranks them with selection.Rank and
// returns the best one: the highest score, ties broken by ascending ID. The
// returned descriptor is a deep copy. Select returns the inventory's error,
// the selection error for invalid requirements or score rules, or
// ErrNoCandidate if no descriptor qualifies.
func Select(ctx context.Context, inventory Inventory, request Request) (Ranked, error) {
	descriptors, err := inventory.List(ctx)
	if err != nil {
		return Ranked{}, err
	}

	candidates := make([]selection.Candidate[Descriptor], 0, len(descriptors))
	for _, descriptor := range descriptors {
		if descriptor.State != StateAvailable || !hasCapacity(descriptor.Capacity, request.Capacity) {
			continue
		}
		candidates = append(candidates, selection.Candidate[Descriptor]{
			ID:    string(descriptor.ID),
			Value: descriptor.clone(),
			Facts: descriptor.Facts,
		})
	}

	ranked, err := selection.Rank(candidates, request.Requirements, request.Scores)
	if err != nil {
		return Ranked{}, err
	}
	if len(ranked) == 0 {
		return Ranked{}, ErrNoCandidate
	}

	selected := ranked[0]
	explanation := make([]string, 0, len(selected.Admission)+len(selected.Scores))
	for _, reason := range selected.Admission {
		explanation = append(explanation, reason.Code)
	}
	for _, score := range selected.Scores {
		explanation = append(explanation, score.Reason.Code)
	}
	return Ranked{
		Descriptor:  selected.Candidate.Value,
		Score:       selected.Score,
		Explanation: explanation,
	}, nil
}

func hasCapacity(capacity, required map[string]Quantity) bool {
	for key, quantity := range required {
		if capacity[key] < quantity {
			return false
		}
	}
	return true
}
