package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/dirid"
	"github.com/charmbracelet/crush/internal/proto"
	"github.com/stretchr/testify/require"
)

func newDataDirectoryBackend(t *testing.T) *Backend {
	t.Helper()
	xdgIsolated(t)
	t.Setenv("CRUSH_DISABLE_PROVIDER_AUTO_UPDATE", "1")
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	b := New(context.Background(), nil, "", nil)
	b.DisableIdleShutdown()
	b.SetCreateGrace(time.Hour)
	t.Cleanup(func() { require.NoError(t, b.ShutdownWorkspaces(context.Background())) })
	return b
}

func TestDataDirectoryRejectsDistinctWorkspaceAndAliases(t *testing.T) {
	b := newDataDirectoryBackend(t)
	first, second := t.TempDir(), t.TempDir()
	data := filepath.Join(t.TempDir(), "MixedCase")
	writeConfig := func(root string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"options": map[string]string{"data_directory": data}})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, "crush.json"), body, 0o600))
	}
	writeConfig(first)
	writeConfig(second)
	ws, _, err := b.CreateWorkspace(protoWS(first, "", newClientID(t)))
	require.NoError(t, err)
	_, _, err = b.CreateWorkspace(protoWS(second, "", newClientID(t)))
	require.ErrorIs(t, err, ErrDataDirectoryInUse, "configured paths must be checked, not only the request override")
	require.ErrorContains(t, err, first)

	alias := filepath.Join(t.TempDir(), "data-alias")
	require.NoError(t, os.Symlink(data, alias))
	_, _, err = b.CreateWorkspace(protoWS(second, alias, newClientID(t)))
	require.ErrorIs(t, err, ErrDataDirectoryInUse)

	rootAlias := filepath.Join(t.TempDir(), "root-alias")
	require.NoError(t, os.Symlink(first, rootAlias))
	joined, _, err := b.CreateWorkspace(protoWS(rootAlias, alias, newClientID(t)))
	require.NoError(t, err)
	require.Same(t, ws, joined, "workspace aliases must keep normal first-wins joining")

	t.Run("case alias", func(t *testing.T) {
		caseAlias := filepath.Join(filepath.Dir(data), strings.ToUpper(filepath.Base(data)))
		id, _ := dirid.Of(data)
		aliasID, ok := dirid.Of(caseAlias)
		if !ok || !id.Same(aliasID) {
			t.Skip("filesystem is case-sensitive")
		}
		_, _, err := b.CreateWorkspace(protoWS(second, caseAlias, newClientID(t)))
		require.ErrorIs(t, err, ErrDataDirectoryInUse)
	})
}

func TestDataDirectoryConcurrentCreates(t *testing.T) {
	for _, sameRoot := range []bool{false, true} {
		t.Run(map[bool]string{false: "distinct roots", true: "same root"}[sameRoot], func(t *testing.T) {
			b := newDataDirectoryBackend(t)
			data, first := t.TempDir(), t.TempDir()
			const count = 4
			type result struct {
				ws  *Workspace
				err error
			}
			results := make(chan result, count)
			start := make(chan struct{})
			for range count {
				root := first
				if !sameRoot {
					root = t.TempDir()
				}
				args := protoWS(root, data, newClientID(t))
				go func(args proto.Workspace) {
					<-start
					ws, _, err := b.CreateWorkspace(args)
					results <- result{ws: ws, err: err}
				}(args)
			}
			close(start)
			var winner *Workspace
			successes := 0
			for range count {
				result := <-results
				if result.err != nil {
					require.False(t, sameRoot)
					require.ErrorIs(t, result.err, ErrDataDirectoryInUse)
					continue
				}
				successes++
				if winner != nil {
					require.Same(t, winner, result.ws)
				}
				winner = result.ws
			}
			if sameRoot {
				require.Equal(t, count, successes)
			} else {
				require.Equal(t, 1, successes)
			}
			b.mu.Lock()
			claims, refs := len(b.dataDirectories), b.dataDirectories[0].refs
			b.mu.Unlock()
			require.Equal(t, 1, claims)
			require.Equal(t, 1, refs, "dedup loser shutdowns must release their reservations")
		})
	}
}

func TestDataDirectoryFailedConnectReleasesClaim(t *testing.T) {
	b := newDataDirectoryBackend(t)
	data := t.TempDir()
	invalidDB := filepath.Join(data, "crush.db")
	require.NoError(t, os.Mkdir(invalidDB, 0o700))
	_, _, err := b.CreateWorkspace(protoWS(t.TempDir(), data, newClientID(t)))
	require.ErrorContains(t, err, "failed to connect to database")
	b.mu.Lock()
	claims := len(b.dataDirectories)
	b.mu.Unlock()
	require.Zero(t, claims)
	require.NoError(t, os.Remove(invalidDB))
	_, _, err = b.CreateWorkspace(protoWS(t.TempDir(), data, newClientID(t)))
	require.NoError(t, err, "a failed create must not strand the data directory")
}

func TestDataDirectoryClaimSurvivesWorkspaceRemoval(t *testing.T) {
	b := newDataDirectoryBackend(t)
	data := t.TempDir()
	clientID := newClientID(t)
	ws, _, err := b.CreateWorkspace(protoWS(t.TempDir(), data, clientID))
	require.NoError(t, err)
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	ws.shutdownFn = func() {
		close(started)
		<-release
		ws.Shutdown()
	}
	done := make(chan error, 1)
	go func() { done <- b.DeleteWorkspace(ws.ID, clientID) }()
	<-started
	require.Zero(t, b.workspaces.Len(), "shutdown is outside the workspace index lock")
	other := t.TempDir()
	_, _, err = b.CreateWorkspace(protoWS(other, data, newClientID(t)))
	require.ErrorIs(t, err, ErrDataDirectoryInUse, "unregistered workspaces still own their open database")
	unblock()
	require.NoError(t, <-done)
	_, _, err = b.CreateWorkspace(protoWS(other, data, newClientID(t)))
	require.NoError(t, err, "the claim ends only after shutdown completes")
}

func TestDataDirectoryReservationCountsWorkspaceAliases(t *testing.T) {
	t.Parallel()
	b, _ := newTestBackend(t)
	root, data := t.TempDir(), t.TempDir()
	rootID, _ := dirid.Of(root)
	first, err := b.reserveDataDirectory(data, root, rootID)
	require.NoError(t, err)
	second, err := b.reserveDataDirectory(data, "another spelling", rootID)
	require.NoError(t, err, "directory identity permits same-workspace aliases")
	first()
	first()
	_, err = b.reserveDataDirectory(data, "distinct workspace", dirid.ID{})
	require.ErrorIs(t, err, ErrDataDirectoryInUse, "one release cannot drop another creator's claim")
	second()
	third, err := b.reserveDataDirectory(data, "distinct workspace", dirid.ID{})
	require.NoError(t, err)
	third()
	require.Empty(t, b.dataDirectories)
}
