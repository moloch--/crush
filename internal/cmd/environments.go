package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/dirid"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	ui "github.com/charmbracelet/crush/internal/ui/model"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"mvdan.cc/sh/v3/syntax"
)

// environmentWorkspace owns a workspace for the entire TUI lifetime. Moving
// the view never replaces its App or execution environment.
type environmentWorkspace struct {
	workspace workspace.Workspace
	path      string
	directory dirid.ID
	cleanup   func()
	events    environmentEvents
	started   bool
	view      ui.EnvironmentViewState
	hasView   bool
}

// environmentEvents changes only the destination of UI events. Each
// workspace keeps its subscription, including its server-side lifetime
// claim, while another workspace is displayed. Events racing a switch go
// to the old, stopped program, never to the next workspace's program.
type environmentEvents struct {
	mu   sync.RWMutex
	send func(tea.Msg)
}

func (e *environmentEvents) attach(send func(tea.Msg)) {
	e.mu.Lock()
	e.send = send
	e.mu.Unlock()
}

func (e *environmentEvents) forward(msg tea.Msg) {
	e.mu.RLock()
	send := e.send
	e.mu.RUnlock()
	if send != nil {
		send(msg)
	}
}

// environmentWorkspaces retains the startup profile catalog and the
// workspaces opened from it. Aliases share a workspace by directory identity.
// Preparation runs in a UI command; activation happens after that program
// exits, so only the event destinations require concurrent access.
type environmentWorkspaces struct {
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	closing   bool
	preparing sync.WaitGroup
	closeOnce sync.Once
	profiles  []ui.EnvironmentProfile
	opened    []*environmentWorkspace
	active    *environmentWorkspace
	name      string
	prepared  *environmentWorkspace
	open      func(string) (workspace.Workspace, func(), error)
}

func newEnvironmentWorkspaces(ctx context.Context, initial workspace.Workspace) *environmentWorkspaces {
	ctx, cancel := context.WithCancel(ctx)
	path := filepath.Clean(initial.WorkingDir())
	id, _ := dirid.Of(path)
	entry := &environmentWorkspace{workspace: initial, path: path, directory: id}
	p := &environmentWorkspaces{ctx: ctx, cancel: cancel, opened: []*environmentWorkspace{entry}, active: entry}
	if !initial.HasLocalFiles() || initial.Config() == nil || len(initial.Config().Environments) == 0 {
		return p
	}
	for name, profile := range initial.Config().Environments {
		p.profiles = append(p.profiles, ui.EnvironmentProfile{Name: name, WorkingDir: profile.WorkingDir})
	}
	slices.SortFunc(p.profiles, func(a, b ui.EnvironmentProfile) int {
		return cmp.Compare(a.Name, b.Name)
	})
	for _, profile := range p.profiles {
		profileID, _ := dirid.Of(profile.WorkingDir)
		if sameEnvironmentDirectory(entry, filepath.Clean(profile.WorkingDir), profileID) {
			p.name = profile.Name
			break
		}
	}
	if p.name == "" {
		p.name = "local"
		for suffix := 2; slices.ContainsFunc(p.profiles, func(v ui.EnvironmentProfile) bool { return v.Name == p.name }); suffix++ {
			p.name = fmt.Sprintf("local-%d", suffix)
		}
		p.profiles = append([]ui.EnvironmentProfile{{Name: p.name, WorkingDir: path}}, p.profiles...)
	}
	return p
}

func sameEnvironmentDirectory(entry *environmentWorkspace, path string, id dirid.ID) bool {
	return entry.path == path || entry.directory.Same(id)
}

