package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// An agent must be able to ask what a running job is doing without starting
// another one, and see a bounded log tail rather than the whole transcript.
func TestJobStatusReportsProgressAndLogTail(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	if _, err := installVectraBot(); err != nil {
		t.Fatal(err)
	}
	tok, err := ensureToolToken()
	if err != nil {
		t.Fatal(err)
	}

	h.store.mu.Lock()
	bot := h.store.bots[0]
	tid := bot.ThreadID
	run := &workerRun{task: "build the site", botID: bot.ID, startedAt: time.Now()}
	for i := 0; i < 120; i++ {
		run.logf("step %d", i)
	}
	h.workers[tid] = run
	h.store.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/v1/bots/tool?job=all&lines=5", nil)
	req.Header.Set("X-Vectrabot-Tool", tok)
	rec := httptest.NewRecorder()
	h.serveToolBots(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Jobs []struct {
			State string   `json:"state"`
			Task  string   `json:"task"`
			Steps int      `json:"steps"`
			Log   []string `json:"log"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Jobs) != 1 {
		t.Fatalf("jobs: %d", len(out.Jobs))
	}
	j := out.Jobs[0]
	if j.State != "running" || j.Task != "build the site" || j.Steps != 120 {
		t.Fatalf("status = %+v", j)
	}
	if len(j.Log) != 5 || !strings.Contains(j.Log[4], "step 119") {
		t.Fatalf("log tail = %v", j.Log)
	}
}

// A job that ends without a report must be reported as failed or abandoned,
// never as a quiet finish; a cancel is its own state.
func TestWorkerTerminationStatesAreDistinct(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		stopReason string
		want       string
	}{
		{"clean", nil, "end_turn", "finished"},
		{"failed", errNotFound, "", "failed"},
		{"cancelled-by-stop", nil, "cancelled", "cancelled"},
		{"cancelled-by-context", context.Canceled, "", "cancelled"},
		{"no-report", nil, "", "abandoned"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, reason := workerState(c.err, c.stopReason)
			if state != c.want {
				t.Fatalf("state = %q, want %q (reason %q)", state, c.want, reason)
			}
			if reason == "" {
				t.Fatal("a terminal state needs a reason")
			}
		})
	}
}
