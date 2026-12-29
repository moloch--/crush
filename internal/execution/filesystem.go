package execution

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/charmbracelet/crush/internal/fsext"
)

// ReadFile is an open file used for sequential and offset reads.
type ReadFile interface {
	io.Reader
	io.ReaderAt
	io.Closer
}

// WriteFile is an open file used to replace text content.
type WriteFile interface {
	io.WriteCloser
	io.StringWriter
}

// GlobWalker applies the existing ignore rules during a filesystem walk.
type GlobWalker interface {
	ShouldSkip(string) bool
}

// FileSystem provides the filesystem operations used by built-in file tools.
type FileSystem interface {
	Stat(context.Context, string) (os.FileInfo, error)
	Lstat(context.Context, string) (os.FileInfo, error)
	ReadDir(context.Context, string) ([]os.DirEntry, error)
	ReadFile(context.Context, string) ([]byte, error)
	Open(context.Context, string) (ReadFile, error)
	MkdirAll(context.Context, string, os.FileMode) error
	CreateNoFollow(context.Context, string, os.FileMode) (WriteFile, error)
	NewRoot(context.Context, string) fsext.Root
	Resolve(context.Context, fsext.Root, string) (string, bool)
	ResolvePath(context.Context, string) (string, error)
	EvalSymlinks(context.Context, string) (string, error)
	Expand(context.Context, string) (string, error)
	ListDirectory(context.Context, string, []string, int, int) ([]string, bool, error)
	Glob(context.Context, string, string, int) ([]string, bool, error)
	Walk(context.Context, string, filepath.WalkFunc) error
	NewGlobWalker(context.Context, string) GlobWalker
}

// LocalFileSystem preserves the local os and fsext filesystem behavior.
type LocalFileSystem struct{}

func (LocalFileSystem) Stat(_ context.Context, path string) (os.FileInfo, error) {
	return os.Stat(path)
}

func (LocalFileSystem) Lstat(_ context.Context, path string) (os.FileInfo, error) {
	return os.Lstat(path)
}

func (LocalFileSystem) ReadDir(_ context.Context, path string) ([]os.DirEntry, error) {
	return os.ReadDir(path)
}

func (LocalFileSystem) ReadFile(_ context.Context, path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (LocalFileSystem) Open(_ context.Context, path string) (ReadFile, error) {
	return os.Open(path)
}

func (LocalFileSystem) MkdirAll(_ context.Context, path string, mode os.FileMode) error {
	return os.MkdirAll(path, mode)
}

func (LocalFileSystem) CreateNoFollow(_ context.Context, path string, mode os.FileMode) (WriteFile, error) {
	return fsext.CreateNoFollow(path, mode)
}

func (LocalFileSystem) NewRoot(_ context.Context, path string) fsext.Root {
	return fsext.NewRoot(path)
}

func (LocalFileSystem) Resolve(_ context.Context, root fsext.Root, path string) (string, bool) {
	return root.Resolve(path)
}

func (LocalFileSystem) ResolvePath(_ context.Context, path string) (string, error) {
	return fsext.ResolvePath(path)
}

func (LocalFileSystem) EvalSymlinks(_ context.Context, path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

func (LocalFileSystem) Expand(_ context.Context, path string) (string, error) {
	return fsext.Expand(path)
}

func (LocalFileSystem) ListDirectory(_ context.Context, path string, ignore []string, depth, limit int) ([]string, bool, error) {
	return fsext.ListDirectory(path, ignore, depth, limit)
}

func (LocalFileSystem) Glob(ctx context.Context, pattern, path string, limit int) ([]string, bool, error) {
	return fsext.GlobGitignoreAwareCtx(ctx, pattern, path, limit)
}

func (LocalFileSystem) Walk(_ context.Context, path string, fn filepath.WalkFunc) error {
	return filepath.Walk(path, fn)
}

func (LocalFileSystem) NewGlobWalker(_ context.Context, path string) GlobWalker {
	return fsext.NewFastGlobWalker(path)
}
