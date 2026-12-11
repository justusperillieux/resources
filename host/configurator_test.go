package host_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/justusperillieux/executor"
	"github.com/justusperillieux/systemd"

	"github.com/justusperillieux/resources/host"
)

// FR-RES-21
func TestConfiguratorRendersBeforeReloadAndStart(t *testing.T) {
	events := []string{}
	plan := host.Plan{
		Units: []host.ManagedUnit{{
			Unit:   minimalUnit("agent.service"),
			Path:   "/etc/systemd/system/agent.service",
			Enable: true,
		}},
	}
	configurator, err := host.NewConfigurator(fakeExecutor{}, recordingManager{events: &events}, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	if err := configurator.Apply(context.Background(), plan); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	want := []string{"write:agent.service:0644", "reload", "enable:agent.service", "start:agent.service:replace", "wait:agent.service:done"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %#v, want %#v", events, want)
	}
}

// FR-RES-21
func TestConfiguratorRendersAllUnitsBeforeAnyMutation(t *testing.T) {
	events := []string{}
	plan := host.Plan{
		Units: []host.ManagedUnit{
			{Unit: minimalUnit("one.service"), Path: "/etc/systemd/system/one.service", Enable: true},
			{Unit: minimalUnit("two.service"), Path: "/etc/systemd/system/two.service", Enable: true},
		},
	}
	configurator, err := host.NewConfigurator(fakeExecutor{}, recordingManager{events: &events}, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	if err := configurator.Apply(context.Background(), plan); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	wantPrefix := []string{"write:one.service:0644", "write:two.service:0644", "reload"}
	if !reflect.DeepEqual(events[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("events prefix = %#v, want %#v", events[:len(wantPrefix)], wantPrefix)
	}
}

// FR-RES-21
func TestConfiguratorRunsPreflightAndPostflightAroundUnitMutation(t *testing.T) {
	events := []string{}
	plan := host.Plan{
		Preflight:  []executor.Command{{Path: "preflight"}},
		Units:      []host.ManagedUnit{{Unit: minimalUnit("agent.service"), Path: "/etc/systemd/system/agent.service"}},
		Postflight: []executor.Command{{Path: "postflight"}},
	}
	configurator, err := host.NewConfigurator(recordingExecutor{events: &events}, recordingManager{events: &events}, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	if err := configurator.Apply(context.Background(), plan); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	want := []string{"run:preflight", "write:agent.service:0644", "reload", "start:agent.service:replace", "wait:agent.service:done", "run:postflight"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %#v, want %#v", events, want)
	}
}

// FR-RES-21
func TestConfiguratorEnableOnlyWhenRequestedAndNeverDisables(t *testing.T) {
	events := []string{}
	plan := host.Plan{
		Units: []host.ManagedUnit{
			{Unit: minimalUnit("enabled.service"), Path: "/etc/systemd/system/enabled.service", Enable: true},
			{Unit: minimalUnit("runtime.service"), Path: "/etc/systemd/system/runtime.service", Enable: false},
		},
	}
	manager := recordingManager{events: &events}
	configurator, err := host.NewConfigurator(fakeExecutor{}, manager, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	if err := configurator.Apply(context.Background(), plan); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	for _, event := range events {
		if event == "disable:runtime.service" {
			t.Fatalf("Apply() disabled unit with Enable=false: %#v", events)
		}
	}
	want := []string{
		"write:enabled.service:0644",
		"write:runtime.service:0644",
		"reload",
		"enable:enabled.service",
		"start:enabled.service:replace",
		"wait:enabled.service:done",
		"start:runtime.service:replace",
		"wait:runtime.service:done",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %#v, want %#v", events, want)
	}
}

// FR-RES-22
func TestConfiguratorStopsAfterFailedStartJob(t *testing.T) {
	events := []string{}
	manager := recordingManager{events: &events, outcomes: map[systemd.UnitName]systemd.JobOutcome{
		"one.service": systemd.JobOutcomeFailed,
	}}
	configurator, err := host.NewConfigurator(recordingExecutor{events: &events}, manager, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	err = configurator.Apply(context.Background(), host.Plan{
		Units: []host.ManagedUnit{
			{Unit: minimalUnit("one.service"), Path: "/etc/systemd/system/one.service"},
			{Unit: minimalUnit("two.service"), Path: "/etc/systemd/system/two.service"},
		},
		Postflight: []executor.Command{{Path: "postflight"}},
	})
	if err == nil {
		t.Fatal("Apply() error = nil, want failed job outcome")
	}
	want := []string{
		"write:one.service:0644", "write:two.service:0644", "reload",
		"start:one.service:replace", "wait:one.service:failed",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %#v, want %#v", events, want)
	}
}

// FR-RES-21, FR-RES-22
func TestConfiguratorFailsBeforeMutationWhenRenderingAnyUnitFails(t *testing.T) {
	events := []string{}
	plan := host.Plan{
		Units: []host.ManagedUnit{
			{Unit: minimalUnit("valid.service"), Path: "/etc/systemd/system/valid.service"},
			{Unit: systemd.Unit{Name: "invalid.service"}, Path: "/etc/systemd/system/invalid.service"},
		},
	}
	configurator, err := host.NewConfigurator(fakeExecutor{}, recordingManager{events: &events}, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}

	if err := configurator.Apply(context.Background(), plan); !errors.Is(err, systemd.ErrInvalidUnit) {
		t.Fatalf("Apply() error = %v, want invalid unit", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %#v, want no mutations", events)
	}
}

// FR-RES-20, FR-RES-22
func TestConfiguratorValidatesDependenciesAndPlan(t *testing.T) {
	validExecutor := fakeExecutor{}
	validManager := recordingManager{}
	validWriter := recordingWriter{}
	for name, build := range map[string]func() error{
		"nil executor": func() error {
			_, err := host.NewConfigurator(nil, validManager, validWriter)
			return err
		},
		"nil manager": func() error {
			_, err := host.NewConfigurator(validExecutor, nil, validWriter)
			return err
		},
		"nil writer": func() error {
			_, err := host.NewConfigurator(validExecutor, validManager, nil)
			return err
		},
		"typed nil executor": func() error {
			var collaborator *recordingExecutor
			_, err := host.NewConfigurator(collaborator, validManager, validWriter)
			return err
		},
		"typed nil manager": func() error {
			var collaborator *recordingManager
			_, err := host.NewConfigurator(validExecutor, collaborator, validWriter)
			return err
		},
		"typed nil writer": func() error {
			var collaborator *recordingWriter
			_, err := host.NewConfigurator(validExecutor, validManager, collaborator)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := build(); err == nil {
				t.Fatal("NewConfigurator() error = nil, want error")
			}
		})
	}

	configurator, err := host.NewConfigurator(validExecutor, validManager, validWriter)
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}
	for name, plan := range map[string]host.Plan{
		"empty path": {
			Units: []host.ManagedUnit{{Unit: minimalUnit("agent.service")}},
		},
		"invalid preflight command": {
			Preflight: []executor.Command{{}},
		},
		"invalid postflight command": {
			Postflight: []executor.Command{{}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := configurator.Apply(context.Background(), plan); err == nil {
				t.Fatal("Apply() error = nil, want error")
			}
		})
	}
}

// FR-RES-22
func TestConfiguratorHonorsCanceledContextBeforeMutation(t *testing.T) {
	events := []string{}
	configurator, err := host.NewConfigurator(fakeExecutor{}, recordingManager{events: &events}, recordingWriter{events: &events})
	if err != nil {
		t.Fatalf("NewConfigurator() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = configurator.Apply(ctx, host.Plan{
		Units: []host.ManagedUnit{{Unit: minimalUnit("agent.service"), Path: "/etc/systemd/system/agent.service"}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Apply() error = %v, want context.Canceled", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %#v, want no mutations", events)
	}
}

// FR-RES-23
func TestOSFileWriterWriteAtomicReplacesFileWithMode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.service")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	writer := host.OSFileWriter{}
	if err := writer.WriteAtomic(ctx, path, []byte("new"), 0o644); err != nil {
		t.Fatalf("WriteAtomic() error = %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != "new" {
		t.Fatalf("file content = %q, want new", string(data))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("file mode = %v, want 0644", got)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".agent.service.tmp-*"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files left behind = %v", matches)
	}
}

func minimalUnit(name systemd.UnitName) systemd.Unit {
	return systemd.Unit{
		Name: name,
		Sections: []systemd.Section{{
			Name:       "Service",
			Directives: []systemd.Directive{{Key: "ExecStart", Value: "/bin/true"}},
		}},
	}
}

type fakeExecutor struct{}

func (fakeExecutor) Run(context.Context, executor.Command) (executor.Result, error) {
	return executor.Result{}, nil
}

func (fakeExecutor) Start(context.Context, executor.Command) (executor.Process, error) {
	return nil, errors.New("unexpected Start")
}

type recordingExecutor struct {
	events *[]string
}

func (e recordingExecutor) Run(_ context.Context, command executor.Command) (executor.Result, error) {
	*e.events = append(*e.events, "run:"+command.Path)
	return executor.Result{}, nil
}

func (recordingExecutor) Start(context.Context, executor.Command) (executor.Process, error) {
	return nil, errors.New("unexpected Start")
}

type recordingWriter struct {
	events *[]string
}

func (w recordingWriter) WriteAtomic(_ context.Context, path string, _ []byte, mode fs.FileMode) error {
	if w.events != nil {
		*w.events = append(*w.events, "write:"+filepath.Base(path)+":"+fmt.Sprintf("%04o", mode.Perm()))
	}
	return nil
}

type recordingManager struct {
	events   *[]string
	outcomes map[systemd.UnitName]systemd.JobOutcome
}

func (recordingManager) Close() error { return nil }

func (m recordingManager) Reload(context.Context) error {
	if m.events != nil {
		*m.events = append(*m.events, "reload")
	}
	return nil
}

func (m recordingManager) Enable(_ context.Context, unit systemd.UnitName) error {
	if m.events != nil {
		*m.events = append(*m.events, "enable:"+string(unit))
	}
	return nil
}

func (m recordingManager) Disable(_ context.Context, unit systemd.UnitName) error {
	if m.events != nil {
		*m.events = append(*m.events, "disable:"+string(unit))
	}
	return nil
}

func (m recordingManager) Start(_ context.Context, unit systemd.UnitName, mode systemd.JobMode) (systemd.Job, error) {
	if m.events != nil {
		*m.events = append(*m.events, "start:"+string(unit)+":"+string(mode))
	}
	return systemd.Job{ID: 1, Unit: unit}, nil
}

func (recordingManager) Stop(context.Context, systemd.UnitName, systemd.JobMode) (systemd.Job, error) {
	return systemd.Job{}, errors.New("unexpected Stop")
}

func (recordingManager) Restart(context.Context, systemd.UnitName, systemd.JobMode) (systemd.Job, error) {
	return systemd.Job{}, errors.New("unexpected Restart")
}

func (recordingManager) State(context.Context, systemd.UnitName) (systemd.UnitState, error) {
	return systemd.UnitState{}, errors.New("unexpected State")
}

func (recordingManager) StartTransient(context.Context, systemd.TransientUnit) (systemd.Job, error) {
	return systemd.Job{}, errors.New("unexpected StartTransient")
}

func (m recordingManager) Wait(_ context.Context, job systemd.Job) (systemd.JobResult, error) {
	outcome := systemd.JobOutcomeDone
	if configured, ok := m.outcomes[job.Unit]; ok {
		outcome = configured
	}
	if m.events != nil {
		*m.events = append(*m.events, "wait:"+string(job.Unit)+":"+string(outcome))
	}
	return systemd.JobResult{Job: job, Outcome: outcome}, nil
}
