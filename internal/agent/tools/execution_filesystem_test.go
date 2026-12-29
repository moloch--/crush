package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/execution"
	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/permission/testutil"
	"github.com/stretchr/testify/require"
)

type filesystemEnvironment struct {
	execution.Local
	filesystem execution.FileSystem
}

func (e filesystemEnvironment) FS() execution.FileSystem { return e.filesystem }

type injectedFileSystem struct {
	execution.LocalFileSystem
	content     string
	opened      []string
	read        []string
	resolved    []string
	createError error
	created     []string
}

func (f *injectedFileSystem) ReadFile(_ context.Context, path string) ([]byte, error) {
	f.read = append(f.read, path)
	return []byte(f.content), nil
}

func (f *injectedFileSystem) Open(_ context.Context, path string) (execution.ReadFile, error) {
	f.opened = append(f.opened, path)
	return stringFile{strings.NewReader(f.content)}, nil
}

func (f *injectedFileSystem) Resolve(ctx context.Context, root fsext.Root, path string) (string, bool) {
	f.resolved = append(f.resolved, path)
	return f.LocalFileSystem.Resolve(ctx, root, path)
}

func (f *injectedFileSystem) CreateNoFollow(ctx context.Context, path string, mode os.FileMode) (execution.WriteFile, error) {
	f.created = append(f.created, path)
	if f.createError != nil {
		return nil, f.createError
	}
	return f.LocalFileSystem.CreateNoFollow(ctx, path, mode)
}

type stringFile struct{ *strings.Reader }

func (stringFile) Close() error { return nil }

func TestViewUsesExecutionFileSystem(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(path, []byte("disk content\n"), 0o644))
	realPath, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	fs := &injectedFileSystem{content: "execution content\n"}
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "execution-view")

	tool := NewViewToolWithEnvironment(filesystemEnvironment{filesystem: fs}, nil, &testutil.MockPermissionService{}, mockFileTracker{}, nil, dir, 0)
	resp := runViewTool(t, tool, ctx, ViewParams{FilePath: path})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "execution content")
	require.NotContains(t, resp.Content, "disk content")
	require.Equal(t, []string{realPath}, fs.opened)
	require.Contains(t, fs.resolved, path)
}

func TestEditorOverlayPrecedesExecutionFileSystem(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "file.txt")
	fs := &injectedFileSystem{content: "execution content"}
	host := &fakeHost{files: map[string]string{path: "unsaved editor content"}}
	ctx := execution.WithEnvironment(t.Context(), filesystemEnvironment{filesystem: fs})
	ctx = WithHost(ctx, host)

	content, err := readFile(ctx, path)
	require.NoError(t, err)
	require.Equal(t, "unsaved editor content", string(content))
	require.Empty(t, fs.read)

	outside := filepath.Join(t.TempDir(), "outside.txt")
	content, err = readFile(ctx, outside)
	require.NoError(t, err)
	require.Equal(t, "execution content", string(content))
	require.Equal(t, []string{outside}, fs.read)

	// An editor that already supplied a file remains authoritative on error.
	delete(host.files, path)
	_, err = readFile(ctx, path)
	require.ErrorContains(t, err, "not in the project")
	require.Equal(t, []string{outside}, fs.read)
}

func TestWriteUsesExecutionFileSystemFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o644))
	fs := &injectedFileSystem{content: "original", createError: errors.New("execution write denied")}
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "execution-write")
	tool := NewWriteToolWithEnvironment(filesystemEnvironment{filesystem: fs}, nil, &testutil.MockPermissionService{}, &mockHistoryService{}, mockFileTrackerService{}, dir)
	input, err := json.Marshal(WriteParams{FilePath: path, Content: "replacement"})
	require.NoError(t, err)

	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "write", Name: WriteToolName, Input: string(input)})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "execution write denied")
	require.Len(t, fs.created, 1)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(content))
}

func TestGrepReadsThroughExecutionFileSystem(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(path, []byte("disk content\n"), 0o644))
	fs := &injectedFileSystem{content: "execution needle\n"}
	ctx := execution.WithEnvironment(t.Context(), filesystemEnvironment{filesystem: fs})

	matches, err := searchFilesWithRegex(ctx, "needle", dir, "")
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "execution needle", matches[0].lineText)
	require.Equal(t, []string{path}, fs.opened)
}

func TestViewKeepsConstructionTimeRoot(t *testing.T) {
	t.Parallel()
	workingDir, outside := containmentDirs(t)
	link := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(workingDir, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	perms := testutil.NewRecordingPermissionService(false)
	tool := NewViewTool(nil, perms, mockFileTracker{}, nil, link, 0)

	// Retargeting the workspace after construction must not grant the new root.
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink(outside, link))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "file.txt"), []byte("outside"), 0o644))
	resp := runToolForTest(t, tool, ViewToolName, ViewParams{FilePath: "file.txt"})
	require.Equal(t, NewPermissionDeniedResponse(), resp)
	require.Len(t, perms.Requests(), 1)
}
