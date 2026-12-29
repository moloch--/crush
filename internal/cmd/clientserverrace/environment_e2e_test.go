//go:build !windows

package clientserverrace_test

import (
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/crush/internal/client/clienttest"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"github.com/stretchr/testify/require"
)

// TestEnvironmentSwitchingEndToEnd uses real keys and a terminal, then
// reopens both databases with a fresh CLI to check persisted isolation.
func TestEnvironmentSwitchingEndToEnd(t *testing.T) {
	bin := crushBinary(t)
	for _, mode := range []string{"standalone", "unix-server"} {
		t.Run(mode, func(t *testing.T) {
			sb := newSandbox(t, bin, "SHELL=/bin/sh", "TERM=xterm-256color",
				"COLORTERM=truecolor", "CRUSH_CLIENT_SERVER=false",
				"CRUSH_DISABLE_DEFAULT_PROVIDERS=1")
			alpha, beta := sb.project, filepath.Join(sb.dir, "beta")
			for _, dir := range []string{alpha, beta} {
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Isolated environment test\n"), 0o600))
			}
			script := &environmentScript{}
			provider := clienttest.NewServer(http.HandlerFunc(script.serve(t)))
			t.Cleanup(provider.Close)
			writeExecutionMockConfig(t, sb, provider.URL+"/v1")
			configPath := filepath.Join(sb.dir, "xdg_config_home", "crush", "crush.json")
			content, err := os.ReadFile(configPath)
			require.NoError(t, err)
			var cfg map[string]any
			require.NoError(t, json.Unmarshal(content, &cfg))
			cfg["environments"] = map[string]any{
				"alpha":   map[string]string{"working_dir": alpha},
				"beta":    map[string]string{"working_dir": beta},
				"missing": map[string]string{"working_dir": filepath.Join(sb.dir, "missing")},
			}
			content, err = json.Marshal(cfg)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(configPath, content, 0o600))

			args := []string{"--cwd", alpha, "--yolo", "--debug"}
			var server *proc
			if mode == "unix-server" {
				server = sb.start(t, "server", "--cwd", alpha, "server", "--host", sb.host)
				t.Cleanup(func() { _ = server.cmd.Process.Signal(syscall.SIGTERM) })
				require.Eventually(t, func() bool { return pingHealth(sb.socket) == nil },
					30*time.Second, 50*time.Millisecond, "server output:\n%s", sb.output("server"))
				args = append(args, "--host", sb.host)
			}
			terminal := startEnvironmentTUI(t, sb, args)
			terminal.waitText(t, "Env: alpha")
			terminal.submit(t, "!printf 'alpha-shell-marker\\n' > alpha-shell.txt; printf 'alpha-output-marker\\n'")
			terminal.waitText(t, "alpha-output-marker")
			waitEnvironmentFile(t, filepath.Join(alpha, "alpha-shell.txt"), "alpha-shell-marker\n")

			terminal.submit(t, "START_ALPHA_JOB")
			terminal.waitText(t, "alpha-job-ready")
			waitEnvironmentFile(t, filepath.Join(alpha, "alpha-job-started.txt"), "started\n")
			// The profile stays visible when a wide chat replaces its header
			// with the sidebar, as well as in the compact initial layout.
			terminal.resize(t, 150, 44)
			terminal.waitText(t, "Modified Files")
			terminal.waitText(t, "Env: alpha")
			terminal.send(t, "ALPHA_DRAFT_READY")
			terminal.waitText(t, "ALPHA_DRAFT_READY")

			terminal.pick(t, "missing")
			terminal.waitText(t, `open environment "missing"`)
			terminal.send(t, "\x1b")
			terminal.waitEnvironment(t, "alpha")
			require.Contains(t, terminal.screen(), "ALPHA_DRAFT_READY")

			terminal.pick(t, "beta")
			terminal.waitEnvironment(t, "beta")
			require.NotContains(t, terminal.screen(), "ALPHA_DRAFT_READY")
			terminal.submit(t, "!printf 'beta-shell-marker\\n' > beta-shell.txt; printf 'beta-output-marker\\n'")
			terminal.waitText(t, "beta-output-marker")
			waitEnvironmentFile(t, filepath.Join(beta, "beta-shell.txt"), "beta-shell-marker\n")
			terminal.submit(t, "CHECK_BETA_JOBS")
			terminal.waitText(t, "beta-jobs-hidden")

			terminal.pick(t, "alpha")
			terminal.waitEnvironment(t, "alpha")
			terminal.waitText(t, "ALPHA_DRAFT_READY")
			// Submit only Enter: the model must receive the restored draft.
			terminal.send(t, "\r")
			terminal.waitText(t, "alpha-job-restored")

			terminal.pick(t, "beta")
			terminal.waitEnvironment(t, "beta")
			require.NoError(t, os.WriteFile(filepath.Join(alpha, "release-alpha"), nil, 0o600))
			waitEnvironmentFile(t, filepath.Join(alpha, "alpha-job-completed.txt"), "alpha-job-completed\n")
			root, err := os.ReadFile(filepath.Join(alpha, "alpha-job-root.txt"))
			require.NoError(t, err)
			resolvedAlpha, err := filepath.EvalSymlinks(alpha)
			require.NoError(t, err)
			resolvedRoot, err := filepath.EvalSymlinks(strings.TrimSpace(string(root)))
			require.NoError(t, err)
			require.Equal(t, resolvedAlpha, resolvedRoot)
			require.NoFileExists(t, filepath.Join(beta, "alpha-job-completed.txt"))
			require.NoFileExists(t, filepath.Join(beta, "alpha-shell.txt"))
			require.NoFileExists(t, filepath.Join(alpha, "beta-shell.txt"))
			terminal.quit(t)
			if server != nil {
				require.NoError(t, server.cmd.Process.Signal(syscall.SIGTERM))
				select {
				case <-server.done:
				case <-time.After(20 * time.Second):
					t.Fatalf("server failed to stop: %s", sb.output("server"))
				}
			}

			alphaTranscript := executionCLI(t, sb, sb.env, "--cwd", alpha, "session", "last", "--json")
			betaTranscript := executionCLI(t, sb, sb.env, "--cwd", beta, "session", "last", "--json")
			for _, marker := range []string{"START_ALPHA_JOB", "ALPHA_DRAFT_READY", "alpha-job-restored"} {
				require.Contains(t, alphaTranscript, marker)
				require.NotContains(t, betaTranscript, marker)
			}
			for _, marker := range []string{"CHECK_BETA_JOBS", "beta-jobs-hidden"} {
				require.Contains(t, betaTranscript, marker)
				require.NotContains(t, alphaTranscript, marker)
			}
			var alphaSession, betaSession struct {
				Meta struct {
					ID string `json:"id"`
				} `json:"meta"`
			}
			require.NoError(t, json.Unmarshal([]byte(alphaTranscript), &alphaSession))
			require.NoError(t, json.Unmarshal([]byte(betaTranscript), &betaSession))
			require.NotEmpty(t, alphaSession.Meta.ID)
			require.NotEqual(t, alphaSession.Meta.ID, betaSession.Meta.ID)
			alphaParts := environmentDatabaseParts(t, alpha)
			betaParts := environmentDatabaseParts(t, beta)
			for _, marker := range []string{"alpha-output-marker", "START_ALPHA_JOB", "ALPHA_DRAFT_READY"} {
				require.Contains(t, alphaParts, marker)
				require.NotContains(t, betaParts, marker)
			}
			for _, marker := range []string{"beta-output-marker", "CHECK_BETA_JOBS"} {
				require.Contains(t, betaParts, marker)
				require.NotContains(t, alphaParts, marker)
			}
			t.Logf("%s: shell roots and databases isolated; failed switch preserved draft; returning restored session/draft and running job; alpha job completed while beta active", mode)
		})
	}
}

