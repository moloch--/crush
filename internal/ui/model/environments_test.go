package model

import (
	"errors"
	"image"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func newEnvironmentUI(prepare func(string) error) *UI {
	m := newBusyUI(&countingWorkspace{})
	warmCaches(m, false)
	m.SetEnvironmentProfiles([]EnvironmentProfile{{Name: "work", WorkingDir: "/work"}, {Name: "lab", WorkingDir: "/lab"}}, "work", prepare)
	return m
}

func TestEnvironmentPrepareRunsAsCommand(t *testing.T) {
	t.Parallel()
	calls := 0
	m := newEnvironmentUI(func(name string) error {
		calls++
		require.Equal(t, "lab", name)
		return nil
	})
	m.textarea.SetValue("unsent source draft")
	require.Nil(t, m.openEnvironmentsDialog())
	cmd := m.selectEnvironment("lab")
	require.Zero(t, calls)
	require.True(t, m.environments.preparing)
	require.Empty(t, m.RequestedEnvironment())
	for _, msg := range []tea.Msg{tea.KeyPressMsg{Code: 'x', Text: "x"}, tea.KeyPressMsg{Code: tea.KeyEscape}, tea.PasteMsg{Content: "paste"}} {
		_, blocked := m.Update(msg)
		require.Nil(t, blocked)
	}
	require.Equal(t, "unsent source draft", m.textarea.Value())
	result := cmd()
	require.Equal(t, 1, calls)
	require.Empty(t, m.RequestedEnvironment(), "commands must not mutate the model")
	_, quit := m.Update(result)
	require.Equal(t, "lab", m.RequestedEnvironment())
	require.IsType(t, tea.QuitMsg{}, quit())
	require.False(t, m.dialog.ContainsDialog(dialog.QuitID))
	require.Equal(t, "s1", m.currentSessionID())
}

func TestEnvironmentPrepareFailurePreservesSource(t *testing.T) {
	t.Parallel()
	m := newEnvironmentUI(func(string) error { return errors.New("target failed to open") })
	m.textarea.SetValue("source draft")
	m.attachments.Update(message.Attachment{FileName: "source.txt", Content: []byte("source")})
	before := m.CaptureEnvironmentViewState()
	require.Nil(t, m.openEnvironmentsDialog())
	_, report := m.Update(m.selectEnvironment("lab")())
	require.NotNil(t, report)
	require.NotNil(t, report())
	require.False(t, m.environments.preparing)
	require.Empty(t, m.RequestedEnvironment())
	require.True(t, m.dialog.ContainsDialog(dialog.EnvironmentsID))
	require.Equal(t, before, m.CaptureEnvironmentViewState())
}

func TestEnvironmentSwitchGuards(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(*UI){
		"agent":                  func(m *UI) { m.agentBusyCache.set(true) },
		"submitted turn":         func(m *UI) { m.pending.sessionID = "s1" },
		"queued prompt":          func(m *UI) { m.promptQueue.Add("next prompt") },
		"mode change":            func(m *UI) { m.modeSwitching = true },
		"bang":                   func(m *UI) { m.bang.running = []*bangRun{{}} },
		"canceled bang settling": func(m *UI) { m.bang.running = []*bangRun{{canceled: true}} },
		"unstored bang":          func(m *UI) { m.bang.unstored = []*bangRun{{}} },
		"waiting bang":           func(m *UI) { m.bang.waiting = &waitingBang{} },
		"terminal":               func(m *UI) { m.activeTerminal = &activeTerminalSession{session: &shell.InteractiveSession{}} },
		"detached terminal":      func(m *UI) { m.detachedTerminal = &activeTerminalSession{session: &shell.InteractiveSession{}} },
		"pinentry":               func(m *UI) { m.pinentryActive = true },
		"inline prompt":          func(m *UI) { m.activeInline = dialog.NewPlanHandoffInline(m.com) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newEnvironmentUI(func(string) error { t.Fatal("blocked switch must not prepare"); return nil })
			setup(m)
			require.NotEmpty(t, m.environmentSwitchBlocked())
			require.NotNil(t, m.selectEnvironment("lab")())
			require.False(t, m.environments.preparing)
		})
	}
	t.Run("background jobs allowed", func(t *testing.T) {
		t.Parallel()
		m := newEnvironmentUI(func(string) error { return nil })
		m.backgroundJobs = 3
		require.Empty(t, m.environmentSwitchBlocked())
		require.IsType(t, environmentPreparedMsg{}, m.selectEnvironment("lab")())
	})
}

