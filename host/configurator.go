package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/justusperillieux/executor"
	"github.com/justusperillieux/systemd"
)

const unitFileMode fs.FileMode = 0o644

// ManagedUnit is a systemd unit that a Plan writes to Path and starts.
// Enable additionally enables it; units are never disabled.
type ManagedUnit struct {
	Unit   systemd.Unit
	Path   string
	Enable bool
}

// Plan describes a host configuration: commands to run before the units are
// written, the units, and commands to run after they have started.
type Plan struct {
	Preflight  []executor.Command
	Units      []ManagedUnit
	Postflight []executor.Command
}

// FileWriter writes a file atomically: readers see either the old or the
// complete new content with the given mode. It must honour cancellation of
// the context.
type FileWriter interface {
	WriteAtomic(context.Context, string, []byte, fs.FileMode) error
}

// Configurator applies Plans through an executor, a systemd manager and a
// file writer. It holds no state of its own; it is safe for concurrent use
// if its collaborators are, though concurrent plans for the same units
// interleave.
type Configurator struct {
	executor executor.Executor
	manager  systemd.Manager
	writer   FileWriter
}

// NewConfigurator returns a Configurator. It returns an error if any
// collaborator is nil, including a typed nil.
func NewConfigurator(executor executor.Executor, manager systemd.Manager, writer FileWriter) (*Configurator, error) {
	if isNil(executor) {
		return nil, errors.New("host: nil executor")
	}
	if isNil(manager) {
		return nil, errors.New("host: nil systemd manager")
	}
	if isNil(writer) {
		return nil, errors.New("host: nil file writer")
	}
	return &Configurator{executor: executor, manager: manager, writer: writer}, nil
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

// Apply validates every command and renders every unit before it changes
// anything. It then runs the preflight commands, writes the unit files with
// mode 0644, reloads the manager if there are units, enables the units that
// ask for it, starts each unit in order with JobModeReplace and waits for
// its job, and finally runs the postflight commands. It stops at the first
// error, including a start job that does not finish with JobOutcomeDone,
// and checks ctx before every step; changes already made are not rolled
// back.
func (c *Configurator) Apply(ctx context.Context, plan Plan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rendered, err := renderPlan(plan)
	if err != nil {
		return err
	}
	for _, command := range plan.Preflight {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := c.executor.Run(ctx, command); err != nil {
			return err
		}
	}
	for _, unit := range rendered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.writer.WriteAtomic(ctx, unit.path, unit.data, unitFileMode); err != nil {
			return err
		}
	}
	if len(rendered) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.manager.Reload(ctx); err != nil {
			return err
		}
	}
	for _, unit := range plan.Units {
		if unit.Enable {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := c.manager.Enable(ctx, unit.Unit.Name); err != nil {
				return err
			}
		}
	}
	for _, unit := range plan.Units {
		if err := ctx.Err(); err != nil {
			return err
		}
		job, err := c.manager.Start(ctx, unit.Unit.Name, systemd.JobModeReplace)
		if err != nil {
			return err
		}
		result, err := c.manager.Wait(ctx, job)
		if err != nil {
			return err
		}
		if result.Outcome != systemd.JobOutcomeDone {
			return fmt.Errorf("host: start %q completed with outcome %q", unit.Unit.Name, result.Outcome)
		}
	}
	for _, command := range plan.Postflight {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := c.executor.Run(ctx, command); err != nil {
			return err
		}
	}
	return nil
}

type renderedUnit struct {
	path string
	data []byte
}

func renderPlan(plan Plan) ([]renderedUnit, error) {
	for index, command := range plan.Preflight {
		if err := command.Validate(); err != nil {
			return nil, fmt.Errorf("host: preflight command %d: %w", index, err)
		}
	}
	for index, command := range plan.Postflight {
		if err := command.Validate(); err != nil {
			return nil, fmt.Errorf("host: postflight command %d: %w", index, err)
		}
	}
	rendered := make([]renderedUnit, 0, len(plan.Units))
	for index, unit := range plan.Units {
		if unit.Path == "" {
			return nil, fmt.Errorf("host: unit %d: empty path", index)
		}
		var buffer bytes.Buffer
		if err := systemd.Render(&buffer, unit.Unit); err != nil {
			return nil, fmt.Errorf("host: unit %d: %w", index, err)
		}
		rendered = append(rendered, renderedUnit{path: unit.Path, data: append([]byte(nil), buffer.Bytes()...)})
	}
	return rendered, nil
}

// OSFileWriter is a FileWriter for the local file system. It is safe for
// concurrent use.
type OSFileWriter struct{}

// WriteAtomic writes data to a temporary file in the directory of path,
// sets mode, syncs and renames it over path, and syncs the directory. The
// temporary file is removed on failure. Cancellation of ctx is checked
// before and after writing and last immediately before the rename.
func (OSFileWriter) WriteAtomic(ctx context.Context, path string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	temp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(mode); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	cleanup = false
	dirFile, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(dirFile.Sync(), dirFile.Close())
}
