package model

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// EnvironmentProfile describes a named local working directory.
type EnvironmentProfile = dialog.EnvironmentProfile

type environmentState struct {
	profiles  []EnvironmentProfile
	active    string
	prepare   func(string) error
	preparing bool
	requested string
}

type environmentPreparedMsg struct {
	name string
	err  error
}

// SetEnvironmentProfiles configures switching before the program starts.
// prepare runs off the UI goroutine and must reject unsafe switches using
// authoritative workspace state. It must leave the source workspace open.
func (m *UI) SetEnvironmentProfiles(profiles []EnvironmentProfile, active string, prepare func(string) error) {
	m.environments.profiles = slices.Clone(profiles)
	m.environments.active = active
	m.environments.prepare = prepare
	if m.header != nil {
		m.header.environment = active
	}
}

// RequestedEnvironment returns the prepared target after the program exits.
func (m *UI) RequestedEnvironment() string { return m.environments.requested }

func (m *UI) canPickEnvironment() bool {
	return len(m.environments.profiles) > 0 && m.environments.prepare != nil
}

func (m *UI) openEnvironmentsDialog() tea.Cmd {
	if !m.canPickEnvironment() {
		return util.ReportInfo("No environments are configured")
	}
	if reason := m.environmentSwitchBlocked(); reason != "" {
		return util.ReportWarn(reason)
	}
	if m.dialog.ContainsDialog(dialog.EnvironmentsID) {
		m.dialog.BringToFront(dialog.EnvironmentsID)
		return nil
	}
	m.dialog.OpenDialog(dialog.NewEnvironments(m.com, m.environments.profiles, m.environments.active))
	return nil
}

// environmentSwitchBlocked reads only UI state. prepare checks the workspace
// again off-thread, including work started by another client.
func (m *UI) environmentSwitchBlocked() string {
	switch {
	case m.environments.preparing:
		return "An environment is already opening"
	case m.agentBusyCache.val || m.pending.sessionID != "" || m.modeSwitching || m.promptQueue.Shown() > 0:
		return "Wait for the current agent run before switching environments"
	case len(m.bang.running) > 0 || len(m.bang.unstored) > 0 || m.bang.waiting != nil:
		return "Wait for the shell command before switching environments"
	case m.activeTerminal != nil && !m.activeTerminal.session.Exited(),
		m.detachedTerminal != nil && !m.detachedTerminal.session.Exited():
		return "Close the interactive terminal before switching environments"
	case m.activeInline != nil || m.pinentryActive || m.pendingPreview != nil:
		return "Answer the pending prompt before switching environments"
	}
	for _, id := range []string{dialog.PermissionsID, dialog.PinentryID, dialog.SSHID} {
		if m.dialog.ContainsDialog(id) {
			return "Answer the pending prompt before switching environments"
		}
	}
	return ""
}

func (m *UI) selectEnvironment(name string) tea.Cmd {
	if name == m.environments.active {
		m.dialog.CloseDialog(dialog.EnvironmentsID)
		return nil
	}
	if !m.canPickEnvironment() || !slices.ContainsFunc(m.environments.profiles, func(p EnvironmentProfile) bool { return p.Name == name }) {
		return util.ReportError(fmt.Errorf("unknown environment %q", name))
	}
	if reason := m.environmentSwitchBlocked(); reason != "" {
		return util.ReportWarn(reason)
	}
	m.environments.preparing = true
	if picker, ok := m.dialog.Dialog(dialog.EnvironmentsID).(*dialog.Environments); ok {
		picker.SetLoading(true)
	}
	prepare := m.environments.prepare
	return func() tea.Msg { return environmentPreparedMsg{name: name, err: prepare(name)} }
}

func (m *UI) finishEnvironmentPreparation(msg environmentPreparedMsg) tea.Cmd {
	if !m.environments.preparing {
		return nil
	}
	m.environments.preparing = false
	if picker, ok := m.dialog.Dialog(dialog.EnvironmentsID).(*dialog.Environments); ok {
		picker.SetLoading(false)
	}
	if msg.err != nil {
		return util.ReportError(msg.err)
	}
	if reason := m.environmentSwitchBlocked(); reason != "" {
		return util.ReportWarn(reason)
	}
	m.environments.requested = msg.name
	m.environments.preparing = true
	m.quitting = true
	return tea.Quit
}

// EnvironmentViewState keeps the session and unsent input for an environment.
// It contains no running commands or subscriptions from the old UI model.
type EnvironmentViewState struct {
	SessionID   string
	Draft       string
	Attachments []message.Attachment
	bangMode    bool
	interactive bool
	private     bool
}

// CaptureEnvironmentViewState is safe to call after the program exits.
func (m *UI) CaptureEnvironmentViewState() EnvironmentViewState {
	state := EnvironmentViewState{
		SessionID: m.currentSessionID(), Draft: m.textarea.Value(),
		bangMode: m.bangMode, interactive: m.interactiveBang, private: m.privateBang,
	}
	if m.attachments != nil {
		state.Attachments = cloneEnvironmentAttachments(m.attachments.List())
	}
	return state
}

// RestoreEnvironmentViewState restores unsent input before Init. Restoring
// immediately keeps the draft available even if loading the session fails.
func (m *UI) RestoreEnvironmentViewState(state EnvironmentViewState) {
	state.Attachments = cloneEnvironmentAttachments(state.Attachments)
	m.initialSessionID = state.SessionID
	m.continueLastSession = false
	m.textarea.SetValue(state.Draft)
	m.attachments.Reset()
	for _, attachment := range state.Attachments {
		m.attachments.Update(attachment)
	}
	m.bangMode, m.interactiveBang, m.privateBang = state.bangMode, state.interactive, state.private
	m.setEditorPrompt(m.permModeCached())
}

func cloneEnvironmentAttachments(attachments []message.Attachment) []message.Attachment {
	cloned := slices.Clone(attachments)
	for i := range cloned {
		cloned[i].Content = slices.Clone(cloned[i].Content)
	}
	return cloned
}
