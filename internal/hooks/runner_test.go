package hooks

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type shellRunnerFunc func(context.Context, shell.RunOptions) error

func (f shellRunnerFunc) Run(ctx context.Context, opts shell.RunOptions) error {
	return f(ctx, opts)
}

func TestRunnerWithShellRunner(t *testing.T) {
	t.Parallel()

	cwd, projectDir := t.TempDir(), t.TempDir()
	event := preToolEvent("bash", `{"command":"go test ./..."}`)
	var gotOpts shell.RunOptions
	var gotPayload []byte
	var gotEnv []string
	var gotDeadline time.Time
	var calls int
	executor := shellRunnerFunc(func(ctx context.Context, opts shell.RunOptions) error {
		calls++
		gotOpts = opts
		gotEnv = shell.CommandEnv(ctx, opts.Env, false)
		gotDeadline, _ = ctx.Deadline()
		var err error
		gotPayload, err = io.ReadAll(opts.Stdin)
		if err != nil {
			return err
		}
		_, err = io.WriteString(opts.Stdout, `{"decision":"deny","reason":"environment policy"}`)
		return err
	})
	r := NewRunner(
		Static(map[string][]HookConfig{EventPreToolUse: {{Command: "environment-hook", Timeout: 5}}}),
		cwd, projectDir,
		WithShellRunner(executor),
		WithCoreutils(func() shell.CoreutilsMode { return shell.CoreutilsSystem }),
		WithBaseEnv(func() []string { return []string{"CRUSH_TEST_BASE=workspace"} }),
		WithShellEnv("CRUSH_TEST_OVERLAY=hook"),
	)
	started := time.Now()
	result := r.Run(t.Context(), event)

	require.Equal(t, 1, calls)
	require.Equal(t, "environment-hook", gotOpts.Command)
	require.Equal(t, cwd, gotOpts.Cwd)
	require.Equal(t, shell.CoreutilsSystem, gotOpts.Coreutils)
	require.Empty(t, gotOpts.BlockFuncs)
	require.NotNil(t, gotOpts.Stderr)
	require.Contains(t, gotOpts.Env, "CRUSH_TEST_BASE=workspace")
	require.Contains(t, gotOpts.Env, "CRUSH_PROJECT_DIR="+projectDir)
	require.Contains(t, gotOpts.Env, "CRUSH_TOOL_NAME=bash")
	require.Contains(t, gotEnv, "CRUSH_TEST_OVERLAY=hook")
	var payload Payload
	require.NoError(t, json.Unmarshal(gotPayload, &payload))
	require.Equal(t, EventPreToolUse, payload.Event)
	require.Equal(t, "sess", payload.SessionID)
	require.Equal(t, cwd, payload.CWD)
	require.Equal(t, "bash", payload.ToolName)
	require.JSONEq(t, `{"command":"go test ./..."}`, string(payload.ToolInput))
	require.False(t, gotDeadline.IsZero())
	require.WithinDuration(t, started.Add(5*time.Second), gotDeadline, time.Second)
	require.Equal(t, DecisionDeny, result.Decision)
	require.Equal(t, "environment policy", result.Reason)
}
