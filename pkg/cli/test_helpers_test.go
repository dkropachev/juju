package cli

import "testing"

// testConfig returns a Config with a temp SessionDir isolated to the given test.
// The temp directory is automatically cleaned up when the test finishes.
func testConfig(t *testing.T) Config {
	t.Helper()
	cfg := DefaultConfig()
	cfg.APIKey = "test-key"
	cfg.SessionDir = t.TempDir()
	return cfg
}
