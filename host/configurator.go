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

type ManagedUnit struct {
	Unit   systemd.Unit
	Path   string
	Enable bool
}

type Plan struct {
	Preflight  []executor.Command
	Units      []ManagedUnit
	Postflight []executor.Command
}

type FileWriter interface {
	WriteAtomic(context.Context, string, []byte, fs.FileMode) error
}

type Configurator struct {
	executor executor.Executor
	manager  systemd.Manager
	writer   FileWriter
}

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

type OSFileWriter struct{}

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
