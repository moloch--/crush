package shellconfig

import (
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

func TestEnvironmentProfiles(t *testing.T) {
	t.Parallel()

	data, err := LoadShellConfig(t.Context(), filepath.Join(t.TempDir(), "crushrc"), []byte(`environment project --cwd old
environment project --cwd "../project with spaces"
environment other --cwd /tmp/other
`), nil)
	require.NoError(t, err)
	require.JSONEq(t, `{"environments":{
		"project":{"working_dir":"../project with spaces"},
		"other":{"working_dir":"/tmp/other"}
	}}`, string(data))
}

func TestEnvironmentRejectsInvalidArguments(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		script string
		want   string
	}{
		{script: `environment`, want: "usage: environment"},
		{script: `environment dev`, want: "usage: environment"},
		{script: `environment dev --cwd`, want: "usage: environment"},
		{script: `environment '' --cwd .`, want: "usage: environment"},
		{script: `environment dev --cwd ''`, want: "nonblank local directory"},
		{script: `environment dev --cwd '  '`, want: "nonblank local directory"},
		{script: `environment dev --host machine`, want: "unknown flag"},
		{script: `environment dev --cwd . unexpected`, want: "unknown flag"},
	} {
		t.Run(tt.script, func(t *testing.T) {
			t.Parallel()
			_, err := LoadShellConfig(t.Context(), filepath.Join(t.TempDir(), "crushrc"), []byte(tt.script), nil)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestEnvironmentOutsideConfigIsNoop(t *testing.T) {
	t.Parallel()

	require.NoError(t, shell.Run(t.Context(), shell.RunOptions{
		Command: "environment invalid-arguments",
		Cwd:     t.TempDir(),
	}))
}
