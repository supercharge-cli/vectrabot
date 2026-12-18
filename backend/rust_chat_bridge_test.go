package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustChatBridgeAuthAndContract(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "test-chat")
	script := `#!/bin/sh
 [ "$1" = "serve" ] && [ -n "$VECTRA_CHAT_DB" ] || exit 9
 [ -z "$VECTRABOT_SESSION" ] && [ -z "$VECTRABOT_CLOUD_TOKEN" ] || exit 10
 IFS= read -r frame
	case "$frame" in *'"method":"chat.send"'*'"thread":"abc"'*'"model":"provider/model"'*)
   printf '%s\n' '{"id":"chat","result":{"text":"quiet reply"}}' ;;
 *) exit 8 ;;
 esac
 `
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_SESSION", "must-not-reach-child")
	t.Setenv("VECTRABOT_CLOUD_TOKEN", "must-not-reach-child")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bin)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(root, "rust.sqlite"))
	host := newServer(testTokens(), root)
	for token, expected := range map[string]int{"": http.StatusUnauthorized, "secret": http.StatusOK} {
		r := httptest.NewRequest(http.MethodGet, "/v1/chat/experimental", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		host.ServeHTTP(w, r)
		if w.Code != expected || (expected == http.StatusOK && !strings.Contains(w.Body.String(), `"enabled":true`)) {
			t.Fatalf("capability response: got %d, expected %d", w.Code, expected)
		}
	}
	cases := []struct {
		token  string
		body   string
		status int
	}{
		{"", `{"agent":"default","thread":"abc","message":"Hello"}`, http.StatusUnauthorized},
		{"secret", `{"agent":"default","thread":"../abc","message":"Hello"}`, http.StatusBadRequest},
		{"secret", `{"agent":"default","thread":"abc","message":"Hello","method":"job.run"}`, http.StatusBadRequest},
		{"secret", `{"agent":"default","thread":"abc","message":"Hello"} {}`, http.StatusBadRequest},
		{"secret", `{"agent":"default","thread":"wrong","message":"Hello"}`, http.StatusBadGateway},
		{"secret", `{"agent":"default","thread":"abc","message":"Hello","model":"provider/model"}`, http.StatusOK},
	}
	for i, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/experimental", strings.NewReader(c.body))
		r.Header.Set("Authorization", "Bearer "+c.token)
		w := httptest.NewRecorder()
		host.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Fatalf("case %d: status %d, want %d (%s)", i, w.Code, c.status, w.Body.String())
		}
		if c.status == http.StatusOK && (!strings.Contains(w.Body.String(), "quiet reply") || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("bad reply %s", w.Body.String())
		}
	}
}

func TestRustChatBridgeDisabledAndLimits(t *testing.T) {
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", "")
	t.Setenv("VECTRABOT_RUST_CHAT_DB", "")
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/experimental", nil)
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	newServer(testTokens(), t.TempDir()).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled route: got %d", w.Code)
	}
	b := rustChatBridge{running: make(map[[2]string]string)}
	a := rustChatInput{Agent: "a", Thread: "a", Bot: "bot-a"}
	d := rustChatInput{Agent: "b", Thread: "a", Bot: "bot-b"}
	first, ok := b.reserve(a)
	if !ok {
		t.Fatal("first chat rejected")
	}
	if _, ok := b.reserve(a); ok {
		t.Fatal("same chat admitted twice")
	}
	second, ok := b.reserve(d)
	if !ok {
		t.Fatal("different chat rejected")
	}
	third, ok := b.reserve(rustChatInput{Agent: "c", Thread: "third", Bot: "bot-c"})
	if !ok {
		t.Fatal("third bot rejected")
	}
	again, ok := b.reserve(rustChatInput{Agent: "a2", Thread: "a2", Bot: "bot-a"})
	if !ok {
		t.Fatal("second turn for the same bot rejected")
	}
	if _, ok := b.reserve(rustChatInput{Agent: "a3", Thread: "a3", Bot: "bot-a"}); ok {
		t.Fatal("per-bot cap exceeded")
	}
	again()
	third()
	var extra []func()
	for i := 0; i < rustChatMaxGlobal-2; i++ {
		id := string(rune('a' + i))
		rel, ok := b.reserve(rustChatInput{Agent: "g" + id, Thread: "g" + id, Bot: "bot-" + id})
		if !ok {
			t.Fatalf("global slot %d rejected", i)
		}
		extra = append(extra, rel)
	}
	if _, ok := b.reserve(rustChatInput{Agent: "overflow", Thread: "overflow", Bot: "overflow"}); ok {
		t.Fatal("global cap exceeded")
	}
	for _, rel := range extra {
		rel()
	}
	first()
	if release, ok := b.reserve(a); !ok {
		t.Fatal("slot not released")
	} else {
		release()
	}
	second()
}