func TestEnvironmentPreparationRechecksUIState(t *testing.T) {
	t.Parallel()
	m := newEnvironmentUI(func(string) error { return nil })
	result := m.selectEnvironment("lab")()
	m.pinentryActive = true
	_, report := m.Update(result)
	require.NotNil(t, report)
	require.Empty(t, m.RequestedEnvironment())
	require.False(t, m.environments.preparing)
}

func TestEnvironmentViewStateOwnsAttachments(t *testing.T) {
	t.Parallel()
	source := newEnvironmentUI(nil)
	source.textarea.SetValue("echo draft")
	source.bangMode, source.interactiveBang, source.privateBang = true, true, true
	source.attachments.Update(message.Attachment{FileName: "draft.txt", Content: []byte("draft")})
	state := source.CaptureEnvironmentViewState()
	source.attachments.List()[0].Content[0] = 'X'
	require.Equal(t, "draft", string(state.Attachments[0].Content))

	restored := newEnvironmentUI(nil)
	restored.session = nil
	restored.continueLastSession = true
	restored.RestoreEnvironmentViewState(state)
	state.Attachments[0].Content[0] = 'Y'
	require.Equal(t, "s1", restored.initialSessionID)
	require.False(t, restored.continueLastSession)
	require.Equal(t, "echo draft", restored.textarea.Value(), "draft is available before transcript loading")
	require.Equal(t, "draft", string(restored.attachments.List()[0].Content))
	require.True(t, restored.bangMode)
	require.True(t, restored.interactiveBang)
	require.True(t, restored.privateBang)
}

func TestEnvironmentHeaderLabel(t *testing.T) {
	t.Parallel()
	m := newEnvironmentUI(nil)
	m.header = newHeader(m.com)
	m.SetEnvironmentProfiles(nil, "lab", nil)
	require.Equal(t, "Env: lab", ansi.Strip(m.header.environmentLabel(20)))
	m.header.environment = strings.Repeat("lab", 20)
	for _, width := range []int{0, 1, 6, 20} {
		require.LessOrEqual(t, ansi.StringWidth(m.header.environmentLabel(width)), width)
	}
}

func TestEnvironmentIndicatorInChatLayouts(t *testing.T) {
	t.Parallel()
	for _, width := range []int{110, 150} {
		t.Run(map[int]string{110: "compact header", 150: "wide sidebar"}[width], func(t *testing.T) {
			t.Parallel()
			m := newHostThemeTestUI(t, nil)
			m.width, m.height = width, 44
			m.state, m.focus = uiChat, uiFocusEditor
			m.session = &session.Session{ID: "session", Title: "Environment layout"}
			m.skillStates = sidebarTestSkills(strings.Fields("one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty")...)
			m.SetEnvironmentProfiles(nil, "alpha", nil)
			m.updateLayoutAndSize()
			scr := uv.NewScreenBuffer(width, 44)
			m.drawBackdrop(scr, image.Rect(0, 0, width, 44))
			require.Contains(t, ansi.Strip(scr.Render()), "Env: alpha")
			if width == 150 {
				require.False(t, m.isCompact)
				require.Contains(t, ansi.Strip(m.sidebarDrawLogo), "Env: alpha")
				require.NotContains(t, ansi.Strip(m.sidebarContent), "Env: alpha", "the indicator must remain outside scrolling content")
				require.Positive(t, m.sidebarMaxOffsetVal)
				m.sidebarOffset = m.sidebarMaxOffsetVal
				m.updateSidebarScrollState()
				sidebar := uv.NewScreenBuffer(m.layout.sidebar.Dx(), m.layout.sidebar.Dy())
				m.drawSidebar(sidebar, image.Rect(0, 0, m.layout.sidebar.Dx(), m.layout.sidebar.Dy()))
				require.Contains(t, ansi.Strip(sidebar.Render()), "Env: alpha")
			}
		})
	}
}
