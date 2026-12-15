package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A fresh thread has to show the model the provider was configured with, not
// whatever the CLI falls back to.
func TestConfiguredDefaultModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	config := `[models]
default = "deepseek/deepseek-v4.1-flash-0910"

[model."deepseek/deepseek-v4.1-flash-0910"]
model = "deepseek/deepseek-v4.1-flash-0910"
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", path)
	if got := configuredDefaultModel(); got != "deepseek/deepseek-v4.1-flash-0910" {
		t.Fatalf("configuredDefaultModel() = %q", got)
	}
}

func TestConfiguredDefaultModelMissing(t *testing.T) {
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", filepath.Join(t.TempDir(), "absent.toml"))
	if got := configuredDefaultModel(); got != "" {
		t.Fatalf("configuredDefaultModel() = %q, want empty", got)
	}
}

// The default must not leak in from a later table.
func TestConfiguredDefaultModelStopsAtNextTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	config := `[model_providers.setup]
base_url = "https://example.test/v1"
default = "should-not-be-used"
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", path)
	if got := configuredDefaultModel(); got != "" {
		t.Fatalf("configuredDefaultModel() = %q, want empty", got)
	}
}
