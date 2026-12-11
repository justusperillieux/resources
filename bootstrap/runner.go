package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/justusperillieux/executor"
)

// Step is one named bootstrap command. Names are unique within a run.
type Step struct {
	Name    string
	Command executor.Command
}

// Runner runs bootstrap steps in order through Executor. A Runner holds no
// state of its own; it is safe for concurrent use if its Executor is.
type Runner struct {
	Executor executor.Executor
}

// Run validates every step (non-empty, unique names and valid commands)
// before running any of them, then runs them in order and stops at the
// first error. It returns the results of the steps that completed, in
// order, and the error of the failed step. It fails before running anything
// if ctx is cancelled or Executor is nil, including a typed nil, and checks
// ctx again before every step.
func (r Runner) Run(ctx context.Context, steps []Step) ([]executor.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if isNil(r.Executor) {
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
