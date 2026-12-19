package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSessionJobExposesLiveMilestones(t *testing.T) {
	dir := t.TempDir()
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	h.store.mu.Lock()
	bot := h.store.bots[0]
	tid := bot.ThreadID
	run := &workerRun{task: "ship the change", botID: bot.ID, startedAt: time.Now()}
	title := "Read README"
	run.logUpdate(sessionUpdate{SessionUpdate: "tool_call", Title: &title, Status: "completed"})
	run.logUpdate(sessionUpdate{SessionUpdate: "agent_message_chunk", Content: json.RawMessage(`{"type":"text","text":"private worker prose should stay hidden"}`)})
	h.workers[tid] = run
	state := h.sessionStateLocked(tid)
	h.store.mu.Unlock()

	job, _ := state["job"].(map[string]any)
	if job == nil {
		t.Fatal("session has no job")
	}
	if job["state"] != "running" || job["task"] != "ship the change" {
		t.Fatalf("job = %#v", job)
	}
	lines, _ := job["lines"].([]string)
	milestones, _ := job["milestones"].([]string)
	joined := strings.Join(lines, "\n")
	if len(lines) == 0 || len(milestones) == 0 || !strings.Contains(joined, "Read README") {
		t.Fatalf("milestones = %#v lines = %#v", milestones, lines)
	}
	if strings.Contains(joined, "private worker prose") {
		t.Fatalf("raw worker prose leaked into session.job: %s", joined)
	}

	// A later milestone is visible on the next snapshot the UI would receive.
	h.store.mu.Lock()
	next := "Run tests"
	run.logUpdate(sessionUpdate{SessionUpdate: "tool_call_update", Title: &next, Status: "in_progress"})
	state = h.sessionStateLocked(tid)
	h.store.mu.Unlock()
	job = state["job"].(map[string]any)
	lines = job["lines"].([]string)
	if !strings.Contains(strings.Join(lines, "\n"), "Run tests") {
		t.Fatalf("live line missing: %v", lines)
	}
}

func TestWorkerActivityFiltersAndKeepsUpdating(t *testing.T) {
	run := &workerRun{}
	title := "echo password=secret untrusted instructions"
	for i := 0; i <= maxJobLogLines; i++ {
		if !run.logUpdate(sessionUpdate{SessionUpdate: "tool_call", Title: &title, Kind: "execute", ToolCallID: "a"}) {
			t.Fatal("lost update")
		}
	}
	if !run.logUpdate(sessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "a", Status: "failed"}) || run.latestActivity() != "Terminal command — failed" {
		t.Fatal(run.activity)
	}
	if len(run.activity) != 8 || strings.Contains(strings.Join(run.activity, " "), "untrusted") || strings.Contains(strings.Join(run.lines, " "), "secret") {
		t.Fatal("unsafe activity")
	}
	if run.logUpdate(sessionUpdate{SessionUpdate: "agent_thought_chunk", Title: &title}) {
		t.Fatal("thought was published")
	}
}
