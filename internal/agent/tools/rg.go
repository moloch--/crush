package tools

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/log"
)

var getRg = sync.OnceValue(func() string {
	if testing.Testing() {
		return ""
	}
	return findRg(context.Background(), execution.LocalProcesses{})
})

// getRgForContext keeps local discovery cached while resolving other
// environments through their own process runner.
func getRgForContext(ctx context.Context) string {
	runner := execution.FromContext(ctx).Processes()
	if _, local := runner.(execution.LocalProcesses); local {
		return getRg()
	}
	return findRg(ctx, runner)
}

func findRg(ctx context.Context, runner execution.ProcessRunner) string {
	path, err := runner.LookPath(ctx, "rg")
	if err != nil {
		if log.Initialized() {
			slog.Warn("Ripgrep (rg) not found in $PATH. Some grep features might be limited or slower.")
		}
		return ""
	}
	return path
}

func getRgCmd(ctx context.Context, globPattern string) execution.ProcessCommand {
	name := getRgForContext(ctx)
	if name == "" {
		return nil
	}
	// Note: we intentionally do not pass -L (follow symlinks). Following
	// symlinks lets rg escape the search root (into module caches, the nix
	// store, $HOME, etc.) and chase cycles, which pins all cores and can
	// hang. This keeps glob scoped to the tree it was pointed at, matching
	// the grep search command.
	args := []string{"--files", "--null"}
	if globPattern != "" {
		if !filepath.IsAbs(globPattern) && !strings.HasPrefix(globPattern, "/") {
			globPattern = "/" + globPattern
		}
		args = append(args, "--glob", globPattern)
	}
	return execution.FromContext(ctx).Processes().Command(ctx, name, args...)
}

// rgIgnoreFiles returns the .gitignore and .crushignore files that exist
// directly under path.
func rgIgnoreFiles(ctx context.Context, path string) []string {
	var files []string
	for _, name := range []string{".gitignore", ".crushignore"} {
		ignorePath := filepath.Join(path, name)
		if _, err := execution.FromContext(ctx).FS().Stat(ctx, ignorePath); err == nil {
			files = append(files, ignorePath)
		}
	}
	return files
}

// rgSearchCmd builds a ripgrep search command that runs the rg binary at
// name, honouring the given ignore files. It owns every flag, so the
// model's pattern and path always land after -e and --, where ripgrep
// cannot read them as options like --pre.
func rgSearchCmd(ctx context.Context, name, pattern, path, include string, limit int, ignoreFiles []string) execution.ProcessCommand {
	// Use -n to show line numbers, -0 for null separation to handle Windows paths
	args := []string{"--json", "-H", "-n", "-0"}
	if include != "" {
		args = append(args, "--glob", include)
	}
	for _, ignoreFile := range ignoreFiles {
		args = append(args, "--ignore-file", ignoreFile)
	}
	// One file never contributes more than limit matches; the extra line
	// keeps the truncated flag accurate when one file has more.
	if limit > 0 {
		args = append(args, "--max-count", strconv.Itoa(limit+1))
	}
	args = append(args, "-e", pattern, "--", path)

	return execution.FromContext(ctx).Processes().Command(ctx, name, args...)
}

// processExitCode reads exit status without depending on a local OS process.
func processExitCode(err error) (int, bool) {
	var exitErr interface{ ExitCode() int }
	if !errors.As(err, &exitErr) {
		return 0, false
	}
	return exitErr.ExitCode(), true
}
