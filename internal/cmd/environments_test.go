package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

type environmentTestWorkspace struct {
	workspace.Workspace
	dir     string
	cfg     *config.Config
	busy    bool
	remote  bool
	stopped bool
}

func (w *environmentTestWorkspace) WorkingDir() string        { return w.dir }
func (w *environmentTestWorkspace) Config() *config.Config    { return w.cfg }
func (w *environmentTestWorkspace) HasLocalFiles() bool       { return !w.remote }
func (w *environmentTestWorkspace) AgentIsBusy() bool         { return w.busy }
func (w *environmentTestWorkspace) SetForeground(bool)        {}
func (w *environmentTestWorkspace) SubscribeTo(func(tea.Msg)) {}

func newEnvironmentTestWorkspace(t *testing.T) *environmentTestWorkspace {
	t.Helper()
	dir := t.TempDir()
	return &environmentTestWorkspace{dir: dir, cfg: &config.Config{
		Options: &config.Options{DataDirectory: filepath.Join(dir, ".crush")},
	}}
}

func TestEnvironmentSwitchKeepsJobsAndWorkspaceIdentity(t *testing.T) {
	t.Parallel()
	first, second := newEnvironmentTestWorkspace(t), newEnvironmentTestWorkspace(t)
	alias := filepath.Join(t.TempDir(), "alias")
	require.NoError(t, os.Symlink(first.dir, alias))
	first.cfg.Environments = map[string]config.EnvironmentProfile{
		"first": {WorkingDir: first.dir}, "second": {WorkingDir: second.dir}, "alias": {WorkingDir: alias},
	}
	pool := newEnvironmentWorkspaces(t.Context(), first)
	jobs := execution.LocalJobs{}
	firstScope := shell.JobScope{Owner: first, Session: "same-session-id"}
	secondScope := shell.JobScope{Owner: second, Session: "same-session-id"}
	t.Cleanup(func() {
		jobs.KillOwned(context.Background(), first)
		jobs.KillOwned(context.Background(), second)
	})
	start := func(scope shell.JobScope, dir string) execution.Job {
		t.Helper()
		job, err := jobs.Start(t.Context(), scope, &shell.Options{
			WorkingDir: dir,
			Run: func(ctx context.Context, _, _ io.Writer) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}, "waiting", "profile job", 1)
		require.NoError(t, err)
		job.MarkBackground()
		return job
	}
	firstJob := start(firstScope, first.dir)
	opened, closed := 0, 0
	pool.open = func(path string) (workspace.Workspace, func(), error) {
		opened++
		require.Equal(t, second.dir, path)
		return second, func() {
			closed++
			second.stopped = true
			jobs.KillOwned(context.Background(), second)
		}, nil
	}

	require.NoError(t, pool.prepare("second"))
	require.Same(t, first, pool.active.workspace, "preparation must not switch the visible workspace")
	pool.activate("second")
	require.Same(t, second, pool.active.workspace)
	require.False(t, firstJob.IsDone())
	require.Equal(t, first.dir, firstJob.Info().WorkingDir)
	_, visible := jobs.Lookup(secondScope, firstJob.Info().ID)
	require.False(t, visible, "the new environment must not expose the old environment's job")
	secondJob := start(secondScope, second.dir)

	require.NoError(t, pool.prepare("alias"))
	pool.activate("alias")
	require.Same(t, first, pool.active.workspace, "a symlink alias must reuse its original App and jobs")
	found, visible := jobs.Lookup(firstScope, firstJob.Info().ID)
	require.True(t, visible)
	require.Equal(t, firstJob.Info().ID, found.Info().ID)
	require.False(t, secondJob.IsDone())
	require.Equal(t, 1, opened)
	require.Zero(t, closed)

	pool.close()
	require.Equal(t, 1, closed)
	require.True(t, secondJob.IsDone())
	require.False(t, firstJob.IsDone(), "the caller still owns initial workspace cleanup")
}

func TestEnvironmentPreparationErrorsPreserveActiveWorkspace(t *testing.T) {
	t.Parallel()
	first := newEnvironmentTestWorkspace(t)
	second := t.TempDir()
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, []byte("file"), 0o600))
	first.cfg.Environments = map[string]config.EnvironmentProfile{
		"first": {WorkingDir: first.dir}, "second": {WorkingDir: second},
		"missing": {WorkingDir: filepath.Join(t.TempDir(), "missing")}, "file": {WorkingDir: file},
	}
	pool := newEnvironmentWorkspaces(t.Context(), first)
	pool.open = func(string) (workspace.Workspace, func(), error) { return nil, nil, errors.New("test open failure") }
	for _, name := range []string{"unknown", "missing", "file", "second"} {
		require.Error(t, pool.prepare(name))
		require.Same(t, first, pool.active.workspace)
		require.Nil(t, pool.prepared)
		require.Len(t, pool.opened, 1)
	}
	first.busy = true
	require.ErrorContains(t, pool.prepare("second"), "agent")
	require.Same(t, first, pool.active.workspace)
}