// Shell commands are not exported by session last --json, so read their
// persisted parts without migrating or otherwise changing the database.
func environmentDatabaseParts(t *testing.T, project string) string {
	t.Helper()
	conn, err := db.ConnectReadOnly(t.Context(), filepath.Join(project, ".crush", "crush.db"))
	require.NoError(t, err)
	defer conn.Close()
	rows, err := conn.QueryContext(t.Context(), "SELECT session_id, parts FROM messages")
	require.NoError(t, err)
	defer rows.Close()
	var parts strings.Builder
	sessions := map[string]bool{}
	for rows.Next() {
		var sessionID, content string
		require.NoError(t, rows.Scan(&sessionID, &content))
		sessions[sessionID] = true
		parts.WriteString(content)
	}
	require.NoError(t, rows.Err())
	require.Len(t, sessions, 1, "returning must resume the original session")
	return parts.String()
}

type environmentTUI struct {
	cmd  *exec.Cmd
	pty  *os.File
	emu  *cvt.SafeEmulator
	done chan struct{}
	err  error
}

func startEnvironmentTUI(t *testing.T, sb *sandbox, args []string) *environmentTUI {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), sb.bin, args...)
	cmd.Env, cmd.Dir = sb.env, sb.project
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 110, Rows: 44})
	require.NoError(t, err)
	emulator := cvt.NewSafeEmulator(110, 44)
	emulator.SetDefaultForegroundColor(color.White)
	emulator.SetDefaultBackgroundColor(color.Black)
	p := &environmentTUI{cmd: cmd, pty: master, emu: emulator, done: make(chan struct{})}
	go func() { _, _ = io.Copy(master, emulator) }()
	go func() { _, _ = io.Copy(emulator, master) }()
	go func() { p.err = cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = cmd.Process.Kill()
			<-p.done
		}
		_ = master.Close()
		_ = emulator.Close()
	})
	return p
}

