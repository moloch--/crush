package app

import (
	"context"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pinentry"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/sshaskpass"
	"github.com/stretchr/testify/require"
)

func TestSubscribeToRetainsWorkspaceAcrossPrograms(t *testing.T) {
	t.Parallel()
	app := NewForTest(t.Context())
	t.Cleanup(app.ShutdownForTest)
	t.Cleanup(app.stopTUISubscriptions)
	app.SetForeground(false)

	var mu sync.Mutex
	active := make(chan tea.Msg, 8)
	send := func(msg tea.Msg) {
		mu.Lock()
		defer mu.Unlock()
		if active != nil {
			active <- msg
		}
	}
	go app.SubscribeTo(send)
	require.Eventually(t, func() bool { return app.events.GetSubscriberCount() == 1 }, time.Second, time.Millisecond)
	require.False(t, app.Terminal.Available(), "initial subscription must respect explicit background state")
	first := active
	app.SendEvent("first program")
	require.Equal(t, "first program", <-first)

	mu.Lock()
	active = nil
	mu.Unlock()
	app.SetForeground(false)
	second := make(chan tea.Msg, 8)
	mu.Lock()
	active = second
	mu.Unlock()
	app.SetForeground(true)
	app.SendEvent("second program")
	require.Equal(t, "second program", <-second)
	require.True(t, app.Terminal.Available())
	require.Equal(t, 1, app.events.GetSubscriberCount())
}

func TestForegroundReplaysPendingPrompts(t *testing.T) {
	t.Parallel()
	app := NewForTest(t.Context())
	t.Cleanup(app.ShutdownForTest)
	t.Cleanup(app.stopTUISubscriptions)
	app.SetForeground(false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.SSHPrompts.SetCanAnswer(func() bool { return true })
	app.PinentryPrompts.SetCanAnswer(func() bool { return true })
	var prompts sync.WaitGroup
	prompts.Go(func() {
		_, _ = app.Permissions.Request(ctx, permission.CreatePermissionRequest{SessionID: "source", ToolName: "bash", Action: "execute"})
	})
	prompts.Go(func() {
		_, _ = app.Questions.Ask(ctx, question.Request{SessionID: "source", Questions: []question.Question{{Type: question.TypeFreeText, Text: "Continue?"}}})
	})
	prompts.Go(func() { _, _ = app.SSHPrompts.Prompt(ctx, sshaskpass.PromptRequest{ID: "ssh"}) })
	prompts.Go(func() { _, _ = app.PinentryPrompts.Prompt(ctx, pinentry.PromptRequest{ID: "gpg"}) })
	t.Cleanup(func() { cancel(); prompts.Wait() })
	require.Eventually(t, func() bool {
		return len(app.Permissions.ActiveRequests()) == 1 && len(app.Questions.Pending()) == 1 &&
			len(app.SSHPrompts.Pending()) == 1 && len(app.PinentryPrompts.Pending()) == 1
	}, time.Second, time.Millisecond)

	// Activation before the first subscription must also recover pending
	// prompts once that subscription attaches.
	app.SetForeground(true)
	msgs := make(chan tea.Msg, 32)
	go app.SubscribeTo(func(msg tea.Msg) { msgs <- msg })
	seen := make(map[string]bool)
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for len(seen) < 4 {
		select {
		case msg := <-msgs:
			switch msg.(type) {
			case pubsub.Event[permission.PermissionRequest]:
				seen["permission"] = true
			case pubsub.Event[question.Request]:
				seen["question"] = true
			case pubsub.Event[sshaskpass.PromptRequest]:
				seen["ssh"] = true
			case pubsub.Event[pinentry.PromptRequest]:
				seen["gpg"] = true
			}
		case <-deadline.C:
			t.Fatalf("missing replayed prompts: got %v", seen)
		}
	}
}

func TestSubscribeToRacesShutdown(t *testing.T) {
	t.Parallel()
	app := NewForTest(t.Context())
	t.Cleanup(app.ShutdownForTest)
	var subscribers sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		subscribers.Go(func() {
			<-start
			app.SubscribeTo(func(tea.Msg) {})
		})
	}
	close(start)
	app.stopTUISubscriptions()
	done := make(chan struct{})
	go func() { subscribers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("subscription registered after shutdown started")
	}
	require.False(t, app.Terminal.Available())
}
