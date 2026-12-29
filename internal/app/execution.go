package app

import "github.com/charmbracelet/crush/internal/execution"

// Option configures dependencies used when constructing an App.
type Option func(*options)

type options struct {
	environment execution.Environment
}

// WithEnvironment supplies the workspace's execution dependencies. Omitting
// it, or supplying nil, retains the existing local execution behavior.
func WithEnvironment(environment execution.Environment) Option {
	return func(opts *options) {
		if environment != nil {
			opts.environment = environment
		}
	}
}

func executionEnvironment(opts []Option) execution.Environment {
	o := options{environment: execution.NewLocal()}
	for _, opt := range opts {
		opt(&o)
	}
	return o.environment
}

// ExecutionEnvironment returns the workspace's execution dependencies. The
// local fallback also supports minimal App values constructed by tests.
func (app *App) ExecutionEnvironment() execution.Environment {
	if app == nil || app.environment == nil {
		return execution.NewLocal()
	}
	return app.environment
}
