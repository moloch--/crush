package backend

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type backendExecution struct {
	execution.Local
	opts shell.RunOptions
}

func (e *backendExecution) RunAndPersist(_ context.Context, opts shell.RunOptions, persist shell.PersistFunc) (shell.CaptureResult, error) {
	e.opts = opts
	result := shell.CaptureResult{Output: "environment output", ExitCode: 9}
	if persist != nil {
		if err := persist(opts.Command, result.Output, result.ExitCode); err != nil {
			return shell.CaptureResult{}, err
		}
	}
	return result, nil
}

func TestBackendUsesExecutionEnvironment(t *testing.T) {
	t.Parallel()

	b, _ := newTestBackend(t)
	environment := &backendExecution{}
	ws := insertShellWorkspace(t, b, nil, app.WithEnvironment(environment))
	ws.Env = []string{"CRUSH_TEST_EXECUTION=workspace"}
	sess, err := ws.Sessions.Create(t.Context(), "New Session")
	require.NoError(t, err)
	result, err := b.RunShellCommand(t.Context(), ws.ID, proto.ShellCommandRequest{
		SessionID: sess.ID,
		Command:   "not-a-local-command",
		TermWidth: 123,
	})
	require.NoError(t, err)
	require.Equal(t, "environment output", result.Output)
	require.Equal(t, 9, result.ExitCode)
	require.Equal(t, ws.Path, environment.opts.Cwd)
	require.Equal(t, "not-a-local-command", environment.opts.Command)
	require.Equal(t, 123, environment.opts.TermWidth)
	require.Contains(t, environment.opts.Env, "CRUSH_TEST_EXECUTION=workspace")
	stored, err := ws.Messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	require.NotEmpty(t, stored, "execution output must still be persisted by the backend")
}
