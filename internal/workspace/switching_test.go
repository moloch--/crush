package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/client"
	"github.com/charmbracelet/crush/internal/client/clienttest"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/charmbracelet/crush/internal/skills"
	"github.com/charmbracelet/crush/internal/sshaskpass"
	"github.com/charmbracelet/crush/internal/terminal"
	"github.com/stretchr/testify/require"
)

func switchingClient(t *testing.T, handler http.Handler) *client.Client {
	t.Helper()
	srv := clienttest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	c, err := client.NewClient(t.TempDir(), "tcp", u.Host)
	require.NoError(t, err)
	return c
}

func TestForegroundRefreshesClientCapabilities(t *testing.T) {
	t.Parallel()
	type attach struct{ host, cursor, clientID string }
	attached := make(chan attach, 8)
	var streams, retired atomic.Int32
	c := switchingClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			n := streams.Add(1)
			attached <- attach{r.URL.Query().Get("terminal_host"), r.Header.Get("Last-Event-ID"), r.URL.Query().Get("client_id")}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "id: e-%d\ndata: {\"type\":\"update_available\",\"payload\":{}}\n\n", n)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/clients/") {
			retired.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	w := NewClientWorkspace(c, proto.Workspace{ID: "source"})
	w.SetForeground(false)
	updates := make(chan struct{}, 8)
	var degraded atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.SubscribeTo(func(msg tea.Msg) {
			switch msg := msg.(type) {
			case app.UpdateAvailableMsg:
				updates <- struct{}{}
			case ConnectionEvent:
				if msg.State == ConnectionDegraded {
					degraded.Add(1)
				}
			}
		})
	}()
	t.Cleanup(w.Shutdown)
	readAttach := func(host, cursor string) {
		t.Helper()
		select {
		case got := <-attached:
			require.Equal(t, attach{host, cursor, c.ClientID()}, got)
		case <-time.After(3 * time.Second):
			t.Fatal("capability stream did not attach")
		}
		select {
		case <-updates:
		case <-time.After(3 * time.Second):
			t.Fatal("subscription stopped forwarding events")
		}
	}
	readAttach("", "")
	require.False(t, w.terminals.Available(), "SubscribeTo must preserve initial background state")
	w.SetForeground(true)
	readAttach("1", "e-1")
	w.SetForeground(false)
	readAttach("", "e-2")
	require.Zero(t, retired.Load(), "switches must retain the workspace claim")
	require.Zero(t, degraded.Load(), "capability updates are not connection failures")
	w.subCancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("subscription did not stop")
	}
}

func TestSharedForegroundKeepsBackgroundCredentialPrompt(t *testing.T) {
	t.Parallel()
	var hosts, streams atomic.Int32
	prompts := sshaskpass.NewPrompts()
	prompts.SetCanAnswer(func() bool { return hosts.Load() > 0 })
	c := switchingClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/events") {
			w.WriteHeader(http.StatusOK)
			return
		}
		streams.Add(1)
		if r.URL.Query().Get("terminal_host") == "1" {
			hosts.Add(1)
			defer hosts.Add(-1)
		}
		requests := prompts.Subscribe(r.Context())
		notifications := prompts.SubscribeNotifications(r.Context())
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		write := func(kind string, event any) {
			data, err := json.Marshal(event)
			if err != nil {
				return
			}
			fmt.Fprintf(w, "data: {\"type\":%q,\"payload\":%s}\n\n", kind, data)
			w.(http.Flusher).Flush()
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-requests:
				write(pubsub.PayloadTypeSSHPromptRequest, ev)
			case ev := <-notifications:
				write(pubsub.PayloadTypeSSHNotification, ev)
			}
		}
	}))
	w := NewClientWorkspace(c, proto.Workspace{ID: "source"}, WithSharedProcess())
	var visible atomic.Bool
	visible.Store(true)
	displayed := make(chan sshaskpass.PromptRequest, 8)
	go w.SubscribeTo(func(msg tea.Msg) {
		if ev, ok := msg.(pubsub.Event[sshaskpass.PromptRequest]); ok && visible.Load() {
			displayed <- ev.Payload
		}
	})
	t.Cleanup(w.Shutdown)
	require.Eventually(t, func() bool { return hosts.Load() == 1 }, time.Second, time.Millisecond)
	visible.Store(false)
	w.SetForeground(false)
	result, err := tools.ExecTerminal(t.Context(), w.terminals, t.TempDir(), nil,
		terminal.Call{Op: "start", Params: json.RawMessage(`{"command":"sleep 30"}`)})
	require.NoError(t, err)
	require.True(t, result.IsError, "an inactive workspace must not start an invisible terminal")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	completed := make(chan error, 1)
	go func() {
		_, err := prompts.Prompt(ctx, sshaskpass.PromptRequest{ID: "background-job", Prompt: "Password"})
		completed <- err
	}()
	pendingCount := func() int {
		w.promptMu.Lock()
		defer w.promptMu.Unlock()
		return len(w.pendingPrompts)
	}
	require.Eventually(t, func() bool { return pendingCount() == 1 }, time.Second, time.Millisecond)
	select {
	case err := <-completed:
		t.Fatalf("background credential prompt ended while inactive: %v", err)
	case req := <-displayed:
		t.Fatalf("inactive prompt leaked into another workspace: %s", req.ID)
	default:
	}
	visible.Store(true)
	w.SetForeground(true)
	select {
	case req := <-displayed:
		require.Equal(t, "background-job", req.ID)
		require.True(t, prompts.Respond(req.ID, "test response"))
	case <-time.After(time.Second):
		t.Fatal("pending background credential prompt was not replayed")
	}
	require.NoError(t, <-completed)
	require.Eventually(t, func() bool { return pendingCount() == 0 }, time.Second, time.Millisecond)
	w.SetForeground(false)
	w.SetForeground(true)
	w.replayPendingPrompts()
	require.Empty(t, displayed, "a resolved prompt must not reappear")
	require.EqualValues(t, 1, streams.Load(), "switching must preserve prompt capability without an SSE gap")
}

