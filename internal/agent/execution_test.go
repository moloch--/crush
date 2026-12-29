package agent

import (
	"context"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/stretchr/testify/require"
)

type testExecutionEnvironment struct{ execution.Local }

func TestToolEnvironmentPreservesCallContext(t *testing.T) {
	t.Parallel()

	environment := &testExecutionEnvironment{}
	inner := &fakeTool{name: "view", resp: fantasy.NewTextResponse("ok")}
	wrapped := wrapToolsWithHooks([]fantasy.AgentTool{inner}, nil, environment)
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), tools.SessionIDContextKey, "session"))
	defer cancel()

	response, err := wrapped[0].Run(ctx, fantasy.ToolCall{ID: "call", Name: "view"})
	require.NoError(t, err)
	require.Equal(t, "ok", response.Content)
	require.Same(t, environment, execution.FromContext(inner.gotCtx))
	require.Equal(t, "session", tools.GetSessionFromContext(inner.gotCtx))
	cancel()
	require.ErrorIs(t, inner.gotCtx.Err(), context.Canceled)
}

func TestToolEnvironmentPreservesHookDenial(t *testing.T) {
	t.Parallel()

	inner := &fakeTool{name: "bash"}
	runner := newRunner(t, `echo '{"decision":"deny","reason":"blocked"}'`)
	wrapped := wrapToolsWithHooks([]fantasy.AgentTool{inner}, runner, &testExecutionEnvironment{})
	response, err := wrapped[0].Run(t.Context(), fantasy.ToolCall{ID: "call", Name: "bash"})
	require.NoError(t, err)
	require.True(t, response.IsError)
	require.Contains(t, response.Content, "blocked")
	require.False(t, inner.called)
}
