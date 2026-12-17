package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// blockingChatBrowser holds every action until the loop's context ends, so a
// test can press Stop in the middle of a browser step.
type blockingChatBrowser struct {
	mu      sync.Mutex
	started chan struct{}
	once    sync.Once
	actions int
}

func (b *blockingChatBrowser) Do(ctx context.Context, _ browserAction) (browserResult, error) {
	b.mu.Lock()
	b.actions++
	b.mu.Unlock()
	b.once.Do(func() { close(b.started) })
	<-ctx.Done()
	return browserResult{}, ctx.Err()
}

func (b *blockingChatBrowser) Close() {}

// Stop during a chat browser step ends that chat turn and leaves a background
// workspace job running, the same as Stop during an ordinary chat reply.
func TestInterruptDuringBrowserStepStopsChatAndLeavesTheJobRunning(t *testing.T) {
	blocker := &blockingChatBrowser{started: make(chan struct{})}
	previous := openChatBrowser
	openChatBrowser = func(context.Context, string) (chatBrowser, error) { return blocker, nil }
	t.Cleanup(func() { openChatBrowser = previous })

	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"Tool updates"*) printf '%s\n' '{"id":"chat","result":{"text":"Job finished."}}' ;;
  *"Hold the job."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *"Browser step"*) printf '%s\n' '{"id":"chat","result":{"text":"Done reading."}}' ;;
  *"browse slowly"*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_BROWSER_V1 {\"action\":\"open\",\"url\":\"https://example.com\"}"}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"Four."}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	e := newBotTestEnv(t)
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "0")
	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	id, tid := bot["id"].(string), bot["threadId"].(string)
	path := "/api/bots/" + id + "/messages"

	e.do("POST", path, `{"text":"Hold the job."}`)
	e.waitFor("acknowledged", textContains("report back here when the workspace job finishes"))
	if !jobRunning(e, tid) {
		t.Fatal("the held job is not running")
	}

	e.do("POST", path, `{"text":"browse slowly"}`)
	select {
	case <-blocker.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the browser step never started")
	}
	e.do("POST", "/api/bots/"+id+"/interrupt", `{}`)
	e.waitFor("chat stopped", turnDone)
	if !jobRunning(e, tid) {
		t.Fatal("stopping a chat browser step also stopped the workspace job")
	}
	blocker.mu.Lock()
	n := blocker.actions
	blocker.mu.Unlock()
	if n != 1 {
		t.Fatalf("browser ran %d actions, want 1", n)
	}
}
