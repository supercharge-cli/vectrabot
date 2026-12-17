package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// vectra-bot remember must save the note on the agent that ran it, not on the
// main agent.
func TestVectraBotRememberSavesOnTheCallingBot(t *testing.T) {
	e := newBotTestEnv(t)
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", filepath.Join(dir, "token"))
	path, err := installVectraBot()
	if err != nil {
		t.Fatal(err)
	}
	code, made := e.do("POST", "/api/bots", `{"name":"Reviewer","instructions":"Review changes"}`)
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, made)
	}
	reviewer := made["bot"].(map[string]any)["id"].(string)

	srv := e.srv
	script, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dir, "vectra-bot")
	if err := os.WriteFile(local, []byte(strings.ReplaceAll(string(script), "http://127.0.0.1:8790/v1/bots/tool", srv.URL+"/v1/bots/tool")), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(local, "remember", "Prefer table driven tests.")
	cmd.Env = append(os.Environ(), "VECTRABOT_BOT_ID="+reviewer)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "Reviewer") {
		t.Fatalf("remember: %v %s", err, out)
	}

	_, list := e.do("GET", "/api/bots", "")
	seen := false
	for _, raw := range list["bots"].([]any) {
		b := raw.(map[string]any)
		memories, _ := b["memories"].([]any)
		if b["id"] == reviewer {
			seen = true
			if len(memories) != 1 || memories[0] != "Prefer table driven tests." {
				t.Fatalf("reviewer memories = %v", memories)
			}
		} else if b["main"] == true && len(memories) != 0 {
			t.Fatalf("note landed on the main bot: %v", memories)
		}
	}
	if !seen {
		t.Fatal("reviewer missing from bot list")
	}
}