func (p *environmentTUI) screen() string { return ansi.Strip(p.emu.Render()) }

func (p *environmentTUI) send(t *testing.T, keys string) {
	t.Helper()
	_, err := io.WriteString(p.pty, keys)
	require.NoError(t, err)
}

func (p *environmentTUI) resize(t *testing.T, cols, rows uint16) {
	t.Helper()
	p.emu.Resize(int(cols), int(rows))
	require.NoError(t, pty.Setsize(p.pty, &pty.Winsize{Cols: cols, Rows: rows}))
}

func (p *environmentTUI) submit(t *testing.T, text string) {
	t.Helper()
	p.send(t, text+"\r")
}

func (p *environmentTUI) waitText(t *testing.T, text string) {
	t.Helper()
	p.waitScreen(t, text, func(screen string) bool { return strings.Contains(screen, text) })
}

func (p *environmentTUI) waitScreen(t *testing.T, what string, ready func(string) bool) {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if ready(p.screen()) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %q; screen:\n%s", what, p.screen())
		case <-p.done:
			t.Fatalf("TUI exited waiting for %q: %v; screen:\n%s", what, p.err, p.screen())
		case <-tick.C:
		}
	}
}

func (p *environmentTUI) pick(t *testing.T, name string) {
	t.Helper()
	p.send(t, "\x10")
	p.waitText(t, "Commands")
	p.send(t, "Switch environment")
	p.waitText(t, "Switch environment")
	p.send(t, "\r")
	p.waitText(t, "Filter environments")
	p.send(t, name)
	p.waitText(t, name)
	p.send(t, "\r")
}

func (p *environmentTUI) waitEnvironment(t *testing.T, name string) {
	t.Helper()
	p.waitScreen(t, "active environment "+name, func(screen string) bool {
		return strings.Contains(screen, "Env: "+name) && !strings.Contains(screen, "Switch environment")
	})
}

