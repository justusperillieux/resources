package resources

import (
	"context"

	"github.com/justusperillieux/selection"
)

type Request struct {
	Requirements []selection.Requirement
	Scores       []selection.ScoreRule
	Capacity     map[string]Quantity
}

type Ranked struct {
	Descriptor  Descriptor
	Score       int64
	Explanation []string
}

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