func TestEnvironmentCatalogKeepsStartupAccessible(t *testing.T) {
	t.Parallel()
	first := newEnvironmentTestWorkspace(t)
	first.cfg.Environments = map[string]config.EnvironmentProfile{"local": {WorkingDir: t.TempDir()}}
	pool := newEnvironmentWorkspaces(t.Context(), first)
	require.Equal(t, "local-2", pool.name)
	require.Len(t, pool.profiles, 2)
	require.NoError(t, pool.prepare("local-2"))
	require.Same(t, pool.active, pool.prepared)

	first.remote = true
	require.Empty(t, newEnvironmentWorkspaces(t.Context(), first).profiles, "remote execution is outside the profile picker")
}

func TestEnvironmentRechecksSourceAfterOpeningTarget(t *testing.T) {
	t.Parallel()
	first, second := newEnvironmentTestWorkspace(t), newEnvironmentTestWorkspace(t)
	first.cfg.Environments = map[string]config.EnvironmentProfile{
		"first": {WorkingDir: first.dir}, "second": {WorkingDir: second.dir},
	}
	pool := newEnvironmentWorkspaces(t.Context(), first)
	closed, opened := false, 0
	pool.open = func(string) (workspace.Workspace, func(), error) {
		opened++
		first.busy = true
		return second, func() { closed = true }, nil
	}
	t.Cleanup(pool.close)
	require.ErrorContains(t, pool.prepare("second"), "agent")
	require.Same(t, first, pool.active.workspace)
	require.Nil(t, pool.prepared)
	require.False(t, closed, "target remains pooled instead of releasing a workspace on failed selection")
	first.busy = false
	require.NoError(t, pool.prepare("second"))
	pool.activate("second")
	require.Same(t, second, pool.active.workspace)
	require.Equal(t, 1, opened, "retry reuses the already opened target")
}

func TestEnvironmentDataDirectoryIsolation(t *testing.T) {
	t.Parallel()
	first := newEnvironmentTestWorkspace(t)
	pool := newEnvironmentWorkspaces(t.Context(), first)
	require.ErrorContains(t, pool.checkDataDirectory(first.cfg.Options.DataDirectory), "already used")
	require.NoError(t, pool.checkDataDirectory(filepath.Join(t.TempDir(), ".crush")))
}

func TestEnvironmentEventsStayWithTheirProgram(t *testing.T) {
	t.Parallel()
	var events environmentEvents
	var first, second []tea.Msg
	events.attach(func(msg tea.Msg) { first = append(first, msg) })
	events.forward("first")
	events.attach(nil)
	events.forward("inactive")
	events.attach(func(msg tea.Msg) { second = append(second, msg) })
	events.forward("second")
	require.Equal(t, []tea.Msg{"first"}, first)
	require.Equal(t, []tea.Msg{"second"}, second)
}

func TestEnvironmentCloseWaitsForAndReleasesLateOpen(t *testing.T) {
	t.Parallel()
	first, second := newEnvironmentTestWorkspace(t), newEnvironmentTestWorkspace(t)
	first.cfg.Environments = map[string]config.EnvironmentProfile{"second": {WorkingDir: second.dir}}
	pool := newEnvironmentWorkspaces(t.Context(), first)
	started := make(chan struct{})
	closed := 0
	pool.open = func(string) (workspace.Workspace, func(), error) {
		close(started)
		<-pool.ctx.Done()
		return second, func() { closed++ }, nil
	}
	result := make(chan error, 1)
	go func() { result <- pool.prepare("second") }()
	<-started
	pool.close()
	require.ErrorIs(t, <-result, context.Canceled)
	require.Equal(t, 1, closed)
	require.Len(t, pool.opened, 1, "the late workspace is cleaned up without entering the catalog")
	require.Same(t, first, pool.active.workspace)
	require.ErrorIs(t, pool.prepare("second"), context.Canceled)
	pool.close()
	require.Equal(t, 1, closed, "final cleanup is idempotent")
}

func TestEnvironmentInFlightEventCannotReachAnotherProgram(t *testing.T) {
	t.Parallel()
	var events environmentEvents
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var first, second []tea.Msg
	events.attach(func(msg tea.Msg) {
		close(started)
		<-release
		first = append(first, msg)
	})
	go func() {
		defer close(done)
		events.forward("source")
	}()
	<-started
	events.attach(func(msg tea.Msg) { second = append(second, msg) })
	close(release)
	<-done
	events.forward("target")
	require.Equal(t, []tea.Msg{"source"}, first)
	require.Equal(t, []tea.Msg{"target"}, second)
}
