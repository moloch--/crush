package shellconfig

import (
	"context"
	"io"
	"strings"
)

var environmentFlags = []flagSpec{
	{name: "--cwd", jsonKey: "working_dir", kind: flagString, op: opSet},
}

// handleEnvironment names a local directory with environment NAME --cwd PATH.
func handleEnvironment(ctx context.Context, args []string, _ io.Reader, _ io.Writer, stderr io.Writer) error {
	b := configBuilderFromCtx(ctx)
	if b == nil {
		return nil
	}
	if len(args) < 4 || strings.TrimSpace(args[1]) == "" {
		return usage(stderr, "usage: environment NAME --cwd PATH")
	}
	profile := make(map[string]any)
	if err := applyFlags(environmentFlags, args, 2, profile, "environment", stderr); err != nil {
		return err
	}
	path, _ := profile["working_dir"].(string)
	if strings.TrimSpace(path) == "" {
		return usage(stderr, "environment: --cwd requires a nonblank local directory")
	}
	b.section("environments")[args[1]] = profile
	return nil
}
