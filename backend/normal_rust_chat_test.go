package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerConversationIncludesEarlierUserAndBotTurns(t *testing.T) {
	history := workerConversationContext([]*message{
		{Role: "user", Kind: "text", Text: "Use Next.js and port 3000."},
		{Role: "bot", Kind: "text", Text: "The page title will be Chief."},
		{Role: "bot", Kind: "thought", Text: "private reasoning"},
		{Role: "user", Kind: "text", Text: "Build it."},
	})
	for _, expected := range []string{"Use Next.js and port 3000.", "The page title will be Chief.", "Build it."} {
		if !strings.Contains(history, expected) {
			t.Errorf("worker context missing %q", expected)
		}
	}
	if strings.Contains(history, "private reasoning") {
		t.Fatal("worker context contains a thought event")
	}
}

func TestNativeChatAutomaticallyDispatchesWithHistory(t *testing.T) {
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge")
	script := `#!/bin/sh
read -r frame
case "$frame" in
  *profile.set*) printf '%s\n' '{"id":"chat","result":{"saved":true}}' ;;
  *"Build it."*) printf '%s\n' '{"id":"chat","result":{"text":"VECTRA_DISPATCH_SUPERCHARGE_V1"}}' ;;
  *) printf '%s\n' '{"id":"chat","result":{"text":"I will use the title Chief."}}' ;;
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
	e.do("POST", path, `{"text":"Use Next.js and port 3000."}`)
	e.waitFor("Vectra reply", textContains("I will use the title Chief."))
	e.waitFor("chat ends", turnDone)
	e.do("POST", path, `{"text":"Build it."}`)
	e.waitFor("handoff", textContains("Handing this task to Supercharge."))
	e.waitFor("ACP verifies prior conversation", textContains("Worker received the full conversation"))
	e.waitFor("worker ends", turnDone)
}

func TestWorkerConversationBoundsLongHistory(t *testing.T) {
	var messages []*message
	for i := 0; i < 100; i++ {
		messages = append(messages, &message{Role: "bot", Kind: "text", Text: strings.Repeat("界", 3000)})
	}
	messages = append(messages, &message{Role: "user", Kind: "text", Text: "Keep this requirement."})
	context := workerConversationContext(messages)
	if len(context) > workerConversationMaxBytes+256 || !strings.Contains(context, "Keep this requirement.") ||
		!strings.Contains(context, "Older messages were omitted") || strings.Contains(context, "�") {
		t.Fatalf("unexpected bounded context (%d bytes)", len(context))
	}
}

func TestSavedQuestionAnswersOnlyReusesAnExactCompletedQuestionnaire(t *testing.T) {
	question := questionItem{Question: "Which color?", Options: []questionOption{{Label: "Blue"}}}
	card := &requestCard{
		Type: "question", State: "answered", Questions: []questionItem{question},
		Answer: map[string]any{"answers": map[string][]string{"Which color?": {"Blue"}}},
	}
	messages := []*message{{Role: "bot", Kind: "request", Request: card}}
	if got := savedQuestionAnswers(messages, []questionItem{question}); len(got[question.Question]) != 1 || got[question.Question][0] != "Blue" {
		t.Fatalf("previous answer was not recalled: %v", got)
	}
	changed := question
	changed.Options = []questionOption{{Label: "Red"}}
	if got := savedQuestionAnswers(messages, []questionItem{changed}); got != nil {
		t.Fatalf("changed options require user input: %v", got)
	}
	card.State = "cancelled"
	if got := savedQuestionAnswers(messages, []questionItem{question}); got != nil {
		t.Fatalf("cancelled questions require user input: %v", got)
	}
}
