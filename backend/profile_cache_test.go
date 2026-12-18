package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Counts how many processes the bridge launches so a cached profile can be
// shown to halve the per-turn cost.
func TestUnchangedProfileSkipsTheSecondSpawn(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "spawns")
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
echo "$frame" >> ` + log + `
case "$frame" in
 *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
 *) printf '%s\n' '{"id":"chat","result":{"text":"hello"}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	b := &rustChatBridge{bin: bridge, db: filepath.Join(dir, "db"), root: dir, running: map[[2]string]string{}, profiles: map[string]string{}}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := b.ensureProfile(ctx, "a", "You are A.", nil); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(log)
	if got := strings.Count(string(data), "profile.set"); got != 1 {
		t.Fatalf("unchanged profile spawned %d times, want 1", got)
	}
	if err := b.ensureProfile(ctx, "a", "You are A, changed.", nil); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(log)
	if got := strings.Count(string(data), "profile.set"); got != 2 {
		t.Fatalf("changed profile spawned %d times, want 2", got)
	}
	b.forgetProfile("a")
	if err := b.ensureProfile(ctx, "a", "You are A, changed.", nil); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(log)
	if got := strings.Count(string(data), "profile.set"); got != 3 {
		t.Fatalf("forgotten profile spawned %d times, want 3", got)
	}
}
