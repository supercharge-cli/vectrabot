package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func heldJobEnv(t *testing.T) (*botTestEnv, string, string) {
	t.Helper()
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s
' '{"id":"chat","result":{"saved":true}}' ;;
  *"Tool updates"*) printf '%s
' '{"id":"chat","result":{"text":"Job finished."}}' ;;
  *"Hold the job."*) printf '%s
' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *"slow chat"*) sleep 30; printf '%s
' '{"id":"chat","result":{"text":"Too late."}}' ;;
  *) printf '%s
' '{"id":"chat","result":{"text":"Four."}}' ;;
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
	id := bot["id"].(string)
	path := "/api/bots/" + id + "/messages"
	e.do("POST", path, `{"text":"Hold the job."}`)
	e.waitFor("acknowledged", textContains("report back here when the workspace job finishes"))
	return e, id, path
}

func jobRunning(e *botTestEnv, tid string) bool {
	_, s := e.do("GET", "/api/threads/"+tid+"/session", "")
	_, ok := s["job"]
	return ok
}

// Stop while a chat reply is in flight ends that reply and leaves the
// background job running. A later Stop with no chat in flight stops the job.
func TestInterruptDuringChatLeavesTheWorkspaceJobRunning(t *testing.T) {
	e, id, path := heldJobEnv(t)
	_, body := e.do("GET", "/api/bots", "")
	tid := body["bots"].([]any)[0].(map[string]any)["threadId"].(string)

	e.do("POST", path, `{"text":"slow chat"}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, s := e.do("GET", "/api/threads/"+tid+"/session", "")
		if s["busy"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("chat turn never became busy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // let the chat engine start answering
	e.do("POST", "/api/bots/"+id+"/interrupt", `{}`)
	e.waitFor("chat stopped", func(f map[string]any) bool {
		return f["kind"] == "turn" && f["busy"] == false
	})
	if !jobRunning(e, tid) {
		t.Fatal("stopping the chat reply also stopped the workspace job")
	}

	// Chat still works afterwards.
	e.do("POST", path, `{"text":"what is 2+2"}`)
	e.waitFor("answered after stop", textContains("Four."))
	if !jobRunning(e, tid) {
		t.Fatal("the workspace job stopped while chat continued")
	}

	// Nothing is answering now, so Stop is the explicit stop for the job.
	e.do("POST", "/api/bots/"+id+"/interrupt", `{}`)
	e.waitFor("job stopped", textContains("workspace job was"))
	if jobRunning(e, tid) {
		t.Fatal("explicit stop did not stop the job")
	}
}
