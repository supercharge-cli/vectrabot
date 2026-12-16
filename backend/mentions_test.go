package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPeerConsultation(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
 *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
 *peer_*) printf '%s\n' '{"id":"chat","result":{"text":"Use the green build."}}' ;;
 *"ask automatically"*) if test ! -e asked; then touch asked; printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_ASK_PEER reviewer Which build?"}}';else printf '%s\n' '{"id":"chat","result":{"text":"I heard back."}}';fi ;;
 *) printf '%s\n' '{"id":"chat","result":{"text":"I heard back."}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "state"))
	e := newBotTestEnv(t)
	_, body := e.do("GET", "/api/bots", "")
	b := body["bots"].([]any)[0].(map[string]any)
	e.do("POST", "/api/bots", `{"id":"reviewer","name":"Code Review","instructions":"private-profile"}`)
	_, list := e.do("GET", "/api/mentions", "")
	if strings.Contains(fmt.Sprint(list), "private-profile") || !strings.Contains(fmt.Sprint(list), "@Code Review") || strings.Contains(fmt.Sprint(list), "@{") {
		t.Fatal("wrong public mention data")
	}
	// A bare @Name tag, the older @{Name} form, and the model's own auto-ask all resolve.
	for _, question := range []string{"Ask @Code Review about this", "ask @{Code Review} about it", "ask automatically"} {
		e.do("POST", "/api/bots/"+b["id"].(string)+"/messages", fmt.Sprintf(`{"text":%q}`, question))
		e.waitFor("peer advice", textContains("Use the green build."))
		e.waitFor("owner synthesis", textContains("I heard back."))
		e.waitFor("done", turnDone)
	}
	_, page := e.do("GET", "/api/threads/"+b["threadId"].(string)+"/messages", "")
	if strings.Count(fmt.Sprint(page["messages"]), "kind:consultation") != 3 {
		t.Fatal("missing saved exchange")
	}
}
