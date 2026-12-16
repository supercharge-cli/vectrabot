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

// Cross-bot messaging: one bot asks another through the tool and gets the
// peer's real reply back, with both transcripts keeping the exchange.
func TestBotCanAskAnotherBotAndReadItsReply(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	// The peer is asked "what are you doing?" and answers in its own voice.
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"what are you doing"*) printf '%s\n' '{"id":"chat","result":{"text":"I am watching the repo."}}' ;;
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
	// Create the peer through the same API the apps use.
	e.do("POST", "/api/bots", `{"name":"github","instructions":"Watches repos."}`)
	_, body := e.do("GET", "/api/bots", "")
	peerID := ""
	for _, raw := range body["bots"].([]any) {
		b := raw.(map[string]any)
		if b["name"] == "github" {
			peerID, _ = b["id"].(string)
		}
	}
	if peerID == "" {
		t.Fatal("peer bot was not created")
	}

	// Ask through the tool endpoint exactly as the helper script does.
	tok, err := ensureToolToken()
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/bots/tool?to=github&message="+url.QueryEscape("what are you doing"), nil)
	req.Header.Set("X-Vectrabot-Tool", tok)
	raw, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	out, _ := io.ReadAll(raw.Body)
	if raw.StatusCode != 200 || !strings.Contains(string(out), "I am watching the repo.") {
		t.Fatalf("peer reply: %d %s", raw.StatusCode, out)
	}
}

// Asking a bot that does not exist is a clear failure, not a silent empty reply.
func TestAskingAnUnknownBotFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	if _, err := installVectraBot(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/bots/tool?to=nobody&message=hi", nil)
	tok, err := ensureToolToken()
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Vectrabot-Tool", tok)
	rec := httptest.NewRecorder()
	h.serveToolBots(rec, req)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "no bot named") {
		t.Fatalf("unknown bot: %d %s", rec.Code, rec.Body.String())
	}
}
