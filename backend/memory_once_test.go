package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// memoryBridge records every profile.set system prompt it receives.
func memoryBridge(t *testing.T, dir string) (bridge, log string) {
	t.Helper()
	bridge = filepath.Join(dir, "bridge")
	log = filepath.Join(dir, "profiles.log")
	script := "#!/bin/sh\nread -r frame\ncase \"$frame\" in\n  *profile.set*) printf '%s\\n' \"$frame\" >> " + log + "; printf '%s\\n' '{\"id\":\"chat\",\"result\":{\"saved\":true}}' ;;\n  *) printf '%s\\n' '{\"id\":\"chat\",\"result\":{\"text\":\"Noted.\"}}' ;;\nesac\n"
	if err := os.WriteFile(bridge, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bridge, log
}

// The memory brief belongs in the chat system prompt exactly once.
func TestMemoryBriefAppearsOnceInTheChatPrompt(t *testing.T) {
	dir := t.TempDir()
	bridge, log := memoryBridge(t, dir)
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	e := newBotTestEnv(t)
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "0")
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", filepath.Join(dir, "token"))
	correction := "Always answer in metric units."
	tok, err := ensureToolToken()
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/bots/tool?remember="+url.QueryEscape(correction), nil)
	req.Header.Set("X-Vectrabot-Tool", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	e.do("POST", "/api/bots/"+bot["id"].(string)+"/messages", `{"text":"hello there"}`)
	e.waitFor("chat reply", textContains("Noted."))

	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	prompt := string(raw)
	if n := strings.Count(prompt, correction); n != 1 {
		t.Fatalf("correction appears %d times in the prompt, want 1:\n%s", n, prompt)
	}
	if n := strings.Count(prompt, "vectra-bot remember"); n != 1 {
		t.Fatalf("memory instructions appear %d times in the prompt, want 1", n)
	}
}