// prepare validates and opens the target while the source view is still
// available. Errors leave both the selected profile and its view intact.
func (p *environmentWorkspaces) prepare(name string) error {
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return context.Canceled
	}
	p.preparing.Add(1)
	p.mu.Unlock()
	defer p.preparing.Done()
	p.prepared = nil
	index := slices.IndexFunc(p.profiles, func(v ui.EnvironmentProfile) bool { return v.Name == name })
	if index < 0 {
		return fmt.Errorf("unknown environment %q", name)
	}
	if err := p.checkSwitch(); err != nil {
		return err
	}
	path := p.profiles[index].WorkingDir
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("open environment %q: %w", name, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("environment %q is not a directory: %s", name, path)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve environment %q: %w", name, err)
	}
	id, _ := dirid.Of(path)
	for _, entry := range p.opened {
		if sameEnvironmentDirectory(entry, path, id) {
			if err := p.checkSwitch(); err != nil {
				return err
			}
			p.prepared = entry
			return nil
		}
	}
	ws, cleanup, err := p.open(path)
	if err != nil {
		return fmt.Errorf("open environment %q: %w", name, err)
	}
	if err := p.ctx.Err(); err != nil {
		cleanup()
		return err
	}
	entry := &environmentWorkspace{workspace: ws, path: path, directory: id, cleanup: cleanup}
	p.opened = append(p.opened, entry)
	entry.detach()
	entry.subscribe()
	if err := p.checkSwitch(); err != nil {
		return err
	}
	p.prepared = entry
	return nil
}

func (p *environmentWorkspaces) checkSwitch() error {
	if check, ok := p.active.workspace.(interface{ CheckEnvironmentSwitch(context.Context) error }); ok {
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		defer cancel()
		return check.CheckEnvironmentSwitch(ctx)
	}
	if p.active.workspace.AgentIsBusy() {
		return errors.New("wait for the agent to finish before switching environments")
	}
	return p.ctx.Err()
}

func (p *environmentWorkspaces) activate(name string) {
	p.active = p.prepared
	p.prepared = nil
	p.name = name
}

func (p *environmentWorkspaces) close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closing = true
		p.cancel()
		p.mu.Unlock()
		// Bubble Tea does not wait for commands on exit. Do not miss a
		// workspace that was still being opened when the terminal closed.
		p.preparing.Wait()
		for _, entry := range p.opened {
			entry.events.attach(nil)
		}
		// The caller owns the initial workspace's existing cleanup.
		for _, entry := range p.opened {
			if entry.cleanup != nil {
				entry.cleanup()
			}
		}
	})
}

func (e *environmentWorkspace) attach(program *tea.Program) {
	e.events.attach(program.Send)
	if foreground, ok := e.workspace.(interface{ SetForeground(bool) }); ok {
		foreground.SetForeground(true)
	}
	if !e.subscribe() {
		go e.workspace.Subscribe(program)
	}
}

func (e *environmentWorkspace) subscribe() bool {
	subscriber, ok := e.workspace.(interface{ SubscribeTo(func(tea.Msg)) })
	if !ok {
		return false
	}
	if !e.started {
		e.started = true
		go subscriber.SubscribeTo(e.events.forward)
	}
	return true
}

func (e *environmentWorkspace) detach() {
	e.events.attach(nil)
	if foreground, ok := e.workspace.(interface{ SetForeground(bool) }); ok {
		foreground.SetForeground(false)
	}
}