func TestSharedProcessKeepsSkillStateIsolated(t *testing.T) {
	// This test verifies that neither construction nor deltas write the
	// legacy process cache, so it must not run beside global-cache tests.
	previous := skills.GetLatestStates()
	t.Cleanup(func() { skills.SetLatestStates(previous) })
	skills.SetLatestStates([]*skills.SkillState{{Name: "legacy"}})
	first := NewClientWorkspace(nil, proto.Workspace{Skills: []proto.SkillState{{Name: "first"}}}, WithSharedProcess())
	second := NewClientWorkspace(nil, proto.Workspace{Skills: []proto.SkillState{{Name: "second"}}}, WithSharedProcess())
	for _, w := range []*ClientWorkspace{first, second} {
		t.Cleanup(w.subCancel)
		t.Cleanup(w.skills.Shutdown)
	}
	first.translateEvent(pubsub.Event[proto.SkillsEvent]{Payload: proto.SkillsEvent{States: []proto.SkillState{{Name: "updated"}}}})
	require.Equal(t, "updated", first.SkillLatestStates()[0].Name)
	require.Equal(t, "second", second.SkillLatestStates()[0].Name)
	require.Equal(t, "legacy", skills.GetLatestStates()[0].Name)
	first.SkillLatestStates()[0].Name = "mutated"
	require.Equal(t, "updated", first.SkillLatestStates()[0].Name)
}

func TestSharedClientShutdownKeepsOtherTerminal(t *testing.T) {
	c := switchingClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	w := NewClientWorkspace(c, proto.Workspace{ID: "source"}, WithSharedProcess())
	w.SetForeground(true)
	other, err := shell.GetInteractiveSessionManager().Start(shell.InteractiveSessionOptions{Command: "sleep 30", WorkingDir: t.TempDir()})
	require.NoError(t, err)
	shown, err := shell.NewInteractiveSession(shell.InteractiveSessionOptions{Command: "sleep 30", WorkingDir: t.TempDir()})
	require.NoError(t, err)
	for _, session := range []*shell.InteractiveSession{other, shown} {
		t.Cleanup(func() {
			_ = session.Kill()
			select {
			case <-session.Done():
			case <-time.After(3 * time.Second):
			}
			_ = session.Close()
		})
	}
	_, err = w.terminals.Show(t.Context(), terminal.Request{Session: shown})
	require.NoError(t, err)
	w.Shutdown()
	select {
	case <-shown.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("workspace terminal was left running")
	}
	require.False(t, other.Exited(), "another workspace's terminal must survive")
}

func TestClientCheckEnvironmentSwitch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, response string
		status         int
		wantError      string
	}{
		{name: "idle", response: `{"is_busy":false}`, status: http.StatusOK},
		{name: "busy", response: `{"is_busy":true}`, status: http.StatusOK, wantError: "wait for the agent"},
		{name: "unavailable", status: http.StatusServiceUnavailable, wantError: "check current environment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := switchingClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			}))
			w := NewClientWorkspace(c, proto.Workspace{ID: "source"}, WithSharedProcess())
			t.Cleanup(w.subCancel)
			err := w.CheckEnvironmentSwitch(t.Context())
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantError)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			require.ErrorIs(t, w.CheckEnvironmentSwitch(ctx), context.Canceled)
		})
	}
}
