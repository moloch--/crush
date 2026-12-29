package execution

import (
	"context"
	"time"

	"github.com/charmbracelet/crush/internal/shell"
)

// JobInfo describes a job independently of the shell that runs it.
type JobInfo struct {
	ID          string
	Command     string
	Description string
	WorkingDir  string
	StartedAt   time.Time
}

// Job is an executing or completed command and its retained output.
// Reporting and reads share the same completion claim: a reader that sees
// the finish takes the place of a completion report.
type Job interface {
	Info() JobInfo
	GetOutput() (stdout, stderr string, done bool, err error)
	GetOutputTail(maxBytes int) (stdout, stderr string)
	OutputSeq() uint64
	Done() <-chan struct{}
	IsDone() bool
	WaitContext(ctx context.Context) bool
	CompletedAt() time.Time
	MarkBackground()
	Read() func(sawFinish bool)
	ReportWhenDone(report func())
}

// Jobs starts and manages commands for their owning workspace and session.
// Foreground commands are hidden from Lookup and Jobs until MarkBackground
// is called. Running counts only background jobs, while Start enforces its
// limit across both foreground and background commands in the scope.
type Jobs interface {
	Start(ctx context.Context, scope shell.JobScope, opts *shell.Options, command, description string, maxJobs int) (Job, error)
	Lookup(scope shell.JobScope, id string) (Job, bool)
	Jobs(scope shell.JobScope) []Job
	Running(scope shell.JobScope) int
	Remove(id string) error
	Kill(ctx context.Context, id string) error
	KillOwned(ctx context.Context, owner any)
}

// LocalJobs uses the process's existing shell manager. Its zero value is
// ready to use; all instances share the manager's quotas and job scopes.
type LocalJobs struct{}

// Start starts a local command with the shell manager's existing limits.
func (LocalJobs) Start(ctx context.Context, scope shell.JobScope, opts *shell.Options, command, description string, maxJobs int) (Job, error) {
	job, err := shell.GetBackgroundShellManager().Start(ctx, scope, opts, command, description, maxJobs)
	if err != nil {
		return nil, err
	}
	return localJob{job}, nil
}

// Lookup finds a background job belonging to scope.
func (LocalJobs) Lookup(scope shell.JobScope, id string) (Job, bool) {
	job, ok := shell.GetBackgroundShellManager().Lookup(scope, id)
	if !ok {
		return nil, false
	}
	return localJob{job}, true
}

// Jobs lists the scope's background jobs, oldest first.
func (LocalJobs) Jobs(scope shell.JobScope) []Job {
	jobs := shell.GetBackgroundShellManager().Jobs(scope)
	result := make([]Job, len(jobs))
	for i, job := range jobs {
		result[i] = localJob{job}
	}
	return result
}

// Running counts the scope's running background jobs.
func (LocalJobs) Running(scope shell.JobScope) int {
	return shell.GetBackgroundShellManager().Running(scope)
}

// Remove forgets a job without terminating it.
func (LocalJobs) Remove(id string) error {
	return shell.GetBackgroundShellManager().Remove(id)
}

// Kill cancels a job and waits for its bounded cleanup.
func (LocalJobs) Kill(ctx context.Context, id string) error {
	return shell.GetBackgroundShellManager().Kill(ctx, id)
}

// KillOwned terminates only the jobs started on behalf of owner.
func (LocalJobs) KillOwned(ctx context.Context, owner any) {
	shell.GetBackgroundShellManager().KillOwned(ctx, owner)
}

type localJob struct {
	*shell.BackgroundShell
}

func (j localJob) Info() JobInfo {
	return JobInfo{
		ID:          j.ID,
		Command:     j.Command,
		Description: j.Description,
		WorkingDir:  j.WorkingDir,
		StartedAt:   j.StartedAt,
	}
}

var (
	_ Jobs = LocalJobs{}
	_ Job  = localJob{}
)
