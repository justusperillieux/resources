package bootstrap

import (
	"context"
	"errors"
	"fmt"

	"github.com/justusschock/go-executor"
)

type Step struct {
	Name    string
	Command executor.Command
}

type Runner struct {
	Executor executor.Executor
}

func (r Runner) Run(ctx context.Context, steps []Step) ([]executor.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Executor == nil {
		return nil, errors.New("bootstrap: nil executor")
	}
	if err := validateSteps(steps); err != nil {
		return nil, err
	}
	results := make([]executor.Result, 0, len(steps))
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		result, err := r.Executor.Run(ctx, step.Command)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

func validateSteps(steps []Step) error {
	names := make(map[string]struct{}, len(steps))
	for index, step := range steps {
		if step.Name == "" {
			return fmt.Errorf("bootstrap: step %d: empty name", index)
		}
		if _, exists := names[step.Name]; exists {
			return fmt.Errorf("bootstrap: step %d: duplicate name %q", index, step.Name)
		}
		names[step.Name] = struct{}{}
		if err := step.Command.Validate(); err != nil {
			return fmt.Errorf("bootstrap: step %q command: %w", step.Name, err)
		}
	}
	return nil
}
