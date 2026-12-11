package resources_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	coordinationmemory "github.com/justusperillieux/distributed-coordination/memory"
	"github.com/justusperillieux/executor"
	"github.com/justusperillieux/selection"
	"github.com/justusperillieux/systemd"

	resources "github.com/justusperillieux/resources"
	"github.com/justusperillieux/resources/backend/memory"
	"github.com/justusperillieux/resources/bootstrap"
	"github.com/justusperillieux/resources/host"
)

// FR-RES-04
func ExampleSelect() {
	inventory := exampleInventory{
		{
			ID:       "resource-a",
			Kind:     "worker",
			Provider: "lab",
			Facts: selection.Facts{
				"region": selection.String("eu"),
				"warm":   selection.Boolean(false),
			},
			Capacity: map[string]resources.Quantity{"memory_bytes": 16 << 30},
			State:    resources.StateAvailable,
		},
		{
			ID:       "resource-b",
			Kind:     "worker",
			Provider: "lab",
			Facts: selection.Facts{
				"region": selection.String("eu"),
				"warm":   selection.Boolean(true),
			},
			Capacity: map[string]resources.Quantity{"memory_bytes": 32 << 30},
			State:    resources.StateAvailable,
		},
	}

	selected, err := resources.Select(context.Background(), inventory, resources.Request{
		Requirements: []selection.Requirement{{
			Key:      "region",
			Operator: selection.Equal,
			Values:   []selection.Value{selection.String("eu")},
		}},
		Scores: []selection.ScoreRule{{
			Name: "prefer-warm",
			Requirement: selection.Requirement{
				Key:      "warm",
				Operator: selection.Equal,
				Values:   []selection.Value{selection.Boolean(true)},
			},
			Weight: 10,
		}},
		Capacity: map[string]resources.Quantity{"memory_bytes": 24 << 30},
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(selected.Descriptor.ID, selected.Score)
	// Output: resource-b 10
}

// FR-RES-10
func ExampleAllocator_Allocate() {
	inventory := exampleInventory{{
		ID:       "resource-a",
		Kind:     "worker",
		Provider: "lab",
		Capacity: map[string]resources.Quantity{"slots": 1},
		State:    resources.StateAvailable,
	}}
	store := memory.NewClaimStore()
	backend := coordinationmemory.NewBackend(nil)
	allocator, err := resources.NewAllocator(inventory, store, backend, nil)
	if err != nil {
		panic(err)
	}

	claim, err := allocator.Allocate(context.Background(), resources.AllocationRequest{
		ClaimID: "claim-a",
		Owner:   "scheduler",
		Resource: resources.Request{
			Capacity: map[string]resources.Quantity{"slots": 1},
		},
		Rights: []resources.Right{resources.RightUse, resources.RightRelease},
		TTL:    time.Minute,
	})
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := allocator.Release(context.Background(), claim.ID); err != nil {
			panic(err)
		}
	}()

	fmt.Println(claim.ResourceID, claim.Fence > 0, claim.State)
	// Output: resource-a true active
}

// FR-RES-21, FR-RES-24
func Example_hostAndBootstrapComposition() {
	events := []string{}
	commandRunner := &exampleExecutor{events: &events}
	manager := &exampleManager{events: &events}
	writer := &exampleWriter{events: &events}
	configurator, err := host.NewConfigurator(commandRunner, manager, writer)
	if err != nil {
		panic(err)
	}

	unit := systemd.Unit{
		Name: "worker.service",
		Sections: []systemd.Section{{
			Name:       "Service",
			Directives: []systemd.Directive{{Key: "ExecStart", Value: "/usr/local/bin/worker"}},
		}},
	}
	if err := configurator.Apply(context.Background(), host.Plan{
		Preflight: []executor.Command{{Path: "prepare-worker"}},
		Units: []host.ManagedUnit{{
			Unit: unit,
			Path: "/etc/systemd/system/worker.service",
		}},
	}); err != nil {
		panic(err)
	}

	runner := bootstrap.Runner{Executor: commandRunner}
	if _, err := runner.Run(context.Background(), []bootstrap.Step{{
		Name:    "join",
		Command: executor.Command{Path: "join-worker"},
	}}); err != nil {
		panic(err)
	}

	fmt.Println(events)
	// Output: [run:prepare-worker write:worker.service:0644 reload start:worker.service:replace wait:worker.service:done run:join-worker]
}

type exampleInventory []resources.Descriptor

func (inventory exampleInventory) List(context.Context) ([]resources.Descriptor, error) {
	return append([]resources.Descriptor(nil), inventory...), nil
}

func (inventory exampleInventory) Get(_ context.Context, id resources.ResourceID) (resources.Descriptor, error) {
	for _, descriptor := range inventory {
		if descriptor.ID == id {
			return descriptor, nil
		}
	}
	return resources.Descriptor{}, resources.ErrResourceNotFound
}

type exampleExecutor struct {
	events *[]string
}

func (e *exampleExecutor) Run(_ context.Context, command executor.Command) (executor.Result, error) {
	*e.events = append(*e.events, "run:"+command.Path)
	return executor.Result{ExitCode: 0}, nil
}

func (*exampleExecutor) Start(context.Context, executor.Command) (executor.Process, error) {
	return nil, errors.New("not used in example")
}

type exampleWriter struct {
	events *[]string
}

func (w *exampleWriter) WriteAtomic(_ context.Context, path string, _ []byte, mode fs.FileMode) error {
	*w.events = append(*w.events, "write:"+filepath.Base(path)+":"+fmt.Sprintf("%04o", mode.Perm()))
	return nil
}

type exampleManager struct {
	events *[]string
}

func (*exampleManager) Close() error { return nil }

func (m *exampleManager) Reload(context.Context) error {
	*m.events = append(*m.events, "reload")
	return nil
}

func (m *exampleManager) Enable(_ context.Context, unit systemd.UnitName) error {
	*m.events = append(*m.events, "enable:"+string(unit))
	return nil
}

func (m *exampleManager) Disable(_ context.Context, unit systemd.UnitName) error {
	*m.events = append(*m.events, "disable:"+string(unit))
	return nil
}

func (m *exampleManager) Start(_ context.Context, unit systemd.UnitName, mode systemd.JobMode) (systemd.Job, error) {
	*m.events = append(*m.events, "start:"+string(unit)+":"+string(mode))
	return systemd.Job{ID: 1, Unit: unit}, nil
}

func (*exampleManager) Stop(context.Context, systemd.UnitName, systemd.JobMode) (systemd.Job, error) {
	return systemd.Job{}, errors.New("not used in example")
}

func (*exampleManager) Restart(context.Context, systemd.UnitName, systemd.JobMode) (systemd.Job, error) {
	return systemd.Job{}, errors.New("not used in example")
}

func (*exampleManager) State(context.Context, systemd.UnitName) (systemd.UnitState, error) {
	return systemd.UnitState{}, errors.New("not used in example")
}

func (*exampleManager) StartTransient(context.Context, systemd.TransientUnit) (systemd.Job, error) {
	return systemd.Job{}, errors.New("not used in example")
}

func (m *exampleManager) Wait(_ context.Context, job systemd.Job) (systemd.JobResult, error) {
	*m.events = append(*m.events, "wait:"+string(job.Unit)+":done")
	return systemd.JobResult{Job: job, Outcome: systemd.JobOutcomeDone}, nil
}
