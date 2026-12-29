package workspace

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/pinentry"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/sshaskpass"
)

type clientPromptKey struct{ kind, id string }

// deliverPrompt retains unanswered credential prompts. Permission requests
// and questions are session-scoped and the server replays them when the UI
// reports its current session. Notifications and replay share the delivery
// lock so a resolved credential prompt cannot be replayed afterwards.
func (w *ClientWorkspace) deliverPrompt(msg tea.Msg, send func(tea.Msg)) bool {
	var key clientPromptKey
	resolved := false
	switch ev := msg.(type) {
	case pubsub.Event[pinentry.PromptRequest]:
		key = clientPromptKey{kind: "gpg", id: ev.Payload.ID}
	case pubsub.Event[pinentry.Notification]:
		key = clientPromptKey{kind: "gpg", id: ev.Payload.RequestID}
		resolved = true
	case pubsub.Event[sshaskpass.PromptRequest]:
		key = clientPromptKey{kind: "ssh", id: ev.Payload.ID}
	case pubsub.Event[sshaskpass.Notification]:
		key = clientPromptKey{kind: "ssh", id: ev.Payload.RequestID}
		resolved = true
	default:
		return false
	}
	w.promptMu.Lock()
	defer w.promptMu.Unlock()
	if resolved {
		delete(w.pendingPrompts, key)
	} else {
		if w.pendingPrompts == nil {
			w.pendingPrompts = make(map[clientPromptKey]tea.Msg)
		}
		w.pendingPrompts[key] = msg
	}
	if send != nil {
		send(msg)
	}
	return true
}

func (w *ClientWorkspace) replayPendingPrompts() {
	w.promptMu.Lock()
	defer w.promptMu.Unlock()
	if w.promptSend != nil && w.terminals.Available() {
		for _, msg := range w.pendingPrompts {
			w.promptSend(msg)
		}
	}
}
