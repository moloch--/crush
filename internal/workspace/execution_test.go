package workspace

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type workspaceExecution struct {
	execution.Local
	opts     shell.RunOptions
	streamed bool
}

func (e *workspaceExecution) RunAndPersist(_ context.Context, opts shell.RunOptions, _ shell.PersistFunc) (shell.CaptureResult, error) {
	e.opts = opts
	return shell.CaptureResult{Output: "captured", ExitCode: 7}, nil
}

func (e *workspaceExecution) RunAndCaptureStream(_ context.Context, opts shell.RunOptions, output func(string)) (shell.CaptureResult, error) {
	e.opts, e.streamed = opts, true
	output("chunk")
	return shell.CaptureResult{Output: "streamed", ExitCode: 8}, nil
}

func TestAppWorkspaceUsesExecutionEnvironment(t *testing.T) {
	t.Parallel()

	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "capture", true: "stream"}[stream], func(t *testing.T) {
			t.Parallel()
			environment := &workspaceExecution{}
			a := app.NewForTest(t.Context(), app.WithEnvironment(environment))
			t.Cleanup(a.ShutdownForTest)
			dir := t.TempDir()
			store := config.NewTestStoreAt(dir, &config.Config{Options: &config.Options{}})
			w := NewAppWorkspace(a, store)
			var output func(string, bool)
			var chunks []string
			if stream {
				output = func(chunk string, replace bool) {
					require.False(t, replace)
					chunks = append(chunks, chunk)
				}
			}
			result, err := w.AgentRunShellCommand(t.Context(), "", "not-a-local-command", 123, output, false)
			require.NoError(t, err)
			require.Equal(t, dir, environment.opts.Cwd)
			require.Equal(t, "not-a-local-command", environment.opts.Command)
			require.Equal(t, 123, environment.opts.TermWidth)
			require.Equal(t, stream, environment.streamed)
			if stream {
				require.Equal(t, []string{"chunk"}, chunks)
				require.Equal(t, "streamed", result.Output)
				require.Equal(t, 8, result.ExitCode)
			} else {
				require.Equal(t, "captured", result.Output)
				require.Equal(t, 7, result.ExitCode)
			}
		})
	}
}
