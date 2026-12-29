package execution

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalProcessesPreservesArgsDirectoryStreamsAndExit(t *testing.T) {
	t.Parallel()

	executable, err := os.Executable()
	require.NoError(t, err)
	processes := LocalProcesses{}
	found, err := processes.LookPath(t.Context(), executable)
	require.NoError(t, err)
	require.Equal(t, executable, found)
	args := []string{"$HOME", "; echo literal", "two words", "--pre=x"}
	cmd := processes.Command(t.Context(), found, append([]string{"-test.run=^TestLocalProcessHelper$", "--", "echo"}, args...)...)
	dir := t.TempDir()
	cmd.SetDir(dir)
	var stderr bytes.Buffer
	cmd.SetStderr(&stderr)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	data, err := io.ReadAll(stdout)
	require.NoError(t, err)
	err = cmd.Wait()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 7, exitErr.ExitCode())
	require.Equal(t, "helper stderr", stderr.String())
	var got struct {
		Cwd  string
		Args []string
	}
	require.NoError(t, json.Unmarshal(data, &got))
	physicalDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	physicalGot, err := filepath.EvalSymlinks(got.Cwd)
	require.NoError(t, err)
	require.Equal(t, physicalDir, physicalGot)
	require.Equal(t, args, got.Args)
}

func TestLocalProcessesCancellationStopsStartedCommand(t *testing.T) {
	t.Parallel()

	executable, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := (LocalProcesses{}).Command(ctx, executable, "-test.run=^TestLocalProcessHelper$", "--", "wait")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", line)
	cancel()
	require.Error(t, cmd.Wait())
}

// TestLocalProcessHelper supplies a portable child process for these tests.
func TestLocalProcessHelper(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) <= i+1 {
		return
	}
	switch os.Args[i+1] {
	case "echo":
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(8)
		}
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Cwd  string
			Args []string
		}{cwd, os.Args[i+2:]})
		_, _ = fmt.Fprint(os.Stderr, "helper stderr")
		os.Exit(7)
	case "wait":
		_, _ = fmt.Fprintln(os.Stdout, "ready")
		time.Sleep(time.Hour)
		os.Exit(9)
	default:
		os.Exit(10)
	}
}
