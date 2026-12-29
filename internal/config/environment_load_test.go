package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

func TestLoadAndReloadEnvironmentProfiles(t *testing.T) {
	workDir, dataDir := isolateReloadEnv(t)
	t.Setenv("CRUSH_DISABLE_PROVIDER_AUTO_UPDATE", "1")
	rcPath := filepath.Join(workDir, "crushrc")
	workspacePath := filepath.Join(dataDir, "crush.json")
	require.NoError(t, os.WriteFile(rcPath, []byte("environment dev --cwd project\n"), 0o644))
	require.NoError(t, os.WriteFile(workspacePath, []byte(`{"environments":{"saved":{"working_dir":"saved-project"}}}`), 0o644))

	store, err := config.Load(t.Context(), workDir, dataDir, false)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(workDir, "project"), store.Config().Environments["dev"].WorkingDir)
	require.Equal(t, filepath.Join(dataDir, "saved-project"), store.Config().Environments["saved"].WorkingDir)
	require.NoError(t, os.WriteFile(rcPath, []byte("environment dev --cwd renamed\n"), 0o644))
	require.NoError(t, os.WriteFile(workspacePath, []byte(`{"environments":{"saved":{"working_dir":"new-project"}}}`), 0o644))
	require.NoError(t, store.ReloadFromDisk(t.Context()))
	require.Equal(t, filepath.Join(workDir, "renamed"), store.Config().Environments["dev"].WorkingDir)
	require.Equal(t, filepath.Join(dataDir, "new-project"), store.Config().Environments["saved"].WorkingDir)

	previous := store.Config()
	require.NoError(t, os.WriteFile(rcPath, []byte("environment 'bad name' --cwd project\n"), 0o644))
	require.ErrorContains(t, store.ReloadFromDisk(t.Context()), "environment name")
	require.Same(t, previous, store.Config())

	require.NoError(t, os.WriteFile(rcPath, []byte("environment dev --cwd project\n"), 0o644))
	require.NoError(t, os.WriteFile(workspacePath, []byte(`{"environments":{"saved":{"working_dir":17}}}`), 0o644))
	require.ErrorContains(t, store.ReloadFromDisk(t.Context()), "invalid environment profiles")
	require.Same(t, previous, store.Config())
}

func TestLoadRejectsInvalidEnvironment(t *testing.T) {
	workDir, dataDir := isolateReloadEnv(t)
	t.Setenv("CRUSH_DISABLE_PROVIDER_AUTO_UPDATE", "1")
	require.NoError(t, os.WriteFile(filepath.Join(workDir, "crush.json"), []byte(`{"environments":{"invalid name":{"working_dir":"project"}}}`), 0o644))
	_, err := config.Load(t.Context(), workDir, dataDir, false)
	require.ErrorContains(t, err, "environment name")
}
