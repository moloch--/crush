package tools

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

func TestJobToolsUseInjectedExecution(t *testing.T) {
	t.Parallel()

	for _, explicit := range []bool{false, true} {
		name := "context environment"
		if explicit {
			name = "explicit manager overrides context"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			owner := new(int)
			manager := newRoutingJobs(t.TempDir())
			jobs := NewBackgroundJobs(owner, nil, nil)
			environmentJobs := manager
			if explicit {
				jobs = jobs.WithJobs(manager)
				environmentJobs = newRoutingJobs(t.TempDir())
			}
			ctx := execution.WithEnvironment(sessionCtx(t, "session"), jobsEnvironment{
				Environment: execution.NewLocal(), jobs: environmentJobs,
			})
			tool := NewBashTool(
				&mockBashPermissionService{Broker: pubsub.NewBroker[permission.PermissionRequest]()},
				t.TempDir(), t.TempDir(), &config.Attribution{}, "test-model", 17,
				shell.CoreutilsTurtle, nil, jobs, nil, os.Environ, nil, false,
			)
			response := runBashTool(t, tool, ctx, BashParams{Command: "echo routed", Description: "routed"})
			require.False(t, response.IsError, response.Content)
			require.Contains(t, response.Content, "injected output")
			require.Equal(t, shell.JobScope{Owner: owner, Session: "session"}, manager.scope)
			require.Equal(t, "echo routed", manager.command)
			require.Equal(t, 17, manager.limit)
			require.Equal(t, manager.job.Info().ID, manager.removed)

			output := NewJobOutputTool(t.TempDir(), jobs, nil)
			response, err := output.Run(ctx, fantasy.ToolCall{ID: "list", Name: JobOutputToolName, Input: "{}"})
			require.NoError(t, err)
			require.Contains(t, response.Content, manager.job.Info().ID)
			require.Equal(t, 1, manager.listed)

			input := `{"shell_id":"injected-job"}`
			response, err = output.Run(ctx, fantasy.ToolCall{ID: "output", Name: JobOutputToolName, Input: input})
			require.NoError(t, err)
			require.Contains(t, response.Content, "injected output")
			require.True(t, manager.job.readFinished)

			response, err = NewJobKillTool(jobs).Run(ctx, fantasy.ToolCall{ID: "kill", Name: JobKillToolName, Input: input})
			require.NoError(t, err)
			require.False(t, response.IsError, response.Content)
			require.Equal(t, "injected-job", manager.killed)
			require.Equal(t, 2, manager.lookups)
			if explicit {
				require.Empty(t, environmentJobs.command)
				require.Zero(t, environmentJobs.listed)
				require.Zero(t, environmentJobs.lookups)
			}
		})
	}
}

func TestBashExecutionFailureDoesNotFallBack(t *testing.T) {
	t.Parallel()
	manager := newRoutingJobs(t.TempDir())
	manager.startErr = errors.New("execution unavailable")
	ctx := execution.WithEnvironment(sessionCtx(t, "session"), jobsEnvironment{
		Environment: execution.NewLocal(), jobs: manager,
	})
	response := runBashTool(t, newBashToolForTest(t.TempDir()), ctx, BashParams{Command: "echo unexpected local output"})
	require.True(t, response.IsError)
	require.Contains(t, response.Content, "execution unavailable")
	require.NotContains(t, response.Content, "unexpected local output")
}

type jobsEnvironment struct {
	execution.Environment
	jobs execution.Jobs
}

func (e jobsEnvironment) Jobs() execution.Jobs { return e.jobs }

// routingJobs returns a job that never exists in the local shell manager.
// Its methods record which manager each tool uses.
type routingJobs struct {
	job             *routingJob
	scope           shell.JobScope
	command         string
	limit           int
	removed, killed string
	listed, lookups int
	startErr        error
}

func newRoutingJobs(dir string) *routingJobs {
	done := make(chan struct{})
	close(done)
	return &routingJobs{job: &routingJob{
		info: execution.JobInfo{ID: "injected-job", Command: "echo routed", Description: "routed", WorkingDir: dir, StartedAt: time.Now().Add(-time.Second)},
		done: done,
	}}
}

func (m *routingJobs) Start(_ context.Context, scope shell.JobScope, _ *shell.Options, command, _ string, limit int) (execution.Job, error) {
	m.scope, m.command, m.limit = scope, command, limit
	return m.job, m.startErr
}

func (m *routingJobs) Lookup(scope shell.JobScope, id string) (execution.Job, bool) {
	m.lookups++
	return m.job, scope == m.scope && id == m.job.Info().ID
}

func (m *routingJobs) Jobs(scope shell.JobScope) []execution.Job {
	m.listed++
	if scope != m.scope {
		return nil
	}
	return []execution.Job{m.job}
}

func (m *routingJobs) Remove(id string) error {
	m.removed = id
	return nil
}

func (m *routingJobs) Kill(_ context.Context, id string) error {
	m.killed = id
	return nil
}

func (*routingJobs) Running(shell.JobScope) int {
	panic("unexpected Running call")
}

func (*routingJobs) KillOwned(context.Context, any) {
	panic("unexpected KillOwned call")
}

type routingJob struct {
	execution.Job
	info         execution.JobInfo
	done         <-chan struct{}
	readFinished bool
}

func (j *routingJob) Info() execution.JobInfo { return j.info }

func (j *routingJob) Done() <-chan struct{} { return j.done }

func (j *routingJob) GetOutput() (string, string, bool, error) {
	return "injected output", "", true, nil
}

func (j *routingJob) CompletedAt() time.Time { return j.info.StartedAt.Add(time.Second) }

func (j *routingJob) Read() func(bool) {
	return func(sawFinish bool) { j.readFinished = sawFinish }
}