func (p *environmentTUI) quit(t *testing.T) {
	t.Helper()
	p.send(t, "\x03")
	p.waitText(t, "Are you sure you want to quit?")
	p.send(t, "y")
	select {
	case <-p.done:
		require.NoError(t, p.err)
	case <-time.After(10 * time.Second):
		t.Fatalf("TUI did not exit; screen:\n%s", p.screen())
	}
}

func waitEnvironmentFile(t *testing.T, path, expected string) {
	t.Helper()
	require.Eventually(t, func() bool {
		content, err := os.ReadFile(path)
		return err == nil && string(content) == expected
	}, 15*time.Second, 25*time.Millisecond, "waiting for %s containing %q", path, expected)
}

type environmentScript struct {
	mu    sync.Mutex
	jobID string
}

func (s *environmentScript) serve(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if strings.Contains(string(body), "Generate a concise title") {
			writeExecutionReply(w, map[string]any{"role": "assistant", "content": "Environment test"}, "stop")
			return
		}
		var request struct {
			Messages []struct {
				Role       string          `json:"role"`
				ToolCallID string          `json:"tool_call_id"`
				Content    json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("decode model request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lastUser := ""
		results := map[string]string{}
		for _, msg := range request.Messages {
			if msg.Role == "user" {
				lastUser = executionContent(msg.Content)
			}
			if msg.Role == "tool" {
				results[msg.ToolCallID] = executionContent(msg.Content)
			}
		}
		tool := func(id, name string, input map[string]any) {
			arguments, _ := json.Marshal(input)
			writeExecutionReply(w, map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": string(arguments)},
			}}}, "tool_calls")
		}
		check := func(id string, expected ...string) bool {
			result, found := results[id]
			if !found {
				return false
			}
			for _, want := range expected {
				if !strings.Contains(result, want) {
					t.Errorf("%s result lacks %q: %s", id, want, result)
				}
			}
			return true
		}
		var reply string
		s.mu.Lock()
		jobID := s.jobID
		s.mu.Unlock()
		switch {
		case strings.Contains(lastUser, "<job-report"):
			reply = "alpha-job-report-observed"
		case strings.Contains(lastUser, "START_ALPHA_JOB"):
			if !check("alpha-start", "Background shell started with ID:") {
				tool("alpha-start", "bash", map[string]any{
					"command":     "printf 'started\\n' > alpha-job-started.txt; printf 'alpha-job-live\\n'; while [ ! -f release-alpha ]; do sleep 0.1; done; pwd > alpha-job-root.txt; printf 'alpha-job-completed\\n' > alpha-job-completed.txt; printf 'alpha-job-done\\n'",
					"description": "wait for alpha release", "run_in_background": true,
				})
				return
			}
			match := regexp.MustCompile(`ID: ([A-Fa-f0-9]+)`).FindStringSubmatch(results["alpha-start"])
			if len(match) != 2 {
				t.Errorf("no job ID in %s", results["alpha-start"])
				reply = "no-job-id"
				break
			}
			s.mu.Lock()
			s.jobID = match[1]
			s.mu.Unlock()
			reply = "alpha-job-ready"
		case strings.Contains(lastUser, "CHECK_BETA_JOBS"):
			if !check("beta-list", "No background jobs in this session.") {
				tool("beta-list", "job_output", map[string]any{})
				return
			}
			if !check("beta-lookup", "background shell not found: "+jobID) {
				tool("beta-lookup", "job_output", map[string]any{"shell_id": jobID})
				return
			}
			reply = "beta-jobs-hidden"
		case strings.Contains(lastUser, "ALPHA_DRAFT_READY"):
			if !check("alpha-read", "Status: running", "alpha-job-live") {
				tool("alpha-read", "job_output", map[string]any{"shell_id": jobID})
				return
			}
			reply = "alpha-job-restored"
		default:
			t.Errorf("unexpected model prompt: %s", lastUser)
			reply = "unexpected-prompt"
		}
		writeExecutionReply(w, map[string]any{"role": "assistant", "content": reply}, "stop")
	}
}