// Optional cross-repo integration: Go handler -> actual Rust client -> fixture
// Supercharge. It proves profile policy and history survive fresh child processes.
func TestRustChatActualClient(t *testing.T) {
	bin := os.Getenv("VECTRABOT_TEST_RUST_CHAT_BIN")
	if !filepath.IsAbs(bin) {
		t.Skip("set VECTRABOT_TEST_RUST_CHAT_BIN to the built Rust client")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	mock := filepath.Join(root, "supercharge-fixture")
	db := filepath.Join(root, "rust.sqlite")
	system := filepath.Join(root, "system.txt")
	script := `#!/usr/bin/env python3
import json, sys
for line in sys.stdin:
    request = json.loads(line)
    method = request.get("method")
    if method == "initialize":
        result = {"protocolVersion": 1, "_meta": {"vectraChatModelOnlyVersion": 1}}
    elif method == "_vectra/chat/complete":
        messages = request["params"]["messages"]
        assert messages[0] == {"role": "system", "content": "Local profile policy."}
        assert messages[-1]["role"] == "user"
        result = {"text": "users: " + ", ".join(m["content"] for m in messages if m["role"] == "user")}
    else:
        assert "id" not in request
        continue
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
`
	for path, data := range map[string]string{mock: script, system: "Local profile policy."} {
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bin)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", db)
	t.Setenv("VECTRA_SUPERCHARGE_BIN", mock)
	t.Setenv("VECTRA_CHAT_DB", db)
	cmd := exec.Command(bin, "profile", "test-agent", system)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("prepare Rust profile: %v: %s", err, output)
	}
	host := newServer(testTokens(), root)
	for _, c := range []struct{ thread, message, expected string }{
		{"alpha", "first", "users: first"},
		{"alpha", "second", "users: first, second"},
		{"beta", "isolated", "users: isolated"},
	} {
		body, _ := json.Marshal(rustChatInput{Agent: "test-agent", Thread: c.thread, Message: c.message})
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/experimental", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		host.ServeHTTP(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), c.expected) {
			t.Fatalf("thread %s: status %d, body %s", c.thread, w.Code, w.Body)
		}
	}
}

// Runs only when explicitly requested. Uses the already-selected provider on
// the local machine, an isolated chat database, and one small model request.
func TestRustChatLiveProviderSmoke(t *testing.T) {
	if os.Getenv("VECTRABOT_RUN_LIVE_RUST_CHAT_SMOKE") != "1" {
		t.Skip("explicit live smoke only")
	}
	client := os.Getenv("VECTRABOT_TEST_RUST_CHAT_BIN")
	provider := os.Getenv("VECTRA_SUPERCHARGE_BIN")
	if !filepath.IsAbs(client) || !filepath.IsAbs(provider) {
		t.Fatal("absolute client and provider binary paths required")
	}
	root := t.TempDir()
	db := filepath.Join(root, "rust.sqlite")
	system := filepath.Join(root, "system.txt")
	if err := os.WriteFile(system, []byte("For this integration test, reply with exactly SYSTEM-PROMPT-OK and nothing else."), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", client)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", db)
	t.Setenv("VECTRA_CHAT_DB", db)
	if output, err := exec.Command(client, "profile", "smoke", system).CombinedOutput(); err != nil {
		t.Fatalf("prepare smoke profile: %v: %s", err, output)
	}
	host := newServer(testTokens(), root)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/experimental", strings.NewReader(`{"agent":"smoke","thread":"one","message":"Give the reply specified in the system message."}`))
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	host.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("authenticated live smoke returned HTTP %d", w.Code)
	}
	var reply struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || strings.TrimSpace(reply.Text) != "SYSTEM-PROMPT-OK" {
		t.Fatal("the live provider replied, but did not follow the exact system instruction")
	}
}
