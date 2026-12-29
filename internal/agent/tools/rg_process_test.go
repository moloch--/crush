package tools

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/execution"
	"github.com/stretchr/testify/require"
)

type rgProcessEnvironment struct {
	execution.Local
	runner execution.ProcessRunner
}

func (e rgProcessEnvironment) Processes() execution.ProcessRunner { return e.runner }

type recordingRgRunner struct {
	lookup string
	name   string
	args   []string
	cmd    *recordingRgCommand
}

func (r *recordingRgRunner) LookPath(_ context.Context, name string) (string, error) {
	r.lookup = name
	return "environment-rg", nil
}

func (r *recordingRgRunner) Command(_ context.Context, name string, args ...string) execution.ProcessCommand {
	r.name = name
	r.args = slices.Clone(args)
	return r.cmd
}

type recordingRgCommand struct {
	output  string
	dir     string
	stderr  io.Writer
	started bool
	waited  bool
}

func (c *recordingRgCommand) SetDir(dir string) { c.dir = dir }

func (c *recordingRgCommand) SetStderr(w io.Writer) { c.stderr = w }

func (c *recordingRgCommand) StdoutPipe() (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(c.output)), nil
}

func (c *recordingRgCommand) Start() error { c.started = true; return nil }

func (c *recordingRgCommand) Wait() error { c.waited = true; return nil }

func rgProcessContext(ctx context.Context, runner execution.ProcessRunner) context.Context {
	return execution.WithEnvironment(ctx, rgProcessEnvironment{runner: runner})
}

func TestRipgrepSearchUsesEnvironmentProcesses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "match.txt")
	require.NoError(t, os.WriteFile(path, []byte("needle\n"), 0o644))
	cmd := &recordingRgCommand{output: rgEvent(t, "match", path, 1, "needle")}
	runner := &recordingRgRunner{cmd: cmd}
	ctx := rgProcessContext(t.Context(), runner)
	matches, truncated, err := searchWithRipgrep(ctx, "needle", dir, "*.txt", 10)
	require.NoError(t, err)
	require.False(t, truncated)
	require.Len(t, matches, 1)
	require.Equal(t, path, matches[0].path)
	require.Equal(t, "rg", runner.lookup)
	require.Equal(t, "environment-rg", runner.name)
	require.Equal(t, []string{"-e", "needle", "--", dir}, runner.args[len(runner.args)-4:])
	require.True(t, cmd.started)
	require.True(t, cmd.waited)
}

func TestRipgrepGlobUsesEnvironmentProcesses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cmd := &recordingRgCommand{output: "match.go\x00"}
	runner := &recordingRgRunner{cmd: cmd}
	matches, truncated, err := globFiles(rgProcessContext(t.Context(), runner), "*.go", dir, 10)
	require.NoError(t, err)
	require.False(t, truncated)
	require.Equal(t, []string{filepath.Join(dir, "match.go")}, matches)
	require.Equal(t, "rg", runner.lookup)
	require.Equal(t, "environment-rg", runner.name)
	require.Equal(t, []string{"--files", "--null", "--glob", "/*.go"}, runner.args)
	require.Equal(t, dir, cmd.dir)
	require.NotNil(t, cmd.stderr)
	require.True(t, cmd.started)
	require.True(t, cmd.waited)
}
