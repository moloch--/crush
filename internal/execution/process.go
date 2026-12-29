package execution

import (
	"context"
	"io"
	"os/exec"
)

// ProcessRunner discovers and starts native programs using literal arguments.
// Commands inherit the environment's process defaults, including PATH.
type ProcessRunner interface {
	LookPath(context.Context, string) (string, error)
	Command(context.Context, string, ...string) ProcessCommand
}

// ProcessCommand is a command with streamed stdout and bounded lifetime.
// Configure its directory and streams before Start, and call Wait after
// consuming stdout. Non-zero exits report an error with an ExitCode method.
type ProcessCommand interface {
	SetDir(string)
	SetStderr(io.Writer)
	StdoutPipe() (io.ReadCloser, error)
	Start() error
	Wait() error
}

// LocalProcesses launches programs through os/exec with its existing
// argument, stream, cancellation, and exit-error behavior.
type LocalProcesses struct{}

func (LocalProcesses) LookPath(_ context.Context, name string) (string, error) {
	return exec.LookPath(name)
}

func (LocalProcesses) Command(ctx context.Context, name string, args ...string) ProcessCommand {
	return localCommand{cmd: exec.CommandContext(ctx, name, args...)}
}

type localCommand struct {
	cmd *exec.Cmd
}

func (c localCommand) SetDir(dir string) { c.cmd.Dir = dir }

func (c localCommand) SetStderr(w io.Writer) { c.cmd.Stderr = w }

func (c localCommand) StdoutPipe() (io.ReadCloser, error) { return c.cmd.StdoutPipe() }

func (c localCommand) Start() error { return c.cmd.Start() }

func (c localCommand) Wait() error { return c.cmd.Wait() }

var _ ProcessRunner = LocalProcesses{}
