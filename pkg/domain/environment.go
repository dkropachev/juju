package domain

import "os"

// Environment holds runtime configuration for the application.
type Environment struct {
	// OS is the operating system name.
	OS string `json:"os"`
	// CWD is the current working directory.
	CWD string `json:"cwd"`
	// Shell is the default shell path.
	Shell string `json:"shell"`
	// HomeDir is the user's home directory.
	HomeDir string `json:"home_dir"`
	// RetryConfig contains retry configuration.
	RetryConfig RetryConfig `json:"retry_config"`
}

// RetryConfig configures retry behavior for API calls.
type RetryConfig struct {
	MaxRetryAttempts int     `json:"max_retry_attempts"`
	MinDelayMs       int     `json:"min_delay_ms"`
	BackoffFactor    float64 `json:"backoff_factor"`
}

// DefaultRetryConfig returns a sensible default retry configuration.
// When GOFORGE_FAST_RETRY=1 is set, uses minimal delays for testing.
func DefaultRetryConfig() RetryConfig {
	if os.Getenv("GOFORGE_FAST_RETRY") == "1" {
		return RetryConfig{
			MaxRetryAttempts: 3,
			MinDelayMs:       10,
			BackoffFactor:    1.0,
		}
	}
	return RetryConfig{
		MaxRetryAttempts: 3,
		MinDelayMs:       1000,
		BackoffFactor:    2.0,
	}
}
