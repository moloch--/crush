package agent

import "github.com/charmbracelet/crush/internal/execution"

// executionEnvironment supplies local dependencies for coordinators built
// directly in tests as well as the environment injected by an app.
func (c *coordinator) executionEnvironment() execution.Environment {
	if c.environment == nil {
		return execution.NewLocal()
	}
	return c.environment
}
