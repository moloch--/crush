package execution

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

func TestLocalJobsScopesAndCleanup(t *testing.T) {
	t.Parallel()

	jobs := LocalJobs{}
	owner, otherOwner := new(int), new(int)
	scope := shell.JobScope{Owner: owner, Session: "session"}
	otherScope := shell.JobScope{Owner: otherOwner, Session: "session"}
	t.Cleanup(func() {
		jobs.KillOwned(context.Background(), owner)
		jobs.KillOwned(context.Background(), otherOwner)
	})
	opts := &shell.Options{
		WorkingDir: t.TempDir(),
		Run: func(ctx context.Context, _, _ io.Writer) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	job, err := jobs.Start(t.Context(), scope, opts, "waiting", "wait", 1)
	require.NoError(t, err)
	id := job.Info().ID
	require.Equal(t, opts.WorkingDir, job.Info().WorkingDir)
	require.Equal(t, "waiting", job.Info().Command)
	require.Equal(t, "wait", job.Info().Description)
	require.False(t, job.Info().StartedAt.IsZero())

	_, visible := jobs.Lookup(scope, id)
	require.False(t, visible, "foreground commands are private to their tool call")
	require.Empty(t, jobs.Jobs(scope))
	require.Zero(t, jobs.Running(scope))
	_, err = jobs.Start(t.Context(), scope, opts, "second", "", 1)
	require.ErrorContains(t, err, "maximum number of running background jobs")

	job.MarkBackground()
	// Separate adapters share the existing manager and its scope ownership.
	found, visible := (LocalJobs{}).Lookup(scope, id)
	require.True(t, visible)
	require.Equal(t, id, found.Info().ID)
	_, visible = jobs.Lookup(otherScope, id)
	require.False(t, visible)
	_, visible = jobs.Lookup(shell.JobScope{Owner: owner, Session: "other"}, id)
	require.False(t, visible)
	require.Equal(t, 1, jobs.Running(scope))
	require.Len(t, jobs.Jobs(scope), 1)

	other, err := jobs.Start(t.Context(), otherScope, opts, "other", "", 1)
	require.NoError(t, err)
	other.MarkBackground()
	jobs.KillOwned(t.Context(), owner)
	require.True(t, job.IsDone())
	require.Empty(t, jobs.Jobs(scope))
	require.False(t, other.IsDone(), "closing one owner preserves another's jobs")
	require.Equal(t, 1, jobs.Running(otherScope))
}

func TestLocalJobCompletionReports(t *testing.T) {
	t.Parallel()

	for _, sawFinish := range []bool{false, true} {
		name := "report after read"
		if sawFinish {
			name = "read claims report"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			jobs := LocalJobs{}
			owner := new(int)
			t.Cleanup(func() { jobs.KillOwned(context.Background(), owner) })
			finish := make(chan struct{})
			job, err := jobs.Start(t.Context(), shell.JobScope{Owner: owner, Session: "session"}, &shell.Options{
				WorkingDir: t.TempDir(),
				Run: func(ctx context.Context, stdout, stderr io.Writer) error {
					select {
					case <-finish:
					case <-ctx.Done():
						return ctx.Err()
					}
					_, _ = io.WriteString(stdout, "output")
					_, _ = io.WriteString(stderr, "error")
					return shell.ExitStatus(3)
				},
			}, "command", "description", 1)
			require.NoError(t, err)
			job.MarkBackground()
			release := job.Read()
			reports := make(chan struct{}, 2)
			job.ReportWhenDone(func() { reports <- struct{}{} })
			close(finish)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			require.True(t, job.WaitContext(ctx))
			stdout, stderr, done, err := job.GetOutput()
			require.Equal(t, "output", stdout)
			require.Equal(t, "error", stderr)
			require.True(t, done)
			require.Equal(t, 3, shell.ExitCode(err))
			require.False(t, job.CompletedAt().IsZero())
			require.Empty(t, reports, "a reader holds the report back")
			release(sawFinish)
			if !sawFinish {
				select {
				case <-reports:
				case <-ctx.Done():
					t.Fatal("completion report was not delivered")
				}
			}
			require.Never(t, func() bool { return len(reports) != 0 }, 50*time.Millisecond, time.Millisecond)
		})
	}
}
