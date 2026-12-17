package main

import (
	"os"
	"path/filepath"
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
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"Tool updates"*) printf '%s\n' '{"id":"chat","result":{"text":"Job finished."}}' ;;
  *"Hold the job."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *"Build it."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"Four."}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	e := newBotTestEnv(t)
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "0")
	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	path := "/api/bots/" + bot["id"].(string) + "/messages"

	e.do("POST", path, `{"text":"Hold the job."}`)
	e.waitFor("acknowledged", textContains("report back here when the workspace job finishes"))

	// The job is still running. A plain question must be answered anyway.
	e.do("POST", path, `{"text":"what is 2+2"}`)
	e.waitFor("answered during the job", textContains("Four."))

	// Only now let the job finish, and check it reports on its own lane.
	if err := os.WriteFile(filepath.Join(e.root, ".vectra-release-job"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.waitFor("job result", textContains("Job finished."))
}

// messageCount reads how many messages the thread holds.
func messageCount(e *botTestEnv, tid string) int {
	_, body := e.do("GET", "/api/threads/"+tid+"/messages?limit=200", "")
	list, _ := body["messages"].([]any)
	return len(list)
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