// runInteractiveWorkspaces gives each displayed workspace its own program
// and model. This isolates asynchronous command results as well as events;
// a slow command from the previous view cannot mutate the next one.
func runInteractiveWorkspaces(cmd *cobra.Command, initial workspace.Workspace, sessionID string, continueLast bool) error {
	pool := newEnvironmentWorkspaces(cmd.Context(), initial)
	defer pool.close()
	pool.open = func(path string) (workspace.Workspace, func(), error) {
		if _, clientServer := initial.(*workspace.ClientWorkspace); clientServer {
			return setupClientServerWorkspaceAt(pool.ctx, cmd, path)
		}
		debug, _ := cmd.Flags().GetBool("debug")
		store, err := config.Init(pool.ctx, path, "", debug)
		if err != nil {
			return nil, nil, err
		}
		if err := pool.checkDataDirectory(store.Config().Options.DataDirectory); err != nil {
			return nil, nil, err
		}
		ws, cleanup, err := setupLocalWorkspaceWithOptions(pool.ctx, cmd, store, true, false)
		if err != nil {
			return nil, nil, err
		}
		if ws.Config().IsConfigured() {
			if err := ws.InitCoderAgent(pool.ctx); err != nil {
				slog.Error("Failed to initialize coder agent", "error", err)
			}
		}
		return ws, cleanup, nil
	}

	var env uv.Environ = os.Environ()
	if resumeToken != "" {
		env = append(env, ansi.ProgramResumeTokenEnv+"="+resumeToken)
	}
	browser.Stderr = nil
	browser.Stdout = nil
	for {
		entry := pool.active
		com := common.DefaultCommon(entry.workspace)
		model := ui.New(com, sessionID, continueLast)
		if entry.hasView {
			model.RestoreEnvironmentViewState(entry.view)
		}
		model.SetResumeCommand(environmentResumeCommand(cmd, entry.workspace))
		if len(pool.profiles) > 0 {
			model.SetEnvironmentProfiles(pool.profiles, pool.name, pool.prepare)
		}
		inputFilter := ui.NewFilter()
		program := tea.NewProgram(model,
			tea.WithEnvironment(env),
			tea.WithContext(cmd.Context()),
			tea.WithFilter(inputFilter.Filter),
		)
		model.SetProgram(program)
		entry.attach(program)
		restoreStderr, err := detachStderr()
		if err != nil {
			slog.Warn("Failed to detach stderr from the terminal", "error", err)
		}
		_, err = program.Run()
		restoreStderr()
		entry.detach()
		if err != nil {
			event.Error(err)
			slog.Error("TUI run error", "error", err)
			return errors.New("Crush crashed. If metrics are enabled, we were notified about it. If you'd like to report it, please copy the stacktrace above and open an issue at https://github.com/charmbracelet/crush/issues/new?template=bug.yml") //nolint:staticcheck
		}
		if name := model.RequestedEnvironment(); name != "" && pool.prepared != nil && cmd.Context().Err() == nil {
			entry.view = model.CaptureEnvironmentViewState()
			entry.hasView = true
			pool.activate(name)
			sessionID, continueLast = "", true
			continue
		}
		var banner config.ExitBanner
		if cfg := com.Config(); cfg != nil {
			banner = cfg.Options.TUI.ExitBanner
		}
		var resume string
		if len(pool.profiles) > 0 && model.CurrentSession() != nil {
			resume = environmentResumeHint(cmd, entry.workspace, model.CurrentSession().ID)
		}
		printSessionResume(model, com.Styles, banner, resume)
		return nil
	}
}

// checkDataDirectory prevents two distinct local profiles from sharing a
// session database through an explicitly configured data-directory override.
func (p *environmentWorkspaces) checkDataDirectory(path string) error {
	id, _ := dirid.Of(path)
	for _, entry := range p.opened {
		other := entry.workspace.Config().Options.DataDirectory
		otherID, _ := dirid.Of(other)
		if filepath.Clean(path) == filepath.Clean(other) || id.Same(otherID) {
			return fmt.Errorf("data directory %q is already used by workspace %q", path, entry.path)
		}
	}
	return nil
}

func environmentResumeCommand(cmd *cobra.Command, ws workspace.Workspace) []string {
	args := resumeCommand(cmd)
	// The initial --data-dir must not follow the user to another profile.
	for i := 1; i < len(args); i++ {
		if args[i] == "--data-dir" && i+1 < len(args) {
			args = slices.Delete(args, i, i+2)
			break
		}
	}
	return append(args, "--cwd", ws.WorkingDir(), "--data-dir", ws.Config().Options.DataDirectory)
}

func environmentResumeHint(cmd *cobra.Command, ws workspace.Workspace, sessionID string) string {
	args := environmentResumeCommand(cmd, ws)
	args[0] = "crush"
	args = append(args, "-s", session.HashID(sessionID)[:7])
	for i, arg := range args {
		quoted, err := syntax.Quote(arg, syntax.LangBash)
		if err != nil {
			return ""
		}
		args[i] = quoted
	}
	return strings.Join(args, " ")
}
