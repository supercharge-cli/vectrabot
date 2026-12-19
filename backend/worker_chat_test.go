package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The whole point of the split: while a workspace job runs, Vectra must still
// answer chat. The job holds no turn, so a message sent during it is answered
// immediately instead of waiting for the job to finish.
func TestChatIsAnsweredWhileAWorkspaceJobRuns(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*"A workspace job is active"*) touch "$STATUS_FILE"; printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"Still there?"*) test -f "$STATUS_FILE" || exit 1; touch "$RELEASE_FILE"; sleep 0.25; printf '%s\n' '{"id":"chat","result":{"text":"Still here."}}' ;;
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"Tool updates"*) printf '%s\n' '{"id":"chat","result":{"text":"Job finished."}}' ;;
  *"Hold the job."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *"Build it."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"Four."}}' ;;
esac
`
	script = strings.ReplaceAll(script, "$STATUS_FILE", filepath.Join(dir, "status"))
	script = strings.ReplaceAll(script, "$RELEASE_FILE", filepath.Join(dir, "ws", ".vectra-release-job"))
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	e := newBotTestEnv(t)
	if err := os.Symlink(e.root, filepath.Join(dir, "ws")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "0")
	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	path := "/api/bots/" + bot["id"].(string) + "/messages"

	e.do("POST", path, `{"text":"Hold the job."}`)
	e.waitFor("acknowledged", textContains("report back here when the workspace job finishes"))

	// The job is still running. A plain question must be answered anyway.
	e.do("POST", path, `{"text":"what is 2+2"}`)
	e.waitFor("answered during the job", textContains("Four."))

	// Finish the worker while a follow-up owns the model. Both replies must arrive.
	e.do("POST", path, `{"text":"Still there?"}`)
	e.waitFor("overlapping answer", textContains("Still here."))
	e.waitFor("job result", textContains("Job finished."))
}

// messageCount reads how many messages the thread holds.
func messageCount(e *botTestEnv, tid string) int {
	_, body := e.do("GET", "/api/threads/"+tid+"/messages?limit=200", "")
	list, _ := body["messages"].([]any)
	return len(list)
}

// A bot that is not Chief must dispatch and run a Supercharge worker on its
// own process. The worker reports the bot id it was started with.
func TestNonChiefBotRunsSuperchargeWorker(t *testing.T) {
	e := newBotTestEnv(t)
	code, created := e.do("POST", "/api/bots", `{"name":"Scout","instructions":"Do the workspace work yourself."}`)
	if code != 200 {
		t.Fatalf("create scout: %d %v", code, created)
	}
	bot := created["bot"].(map[string]any)
	if bot["main"] == true {
		t.Fatal("scout was marked as the main bot")
	}
	id := bot["id"].(string)
	e.do("POST", "/api/bots/"+id+"/messages", `{"text":"/work which-bot"}`)
	e.waitFor("worker identity", func(f map[string]any) bool {
		m := messageFrame(f)
		if m == nil || m["kind"] != "text" {
			return false
		}
		text, _ := m["text"].(string)
		return strings.Contains(text, "worker="+id)
	})
}

// The chat marker, not only /work, must start a Supercharge worker for a bot
// that is not Chief.
func TestNonChiefBotDispatchesSuperchargeFromChat(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *worker=*) printf '%s\n' '{"id":"chat","result":{"text":"Scout did the work."}}' ;;
  *"which-bot"*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"Noted."}}' ;;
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
	code, created := e.do("POST", "/api/bots", `{"name":"Scout","instructions":"Do the workspace work yourself."}`)
	if code != 200 {
		t.Fatalf("create scout: %d %v", code, created)
	}
	bot := created["bot"].(map[string]any)
	if bot["main"] == true {
		t.Fatal("scout was marked as the main bot")
	}
	e.do("POST", "/api/bots/"+bot["id"].(string)+"/messages", `{"text":"which-bot"}`)
	e.waitFor("acknowledged", textContains("report back here when the workspace job finishes"))
	e.waitFor("worker ran", textContains("Scout did the work."))
}

// A second job must not start on top of a running one.
func TestSecondJobIsRefusedWhileOneRuns(t *testing.T) {
	e := newBotTestEnv(t)
	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	id, tid := bot["id"].(string), bot["threadId"].(string)
	e.do("POST", "/api/bots/"+id+"/messages", `{"text":"/work first"}`)
	e.waitFor("first job acknowledged", textContains("report back here"))
	before := messageCount(e, tid)
	e.do("POST", "/api/bots/"+id+"/messages", `{"text":"/work second"}`)
	if after := messageCount(e, tid); after > before+2 {
		t.Fatalf("a second job started while one ran (%d -> %d messages)", before, after)
	}
	e.do("POST", "/api/bots/"+id+"/interrupt", `{}`)
}
