package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The chat bridge needs a Supercharge build that exposes the model-only chat
// bridge; PATH can point at an older one, which failed every chat turn with an
// opaque "did not return a reply" error.
func TestSuperchargeBinaryHonoursOverride(t *testing.T) {
	t.Setenv("VECTRABOT_SUPERCHARGE_BIN", "/custom/cli")
	if got := superchargeBinary(); got != "/custom/cli" {
		t.Fatalf("superchargeBinary() = %q, want the override", got)
	}
}

func TestSuperchargeBinaryPrefersBundledCLI(t *testing.T) {
	t.Setenv("VECTRABOT_SUPERCHARGE_BIN", "")
	const bundled = "/opt/vectra-cli/supercharge"
	if _, err := os.Stat(bundled); err != nil {
		t.Skip("bundled CLI is not installed on this machine")
	}
	if got := superchargeBinary(); got != bundled {
		t.Fatalf("superchargeBinary() = %q, want %q", got, bundled)
	}
}

func TestSuperchargeBinaryFallsBackToPath(t *testing.T) {
	t.Setenv("VECTRABOT_SUPERCHARGE_BIN", "")
	if _, err := os.Stat("/opt/vectra-cli/supercharge"); err == nil {
		t.Skip("bundled CLI exists here, so the fallback cannot be reached")
	}
	if got := superchargeBinary(); got != filepath.Clean("supercharge") {
		t.Fatalf("superchargeBinary() = %q, want the bare name", got)
	}
}
