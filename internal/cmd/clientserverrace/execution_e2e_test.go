package clientserverrace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/client/clienttest"
	"github.com/stretchr/testify/require"
)

// TestExecutionToolsEndToEnd drives real tool calls through the built CLI
// and then reopens its persisted transcript after the executing process
// exits. The provider is a deterministic local HTTP server.
func TestExecutionToolsEndToEnd(t *testing.T) {
	bin := crushBinary(t)
	for _, clientServer := range []bool{false, true} {
		t.Run(fmt.Sprintf("client-server=%t", clientServer), func(t *testing.T) {
			sb := newSandbox(t, bin, "SHELL=/bin/sh",
				"CRUSH_CLIENT_SERVER="+strconv.FormatBool(clientServer),
				"CRUSH_DISABLE_DEFAULT_PROVIDERS=1")
			dataDir := filepath.Join(sb.dir, "data")
			require.NoError(t, os.WriteFile(filepath.Join(sb.project, "seed.txt"), []byte("seed-marker\nneedle-marker\n"), 0o600))
			script := newExecutionScript(sb.project)
			provider := clienttest.NewServer(http.HandlerFunc(script.serve(t)))
			t.Cleanup(provider.Close)
			writeExecutionMockConfig(t, sb, provider.URL+"/v1")

			var server *proc
			args := []string{"--cwd", sb.project, "--data-dir", dataDir}
			if clientServer {
				server = sb.start(t, "server", "--cwd", sb.project, "server", "--host", sb.host)
				t.Cleanup(func() { _ = server.cmd.Process.Signal(syscall.SIGTERM) })
				require.Eventually(t, func() bool { return pingHealth(sb.socket) == nil },
					30*time.Second, 50*time.Millisecond, "server output:\n%s", sb.output("server"))
				args = append(args, "--host", sb.host)
			}
			// An explicit --host selects server mode even when the environment
			// says false, so the standalone invocation must omit that flag.
			args = append(args, "run", "--quiet", "Exercise the execution tools.")
			output := executionCLI(t, sb, sb.env, args...)
			require.Contains(t, output, "execution-e2e-complete")
			script.mu.Lock()
			finished := script.finished
			script.mu.Unlock()
			require.True(t, finished, "the model did not observe every tool result")

			for name, expected := range map[string]string{"created.txt": "after\n", "shell.txt": "shell-file\n"} {
				content, err := os.ReadFile(filepath.Join(sb.project, name))
				require.NoError(t, err)
				require.Equal(t, expected, string(content))
			}
			if server != nil {
				// An explicitly started server refuses idle-control shutdown;
				// signal the process this test owns and await graceful cleanup.
				require.NoError(t, server.cmd.Process.Signal(syscall.SIGTERM))
				select {
				case <-server.done:
					if server.err != nil {
						var exit *exec.ExitError
						require.ErrorAs(t, server.err, &exit, sb.output("server"))
						require.Equal(t, 128+int(syscall.SIGTERM), exit.ExitCode(), sb.output("server"))
					}
				case <-time.After(20 * time.Second):
					t.Fatalf("server did not stop before persistence check\n%s", sb.output("server"))
				}
			}
			require.NoFileExists(t, sb.socket)

			// Reopen the on-disk database through a fresh standalone process,
			// so an in-memory server response cannot satisfy this assertion.
			env := append([]string(nil), sb.env...)
			for i, entry := range env {
				if strings.HasPrefix(entry, "CRUSH_CLIENT_SERVER=") {
					env[i] = "CRUSH_CLIENT_SERVER=0"
				}
			}
			transcript := executionCLI(t, sb, env, "--cwd", sb.project, "--data-dir", dataDir, "session", "last", "--json")
			verifyExecutionTranscript(t, transcript, script.calls)
			t.Logf("Verified standalone=%t: %d tool results persisted; file edits, shell output, background output/cancel, and fresh CLI session read passed", !clientServer, len(script.calls))
		})
	}
}

func executionCLI(t *testing.T, sb *sandbox, env []string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, sb.bin, args...)
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "crush %q\n%s", args, output)
	return string(output)
}

func writeExecutionMockConfig(t *testing.T, sb *sandbox, url string) {
	t.Helper()
	writeMockConfig(t, sb, url)
	path := filepath.Join(sb.dir, "xdg_config_home", "crush", "crush.json")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(content, &cfg))
	model := cfg["providers"].(map[string]any)["mock"].(map[string]any)["models"].([]any)[0].(map[string]any)
	model["context_window"], model["default_max_tokens"] = 200000, 4096
	content, err = json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, content, 0o600))
}

type executionCall struct {
	name     string
	input    map[string]any
	expected []string
}

type executionScript struct {
	mu       sync.Mutex
	calls    []executionCall
	finished bool
}

