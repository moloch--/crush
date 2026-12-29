package tools

import (
	"context"
	"io"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

type customExecution struct {
	execution.Local
	opts  shell.RunOptions
	input string
}

func (e *customExecution) Run(_ context.Context, opts shell.RunOptions) error {
	e.opts = opts
	input, err := io.ReadAll(opts.Stdin)
	if err != nil {
		return err
	}
	e.input = string(input)
	_, err = io.WriteString(opts.Stdout, "from environment")
	return err
}

func TestCustomToolUsesExecutionEnvironment(t *testing.T) {
	t.Parallel()

	environment := &customExecution{}
	tool := newTestCustomTool(t, config.CustomToolConfig{Command: "not-a-local-command"})
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session")
	ctx = execution.WithEnvironment(ctx, environment)
	result, err := tool.Run(ctx, fantasy.ToolCall{ID: "call", Name: tool.name, Input: `{}`})
	require.NoError(t, err)
	require.False(t, result.IsError, result.Content)
	require.Equal(t, "from environment", result.Content)
	require.Contains(t, environment.opts.Command, "not-a-local-command")
	require.Equal(t, tool.workingDir, environment.opts.Cwd)
	require.Equal(t, "{}", environment.input)
}
