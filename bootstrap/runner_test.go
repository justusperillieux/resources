package bootstrap_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/justusperillieux/executor"

	"github.com/justusperillieux/resources/bootstrap"
)

// FR-RES-24
func TestRunnerRunsStepsInOrder(t *testing.T) {
	executor := &recordingExecutor{}
	runner := bootstrap.Runner{Executor: executor}
	steps := []bootstrap.Step{
		{Name: "prepare", Command: executorCommand("prepare")},
		{Name: "install", Command: executorCommand("install")},
	}

	results, err := runner.Run(context.Background(), steps)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got, want := executor.paths, []string{"prepare", "install"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %#v, want %#v", got, want)
	}
	if got, want := exitCodes(results), []int{0, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exit codes = %#v, want %#v", got, want)
	}
}

// FR-RES-24
func TestRunnerStopsOnFirstExitErrorAndReturnsCompletedResults(t *testing.T) {
	exitErr := &executor.ExitError{Result: executor.Result{ExitCode: 17}, Cause: errors.New("failed")}
	executor := &recordingExecutor{failures: map[string]error{"install": exitErr}}
	runner := bootstrap.Runner{Executor: executor}
	steps := []bootstrap.Step{
		{Name: "prepare", Command: executorCommand("prepare")},
		{Name: "install", Command: executorCommand("install")},
		{Name: "never", Command: executorCommand("never")},
	}

	results, err := runner.Run(context.Background(), steps)
	if !errors.Is(err, exitErr) {
		t.Fatalf("Run() error = %v, want %v", err, exitErr)
	}

	if got, want := executor.paths, []string{"prepare", "install"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %#v, want %#v", got, want)
	}
	if got, want := exitCodes(results), []int{0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("completed results = %#v, want %#v", got, want)
	}
}

// FR-RES-24
func TestRunnerReturnsCompletedResultsForFirstGenericError(t *testing.T) {
	runErr := errors.New("network unavailable")
	executor := &recordingExecutor{failures: map[string]error{"install": runErr}}
	runner := bootstrap.Runner{Executor: executor}
	steps := []bootstrap.Step{
		{Name: "prepare", Command: executorCommand("prepare")},
		{Name: "install", Command: executorCommand("install")},
		{Name: "never", Command: executorCommand("never")},
	}

	results, err := runner.Run(context.Background(), steps)
	if !errors.Is(err, runErr) {
		t.Fatalf("Run() error = %v, want %v", err, runErr)
	}
	if got, want := executor.paths, []string{"prepare", "install"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %#v, want %#v", got, want)
	}
	if got, want := exitCodes(results), []int{0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("completed results = %#v, want %#v", got, want)
	}
}

// FR-RES-24
func TestRunnerValidatesStepsBeforeRunningAnyCommand(t *testing.T) {
	tests := map[string][]bootstrap.Step{
		"empty name": {
			{Name: "", Command: executorCommand("prepare")},
		},
		"duplicate name": {
			{Name: "prepare", Command: executorCommand("prepare")},
			{Name: "prepare", Command: executorCommand("again")},
		},
		"empty command path": {
			{Name: "prepare", Command: executor.Command{}},
		},
	}
	for name, steps := range tests {
		t.Run(name, func(t *testing.T) {
			executor := &recordingExecutor{}
			runner := bootstrap.Runner{Executor: executor}

			results, err := runner.Run(context.Background(), steps)
			if err == nil {
				t.Fatal("Run() error = nil, want error")
			}
			if len(results) != 0 {
				t.Fatalf("results = %#v, want none", results)
			}
			if len(executor.paths) != 0 {
				t.Fatalf("paths = %#v, want no commands", executor.paths)
			}
		})
	}
}

// FR-RES-24
func TestRunnerHonorsCanceledContextBeforeRunningAnyCommand(t *testing.T) {
	executor := &recordingExecutor{}
	runner := bootstrap.Runner{Executor: executor}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, err := runner.Run(ctx, []bootstrap.Step{{Name: "prepare", Command: executorCommand("prepare")}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want none", results)
	}
	if len(executor.paths) != 0 {
		t.Fatalf("paths = %#v, want no commands", executor.paths)
	}
}

// FR-RES-24
func TestRunnerRejectsTypedNilExecutor(t *testing.T) {
	var collaborator *recordingExecutor
	runner := bootstrap.Runner{Executor: collaborator}

	if _, err := runner.Run(context.Background(), []bootstrap.Step{{Name: "prepare", Command: executorCommand("prepare")}}); err == nil {
		t.Fatal("Run() error = nil, want nil executor error")
	}
}

func executorCommand(path string) executor.Command {
	return executor.Command{Path: path}
}

func exitCodes(results []executor.Result) []int {
	codes := make([]int, len(results))
	for index, result := range results {
		codes[index] = result.ExitCode
	}
	return codes
}

type recordingExecutor struct {
	paths    []string
	failures map[string]error
}

func (e *recordingExecutor) Run(_ context.Context, command executor.Command) (executor.Result, error) {
	e.paths = append(e.paths, command.Path)
	if err := e.failures[command.Path]; err != nil {
		return executor.Result{}, err
	}
	return executor.Result{ExitCode: 0}, nil
}

func (*recordingExecutor) Start(context.Context, executor.Command) (executor.Process, error) {
	return nil, errors.New("unexpected Start")
}