func newExecutionScript(project string) *executionScript {
	created := filepath.Join(project, "created.txt")
	return &executionScript{calls: []executionCall{
		{"view", map[string]any{"file_path": filepath.Join(project, "seed.txt")}, []string{"seed-marker"}},
		{"grep", map[string]any{"pattern": "needle-marker", "path": project, "include": "*.txt"}, []string{"seed.txt", "needle-marker"}},
		{"glob", map[string]any{"pattern": "*.txt", "path": project}, []string{"seed.txt"}},
		{"write", map[string]any{"file_path": created, "content": "before\n"}, nil},
		{"view", map[string]any{"file_path": created}, []string{"before"}},
		{"edit", map[string]any{"file_path": created, "old_string": "before", "new_string": "after"}, nil},
		{"bash", map[string]any{"command": "printf 'shell-marker\\n'; cat created.txt; printf 'shell-file\\n' > shell.txt", "description": "check files"}, []string{"shell-marker", "after"}},
		{"bash", map[string]any{"command": "printf 'background-marker\\n'; sleep 30", "description": "background check", "run_in_background": true}, []string{"Background shell started with ID:"}},
		{"job_output", map[string]any{}, []string{"Status: running", "background-marker"}},
		{"job_kill", map[string]any{}, []string{"terminated successfully"}},
		{"job_output", map[string]any{}, []string{"No background jobs in this session."}},
		{"view", map[string]any{"file_path": filepath.Join(project, "shell.txt")}, []string{"shell-file"}},
	}}
}

func executionCallID(index int) string { return fmt.Sprintf("execution-%02d", index) }

func (s *executionScript) serve(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read mock request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if strings.Contains(string(body), "Generate a concise title") {
			writeExecutionReply(w, map[string]any{"role": "assistant", "content": "Execution test"}, "stop")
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
			t.Errorf("decode mock request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		results := make(map[string]string)
		for _, message := range request.Messages {
			if message.Role == "tool" {
				results[message.ToolCallID] = executionContent(message.Content)
			}
		}
		for index, call := range s.calls {
			result, found := results[executionCallID(index)]
			if found {
				for _, expected := range call.expected {
					if !strings.Contains(result, expected) {
						t.Errorf("%s result missing %q: %s", call.name, expected, result)
						writeExecutionReply(w, map[string]any{"content": "execution-e2e-failed"}, "stop")
						return
					}
				}
				continue
			}
			input := call.input
			if index == 8 || index == 9 {
				match := regexp.MustCompile(`ID: ([A-Fa-f0-9]+)`).FindStringSubmatch(results[executionCallID(7)])
				if len(match) != 2 {
					t.Errorf("no job ID in background result: %s", results[executionCallID(7)])
					writeExecutionReply(w, map[string]any{"content": "execution-e2e-failed"}, "stop")
					return
				}
				input = map[string]any{"shell_id": match[1]}
			}
			arguments, _ := json.Marshal(input)
			writeExecutionReply(w, map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"index": 0, "id": executionCallID(index), "type": "function",
					"function": map[string]any{"name": call.name, "arguments": string(arguments)},
				}},
			}, "tool_calls")
			return
		}
		s.mu.Lock()
		s.finished = true
		s.mu.Unlock()
		writeExecutionReply(w, map[string]any{"role": "assistant", "content": "execution-e2e-complete"}, "stop")
	}
}

func executionContent(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct{ Text string }
	if json.Unmarshal(raw, &parts) == nil {
		for _, part := range parts {
			text += part.Text
		}
	}
	return text
}

func writeExecutionReply(w http.ResponseWriter, delta map[string]any, finish string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for i, part := range []map[string]any{delta, {}} {
		var reason any
		if i == 1 {
			reason = finish
		}
		chunk, _ := json.Marshal(map[string]any{
			"id": "execution", "object": "chat.completion.chunk", "created": 0, "model": "mock-model",
			"choices": []any{map[string]any{"index": 0, "delta": part, "finish_reason": reason}},
		})
		fmt.Fprintf(w, "data: %s\n\n", chunk)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func verifyExecutionTranscript(t *testing.T, raw string, calls []executionCall) {
	t.Helper()
	var transcript struct {
		Messages []struct {
			Parts []struct {
				Type       string `json:"type"`
				ToolCallID string `json:"tool_call_id"`
				Name       string `json:"name"`
				Content    string `json:"content"`
				IsError    bool   `json:"is_error"`
			} `json:"parts"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &transcript), raw)
	results := make(map[string]string)
	for _, message := range transcript.Messages {
		for _, part := range message.Parts {
			if part.Type == "tool_result" {
				require.False(t, part.IsError, "%s: %s", part.Name, part.Content)
				results[part.ToolCallID] = part.Content
			}
		}
	}
	require.Len(t, results, len(calls))
	for index, call := range calls {
		result, found := results[executionCallID(index)]
		require.True(t, found, "missing persisted %s result", call.name)
		for _, expected := range call.expected {
			require.Contains(t, result, expected)
		}
	}
}
