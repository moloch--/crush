// Package execution defines the local execution dependencies of a workspace.
// Its adapters retain the existing shell and filesystem implementations.
package execution

import (
	"context"

	"github.com/charmbracelet/crush/internal/shell"
)

// Environment supplies the filesystem, shell runner, and jobs used by a
// workspace. The interfaces describe in-process behavior, not a wire protocol.
type Environment interface {
	FS() FileSystem
	Jobs() Jobs
	Processes() ProcessRunner
	Run(context.Context, shell.RunOptions) error
	RunAndCapture(context.Context, shell.RunOptions) (shell.CaptureResult, error)
	RunAndCapturePTY(context.Context, shell.RunOptions) (shell.CaptureResult, error)
	RunAndCaptureStream(context.Context, shell.RunOptions, func(string)) (shell.CaptureResult, error)
	RunAndPersist(context.Context, shell.RunOptions, shell.PersistFunc) (shell.CaptureResult, error)
}

// Local delegates execution to the current process's existing infrastructure.
// Its zero value is ready to use and shares the process-wide job manager.
type Local struct{}

// NewLocal returns an environment using the current machine.
func NewLocal() Environment { return Local{} }

func (Local) FS() FileSystem { return LocalFileSystem{} }

func (Local) Jobs() Jobs { return LocalJobs{} }

func (Local) Processes() ProcessRunner { return LocalProcesses{} }

func (Local) Run(ctx context.Context, opts shell.RunOptions) error {
	return shell.Run(ctx, opts)
}

func (Local) RunAndCapture(ctx context.Context, opts shell.RunOptions) (shell.CaptureResult, error) {
	return shell.RunAndCapture(ctx, opts)
}

func (Local) RunAndCapturePTY(ctx context.Context, opts shell.RunOptions) (shell.CaptureResult, error) {
	return shell.RunAndCapturePTY(ctx, opts)
}

func (Local) RunAndCaptureStream(ctx context.Context, opts shell.RunOptions, output func(string)) (shell.CaptureResult, error) {
	return shell.RunAndCaptureStream(ctx, opts, output)
}

func (Local) RunAndPersist(ctx context.Context, opts shell.RunOptions, persist shell.PersistFunc) (shell.CaptureResult, error) {
	return shell.RunAndPersist(ctx, opts, persist)
}

type environmentKey struct{}

// WithEnvironment binds environment to a call without changing its existing
// context values or cancellation. A nil environment selects local execution.
func WithEnvironment(ctx context.Context, environment Environment) context.Context {
	if environment == nil {
		environment = NewLocal()
	}
	return context.WithValue(ctx, environmentKey{}, environment)
}

// FromContext returns the call's environment. Standalone tools and existing
// callers without an injected environment retain local execution.
func FromContext(ctx context.Context) Environment {
	if environment, ok := ctx.Value(environmentKey{}).(Environment); ok {
		return environment
	}
	return NewLocal()
}
