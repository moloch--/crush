package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/home"
	"github.com/invopop/jsonschema"
	"github.com/stretchr/testify/require"
)

func TestValidateEnvironments(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		path string
		want string
	}{
		{name: "work", path: "not-created-yet"},
		{name: "Project_2.dev-x", path: "project with spaces"},
		{name: strings.Repeat("a", 64), path: "."},
		{name: "", path: ".", want: "environment name"},
		{name: "two words", path: ".", want: "environment name"},
		{name: "path/name", path: ".", want: "environment name"},
		{name: "-flag", path: ".", want: "environment name"},
		{name: "bad\nname", path: ".", want: "environment name"},
		{name: strings.Repeat("a", 65), path: ".", want: "environment name"},
		{name: "empty", path: "", want: "must not be blank"},
		{name: "blank", path: "  ", want: "must not be blank"},
		{name: "control", path: "work\x1b[0m", want: "control characters"},
		{name: "ssh", path: "ssh://host/project", want: "not a URI"},
		{name: "unix", path: "unix:///tmp/socket", want: "not a URI"},
		{name: "file", path: "file:///tmp/project", want: "not a URI"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := &Config{Environments: map[string]EnvironmentProfile{tt.name: {WorkingDir: tt.path}}}
			err := cfg.ValidateEnvironments()
			if tt.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.want)
			}
		})
	}
}

func TestEnvironmentPathsAnchorBeforeMerge(t *testing.T) {
	t.Parallel()

	globalDir := t.TempDir()
	projectDir := t.TempDir()
	globalPath := filepath.Join(globalDir, "crush.json")
	projectJSON := filepath.Join(projectDir, "crush.json")
	projectRC := filepath.Join(projectDir, "crushrc")
	require.NoError(t, os.WriteFile(globalPath, []byte(`{"environments":{
		"team.dev":{"working_dir":"projects/team"},
		"override":{"working_dir":"old"},
		"home":{"working_dir":"~/projects/home"}
	}}`), 0o644))
	require.NoError(t, os.WriteFile(projectJSON, []byte(`{"environments":{
		"team.dev":{},
		"override":{"working_dir":"from-json"},
		"json":{"working_dir":"json-project"}
	}}`), 0o644))
	require.NoError(t, os.WriteFile(projectRC, []byte(`environment override --cwd "project with spaces"
environment alias --cwd "./project with spaces"
`), 0o644))

	cfg, loaded, err := loadFromConfigPaths(t.Context(), []string{globalPath, projectJSON, projectRC})
	require.NoError(t, err)
	require.Equal(t, []string{globalPath, projectJSON, projectRC}, loaded)
	require.NoError(t, cfg.ValidateEnvironments())
	require.Equal(t, map[string]EnvironmentProfile{
		"team.dev": {WorkingDir: filepath.Join(globalDir, "projects", "team")},
		"home":     {WorkingDir: filepath.Join(home.Dir(), "projects", "home")},
		"override": {WorkingDir: filepath.Join(projectDir, "project with spaces")},
		"alias":    {WorkingDir: filepath.Join(projectDir, "project with spaces")},
		"json":     {WorkingDir: filepath.Join(projectDir, "json-project")},
	}, cfg.Environments)
}

func TestEnvironmentInvalidSourceValues(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		json string
		want string
	}{
		{name: "blank", json: `{"dev":{"working_dir":" "}}`, want: "must not be blank"},
		{name: "uri", json: `{"dev":{"working_dir":"ssh://host/project"}}`, want: "not a URI"},
		{name: "map-type", json: `[]`, want: "invalid environment profiles"},
		{name: "profile-type", json: `{"dev":12}`, want: "invalid environment profiles"},
		{name: "path-type", json: `{"dev":{"working_dir":12}}`, want: "invalid environment profiles"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "crush.json")
			require.NoError(t, os.WriteFile(path, []byte(`{"environments":`+tt.json+`}`), 0o644))
			_, _, err := loadFromConfigPaths(t.Context(), []string{path})
			require.ErrorContains(t, err, tt.want)
			require.ErrorContains(t, err, path)
		})
	}
}

func TestEnvironmentCloneAndRedaction(t *testing.T) {
	t.Parallel()

	cfg := &Config{Environments: map[string]EnvironmentProfile{"dev": {WorkingDir: "/projects/dev"}}}
	clone := cfg.cloneForWrite()
	clone.Environments["dev"] = EnvironmentProfile{WorkingDir: "/projects/other"}
	require.Equal(t, "/projects/dev", cfg.Environments["dev"].WorkingDir)
	require.Equal(t, cfg.Environments, cfg.Redacted().Environments)
}

func TestEnvironmentJSONSchema(t *testing.T) {
	t.Parallel()

	schema := jsonschema.Reflect(&Config{})
	configSchema := schema.Definitions["Config"]
	profiles, ok := configSchema.Properties.Get("environments")
	require.True(t, ok)
	require.Equal(t, environmentNamePattern, profiles.PropertyNames.Pattern)
	profile := schema.Definitions["EnvironmentProfile"]
	require.Equal(t, []string{"working_dir"}, profile.Required)
	path, ok := profile.Properties.Get("working_dir")
	require.True(t, ok)
	require.EqualValues(t, 1, *path.MinLength)
	data, err := json.Marshal(profile)
	require.NoError(t, err)
	require.NotContains(t, string(data), `"host"`)
	require.NotContains(t, string(data), `"transport"`)
}
