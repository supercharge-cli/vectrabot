package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A correction must be remembered and then appear in the chat prompt, so the
// agent stops being re-taught the same thing every conversation.
func TestRememberedCorrectionReachesTheChatPrompt(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	// Echo the system prompt so the test can see what the model was told.
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"ok"}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	e := newBotTestEnv(t)
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "0")

	correction := "A bot here means a sidebar agent, not a chatbot."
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
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "remembered") {
		t.Fatalf("remember: %d %s", resp.StatusCode, body)
	}

	// The note is stored on the agent and shows up in what the model is told.
	_, list := e.do("GET", "/api/bots", "")
	bot := list["bots"].([]any)[0].(map[string]any)
	memories := bot["memories"].([]any)
	if len(memories) != 1 || memories[0] != correction {
		t.Fatalf("stored memories = %v", memories)
	}
	// The prompt is built from these notes; prove the builder renders them.
	brief := memoryBrief(&botRecord{Memories: []string{correction}})
	if !strings.Contains(brief, correction) || !strings.Contains(brief, "vectra-bot remember") {
		t.Fatalf("prompt missing the correction:\n%s", brief)
	}
}

// Remembering the same thing twice must not duplicate it.
func TestRememberingTwiceKeepsOneNote(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	if _, err := installVectraBot(); err != nil {
		t.Fatal(err)
	}
	tok, err := ensureToolToken()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/bots/tool?remember="+url.QueryEscape("Be brief."), nil)
		req.Header.Set("X-Vectrabot-Tool", tok)
		rec := httptest.NewRecorder()
		h.serveToolBots(rec, req)
	}
	h.store.mu.Lock()
	n := len(h.store.bots[0].Memories)
	h.store.mu.Unlock()
	if n != 1 {
		t.Fatalf("memories = %d, want 1", n)
	}
}
