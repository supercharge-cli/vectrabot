package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestChatBusOffersMessageFramesOnly(t *testing.T) {
	t.Setenv("VECTRABOT_CLOUD_URL", "https://cloud.example")
	t.Setenv(busInstanceId, "inst-1")
	t.Setenv("VECTRABOT_CLOUD_TOKEN", "capability-secret")
	bus := newChatBus()

	bus.offer("message", 1, map[string]any{"threadId": "t1", "id": "m1", "text": "hi"})
	bus.offer("session", 2, map[string]any{"threadId": "t1"})
	bus.offer("turn", 3, map[string]any{"threadId": "t1"})

	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.frames) != 1 {
		t.Fatalf("queued %d frames, want 1 (message only)", len(bus.frames))
	}
	if bus.frames[0]["id"] != "m1" || bus.frames[0]["hostSeq"] != int64(1) {
		t.Fatalf("wrong frame queued: %v", bus.frames[0])
	}
}

func TestChatBusPushesBatchAndClearsOnSuccess(t *testing.T) {
	t.Setenv("VECTRABOT_CLOUD_TOKEN", "capability-secret")
	t.Setenv(busInstanceId, "inst-1")

	var mu sync.Mutex
	var got map[string]any
	var capability string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/internal/chat-mirror" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		capability = r.Header.Get("x-vectra-bot-capability")
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("bad body: %v", err)
		}
		mu.Lock()
		got = body
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer cloud.Close()
	t.Setenv("VECTRABOT_CLOUD_URL", cloud.URL)

	bus := newChatBus()
	bus.mu.Lock()
	bus.frames = []map[string]any{
		{"kind": "message", "threadId": "t1", "id": "m1", "hostSeq": 1},
		{"kind": "message", "threadId": "t1", "id": "m2", "hostSeq": 2},
	}
	bus.mu.Unlock()

	bus.push(true)

	mu.Lock()
	defer mu.Unlock()
	frames, _ := got["frames"].([]any)
	if got["instanceId"] != "inst-1" || len(frames) != 2 {
		t.Fatalf("wrong batch: %v", got)
	}
	if capability != "capability-secret" {
		t.Fatalf("capability header missing")
	}
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.frames) != 0 {
		t.Fatalf("buffer not cleared after success: %d left", len(bus.frames))
	}
}

func TestChatBusKeepsFramesOnCloudFailure(t *testing.T) {
	t.Setenv(busInstanceId, "inst-1")
	t.Setenv("VECTRABOT_CLOUD_TOKEN", "capability-secret")
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer cloud.Close()
	t.Setenv("VECTRABOT_CLOUD_URL", cloud.URL)

	bus := newChatBus()
	bus.mu.Lock()
	bus.frames = []map[string]any{{"kind": "message", "id": "m1"}}
	bus.mu.Unlock()

	bus.push(true)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.frames) != 1 {
		t.Fatalf("frames lost on failed push: %d left", len(bus.frames))
	}
}

func TestChatBusThrottlesUnlessForced(t *testing.T) {
	t.Setenv("VECTRABOT_CLOUD_URL", "https://cloud.example")
	t.Setenv(busInstanceId, "inst-1")
	t.Setenv("VECTRABOT_CLOUD_TOKEN", "capability-secret")
	bus := newChatBus()
	bus.mu.Lock()
	bus.frames = []map[string]any{{"kind": "message", "id": "m1"}}
	bus.lastPush = time.Now()
	bus.mu.Unlock()

	bus.push(false)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.frames) != 1 {
		t.Fatalf("throttled push still sent: %d frames left", len(bus.frames))
	}
}
