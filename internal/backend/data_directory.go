package backend

import (
	"fmt"
	"slices"
	"sync"

	"github.com/charmbracelet/crush/internal/dirid"
)

// dataDirectoryClaim keeps a database assigned to one workspace directory
// while creates initialize, deduplicate, or finish shutting down.
type dataDirectoryClaim struct {
	path      string
	id        dirid.ID
	workspace string
	rootID    dirid.ID
	refs      int
}

// reserveDataDirectory runs after the directory exists, so identity checks
// cover symlinks, case aliases and other spellings of the same directory.
// Concurrent creates for the same workspace may share a claim until the
// losing create completes its shutdown after deduplication.
func (b *Backend) reserveDataDirectory(path, workspace string, rootID dirid.ID) (func(), error) {
	key, err := resolveWorkspaceKey(path)
	if err != nil {
		return nil, fmt.Errorf("resolve data directory: %w", err)
	}
	id, _ := dirid.Of(key)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, claim := range b.dataDirectories {
		if claim.path != key && !claim.id.Same(id) {
			continue
		}
		if claim.workspace != workspace && !claim.rootID.Same(rootID) {
			return nil, fmt.Errorf("%w: %q belongs to %q", ErrDataDirectoryInUse, path, claim.workspace)
		}
		claim.refs++
		return b.dataDirectoryRelease(claim), nil
	}
	claim := &dataDirectoryClaim{path: key, id: id, workspace: workspace, rootID: rootID, refs: 1}
	b.dataDirectories = append(b.dataDirectories, claim)
	return b.dataDirectoryRelease(claim), nil
}

func (b *Backend) dataDirectoryRelease(claim *dataDirectoryClaim) func() {
	return sync.OnceFunc(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		claim.refs--
		if claim.refs == 0 {
			b.dataDirectories = slices.DeleteFunc(b.dataDirectories, func(candidate *dataDirectoryClaim) bool { return candidate == claim })
		}
	})
}

func (w *Workspace) releaseDataDirectoryClaim() {
	if w.releaseDataDirectory != nil {
		w.releaseDataDirectory()
	}
}
