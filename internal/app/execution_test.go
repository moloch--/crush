package app

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/lsp"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

func TestExecutionJobsFollowAppLifetime(t *testing.T) {
	t.Parallel()

	jobs := &appExecutionJobs{}
	environment := appExecutionEnvironment{Environment: execution.NewLocal(), jobs: jobs}
	app := NewForTest(t.Context(), WithEnvironment(environment))
	// Supply only the services full shutdown needs beyond NewForTest's
	// event machinery; no database or language server is started.
	app.LSPManager = lsp.NewManager(config.NewTestStore(&config.Config{}))
	app.Sessions = appExecutionSessions{}
	shutdown := sync.OnceFunc(app.Shutdown)
	t.Cleanup(shutdown)

	otherApp := &App{}
	t.Cleanup(func() { jobs.LocalJobs.KillOwned(context.Background(), otherApp) })
	start := func(owner *App) execution.Job {
		t.Helper()
		job, err := jobs.Start(t.Context(), shell.JobScope{Owner: owner, Session: "parent"}, &shell.Options{
			WorkingDir: t.TempDir(),
			Run: func(ctx context.Context, _, _ io.Writer) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}, "waiting", "", 1)
		require.NoError(t, err)
		job.MarkBackground()
		return job
	}
	owned, foreign := start(app), start(otherApp)

	require.Equal(t, 1, app.RunningBackgroundJobs(t.Context(), "child"))
	require.Equal(t, shell.JobScope{Owner: app, Session: "parent"}, jobs.counted)
	require.Zero(t, app.RunningBackgroundJobs(t.Context(), "missing"))

	shutdown()
	require.Same(t, app, jobs.killed)
	require.True(t, owned.IsDone(), "shutdown must clean up the injected manager's jobs")
	require.False(t, foreign.IsDone(), "shutdown must preserve another app's jobs")
}

type appExecutionEnvironment struct {
	execution.Environment
	jobs execution.Jobs
}

func (e appExecutionEnvironment) Jobs() execution.Jobs { return e.jobs }

type appExecutionJobs struct {
	execution.LocalJobs
	counted shell.JobScope
	killed  any
}

func (j *appExecutionJobs) Running(scope shell.JobScope) int {
	j.counted = scope
	return j.LocalJobs.Running(scope)
}

func (j *appExecutionJobs) KillOwned(ctx context.Context, owner any) {
	j.killed = owner
	j.LocalJobs.KillOwned(ctx, owner)
}

type appExecutionSessions struct {
	session.Service
}

func (appExecutionSessions) Get(_ context.Context, id string) (session.Session, error) {
	switch id {
	case "child":
		return session.Session{ID: id, ParentSessionID: "parent"}, nil
	case "parent":
		return session.Session{ID: id}, nil
	default:
		return session.Session{}, errors.New("session not found")
	}
}

func (appExecutionSessions) Close() {}
