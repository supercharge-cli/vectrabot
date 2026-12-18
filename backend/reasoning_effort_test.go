package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReasoningEffortNeverDefaultsToNone(t *testing.T) {
	if got := validReasoningEffort("none"); got != "" {
		t.Fatalf("none accepted as %q", got)
	}
	if got := validReasoningEffort(""); got != "" {
		t.Fatalf("empty accepted as %q", got)
	}
	if got := configuredReasoningEffort(); got == "none" || got == "" {
		t.Fatalf("workspace default %q", got)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("reasoning_effort = \"none\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", path)
	if got := configuredReasoningEffort(); got != "high" {
		t.Fatalf("none in config became %q", got)
	}
	if err := os.WriteFile(path, []byte("reasoning_effort = \"medium\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configuredReasoningEffort(); got != "medium" {
		t.Fatalf("workspace effort %q", got)
	}

	mainBot := &botRecord{ID: "main", Main: true, Settings: botSettings{ReasoningEffort: "high"}}
	github := &botRecord{ID: "github", Name: "github"}
	if got := reasoningForBot(github, []*botRecord{mainBot, github}); got != "high" {
		t.Fatalf("non-chief effort %q", got)
	}
	github.Settings.ReasoningEffort = "none"
	if got := reasoningForBot(github, []*botRecord{mainBot, github}); got != "high" {
		t.Fatalf("stored none leaked as %q", got)
	}

	raw := json.RawMessage(`[{"id":"reasoning_effort","currentValue":"none"},{"id":"permission_mode","currentValue":"ask"}]`)
	effort, apply := reasoningEffortToApply(raw, reasoningForBot(github, []*botRecord{mainBot, github}))
	if !apply || effort != "high" {
		t.Fatalf("session would send %q apply=%v", effort, apply)
	}
	kept, apply := reasoningEffortToApply(json.RawMessage(`[{"id":"reasoning_effort","currentValue":"high"}]`), "medium")
	if apply || kept != "" {
		t.Fatalf("existing high overwritten: %q %v", kept, apply)
	}
}

func TestNonChiefSessionDoesNotSendReasoningNone(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "config-log")
	t.Setenv("VECTRABOT_FAKE_ACP_CONFIG_LOG", logPath)
	e := newBotTestEnv(t)
	cfg := os.Getenv("VECTRABOT_SUPERCHARGE_CONFIG")
	if err := os.WriteFile(cfg, []byte("reasoning_effort = \"none\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, created := e.do("POST", "/api/bots", `{"name":"github","instructions":"Work on the repo."}`)
	if code != 200 {
		t.Fatalf("create: %d %v", code, created)
	}
	bot := created["bot"].(map[string]any)
	if bot["main"] == true {
		t.Fatal("github was marked main")
	}
	settings, _ := bot["settings"].(map[string]any)
	if settings["reasoningEffort"] == "none" || settings["reasoningEffort"] == "" {
		t.Fatalf("new bot settings defaulted to %v", settings["reasoningEffort"])
	}
	e.do("POST", "/api/bots/"+bot["id"].(string)+"/messages", `{"text":"/work which-bot"}`)
	e.waitFor("worker identity", func(f map[string]any) bool {
		m := messageFrame(f)
		if m == nil || m["kind"] != "text" {
			return false
		}
		text, _ := m["text"].(string)
		return strings.Contains(text, "worker=")
	})
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "reasoning_effort=none") {
		t.Fatalf("session sent reasoning_effort none:\n%s", text)
	}
	if !strings.Contains(text, "reasoning_effort=high") && !strings.Contains(text, "reasoning_effort=medium") {
		t.Fatalf("session did not set a real reasoning effort:\n%s", text)
	}
}
