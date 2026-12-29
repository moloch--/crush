package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/crush/internal/home"
	"github.com/invopop/jsonschema"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// EnvironmentProfile names a local project directory. Loaded profiles use
// absolute paths anchored to the config file that declared them.
type EnvironmentProfile struct {
	WorkingDir string `json:"working_dir" jsonschema:"required,description=Local project directory. Relative paths resolve against the declaring config file's directory; a leading ~ expands to the user's home directory.,minLength=1"`
}

const environmentNamePattern = `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`

var (
	environmentName = regexp.MustCompile(environmentNamePattern)
	environmentURI  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
)

// ValidateEnvironments checks local environment names and directory values.
// Directory existence is checked when selecting a profile, so an unmounted
// or not-yet-created project does not prevent unrelated work.
func (c *Config) ValidateEnvironments() error {
	for _, name := range slices.Sorted(maps.Keys(c.Environments)) {
		if !environmentName.MatchString(name) {
			return fmt.Errorf("environment name %q must match %s", name, environmentNamePattern)
		}
		if err := validateEnvironmentDirectory(name, c.Environments[name].WorkingDir); err != nil {
			return err
		}
	}
	return nil
}

func validateEnvironmentDirectory(name, path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("environment %q: working_dir must not be blank", name)
	}
	if strings.ContainsFunc(path, unicode.IsControl) {
		return fmt.Errorf("environment %q: working_dir must not contain control characters", name)
	}
	if environmentURI.MatchString(path) {
		return fmt.Errorf("environment %q: working_dir must be a local directory, not a URI", name)
	}
	return nil
}

// anchorEnvironmentPaths resolves each explicitly declared directory before
// merging loses the config file it came from. Missing fields remain available
// for inheritance from another config file.
func anchorEnvironmentPaths(data []byte, dir string) ([]byte, error) {
	profiles := gjson.GetBytes(data, "environments")
	if !profiles.Exists() {
		return data, nil
	}
	var typedProfiles map[string]EnvironmentProfile
	if err := json.Unmarshal([]byte(profiles.Raw), &typedProfiles); err != nil {
		return nil, fmt.Errorf("invalid environment profiles: %w", err)
	}
	var pathErr error
	profiles.ForEach(func(name, profile gjson.Result) bool {
		value := profile.Get("working_dir")
		if value.Type != gjson.String {
			return true
		}
		path := value.String()
		if pathErr = validateEnvironmentDirectory(name.String(), path); pathErr != nil {
			return false
		}
		path = home.Long(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		path, pathErr = filepath.Abs(path)
		if pathErr != nil {
			return false
		}
		data, pathErr = sjson.SetBytes(data, "environments."+gjson.Escape(name.String())+".working_dir", path)
		return pathErr == nil
	})
	return data, pathErr
}

// JSONSchemaExtend constrains environment map keys to valid profile names.
func (Config) JSONSchemaExtend(schema *jsonschema.Schema) {
	if schema.Properties == nil {
		return
	}
	if environments, ok := schema.Properties.Get("environments"); ok {
		environments.PropertyNames = &jsonschema.Schema{Pattern: environmentNamePattern}
	}
}
