package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupervisedRedirectAndReconnect(t *testing.T) {
	for _, instruction := range []string{"/steer blue", "blue"} {
		t.Run(instruction, func(t *testing.T) { verifyRedirect(t, instruction) })
	}
}
func verifyRedirect(t *testing.T, instruction string) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
 *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
 *progress_*secret*) exit 3 ;;
 *progress_*"Terminal command"*"failed"*) printf '%s\n' '{"id":"chat","result":{"text":"A command failed. The job is still running."}}' ;;
 *"Changed direction to blue"*) printf '%s\n' '{"id":"chat","result":{"text":"Completed in blue."}}' ;;
 *blue*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_REDIRECT"}}' ;;
 *) printf '%s\n' '{"id":"chat","result":{"text":"Ordinary reply."}}' ;;
esac
`
	if err := os.WriteFile(bridge, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_RUST_NORMAL_CHAT", "1")
	t.Setenv("VECTRABOT_RUST_CHAT_BIN", bridge)
	t.Setenv("VECTRABOT_RUST_CHAT_DB", filepath.Join(dir, "chat.db"))
	e := newBotTestEnv(t)
	_, body := e.do("GET", "/api/bots", "")
	bot := body["bots"].([]any)[0].(map[string]any)
	path := "/api/bots/" + bot["id"].(string) + "/messages"
	tid := bot["threadId"].(string)
	post := func(body string) {
		t.Helper()
		if code, result := e.do("POST", path, body); code != 200 {
			t.Fatalf("%d %v", code, result)
		}
	}
	if code, _ := e.do("POST", path, `{"text":"/steer early"}`); code == 200 {
		t.Fatal("idle redirect accepted")
	}
	post(`{"text":"/work Observe this job."}`)
	e.waitFor("automatic progress", textContains("A command failed."))
	post(`{"text":"what is 2+2?"}`)
	e.waitFor("normal follow-up", textContains("Ordinary reply."))
	post(`{"text":"/steer miss"}`)
	e.waitFor("missed redirect", textContains("missed this instruction"))
	for i := 0; i < 2; i++ {
		post(`{"text":"` + instruction + `","clientId":"unique-redirect"}`)
	}
	e.waitFor("active receipt", textContains("received your new instruction"))
	if err := os.WriteFile(filepath.Join(e.root, ".vectra-release-job"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	e.waitFor("redirected result", textContains("Completed in blue."))
	e.waitFor("idle", func(f map[string]any) bool { s, ok := f["session"].(map[string]any); return ok && s["job"] == nil })
	store := openBotStore(e.root, nil)
	var history string
	count := 0
	for _, m := range store.messagesLocked(tid) {
		if m.ClientID == "unique-redirect" {
			count++
		}
		history += strings.Join(m.JobLog, "\n")
	}
	if count != 1 || strings.Count(history, "Job started") != 1 || !strings.Contains(history, "Job finished") || !strings.Contains(history, "Terminal command — failed") || strings.Contains(history, "secret") {
		t.Fatalf("count %d, history %q", count, history)
	}
}

func TestDesktopRequiresFreshAnswer(t *testing.T) {
	q := "Desktop handoff: Check this page"
	questions := []questionItem{{Question: q}}
	m := &message{Request: &requestCard{Type: "question", State: "answered", Questions: questions, Answer: map[string]any{"outcome": "accepted", "answers": map[string][]string{q: {"Done"}}}}}
	if savedQuestionAnswers([]*message{m}, questions) != nil {
		t.Fatal("replayed desktop interaction")
	}
}
