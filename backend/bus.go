package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// chatBus mirrors chat frames to the cloud's chat mirror so apps can read
// history while the sandbox is paused. It is best-effort: pushes are
// buffered, dropped frames leave the mirror behind, and the host stays the
// source of truth. Env (auth.go): VECTRABOT_CLOUD_URL is the cloud base,
// VECTRABOT_INSTANCE_ID names this sandbox, VECTRABOT_CLOUD_TOKEN carries
// the capability in the x-vectra-bot-capability header.
type chatBus struct {
	mu       sync.Mutex
	frames   []map[string]any
	client   *http.Client
	lastSeq  int64
	lastPush time.Time
}

const (
	busBatchMax     = 100
	busBufferMax    = 500
	busFlushEvery   = 2 * time.Second
	busFrameKinds   = "message"
	busInstanceId   = "VECTRABOT_INSTANCE_ID"
	chatBusCloudURL = "VECTRABOT_CLOUD_URL"
)

func newChatBus() *chatBus {
	return &chatBus{client: &http.Client{Timeout: 10 * time.Second}}
}

func busConfigured() bool {
	return strings.TrimSpace(os.Getenv(chatBusCloudURL)) != "" &&
		strings.TrimSpace(os.Getenv(busInstanceId)) != "" &&
		strings.TrimSpace(os.Getenv("VECTRABOT_CLOUD_TOKEN")) != ""
}

// offer queues a frame for the next push. Frames carry the host's own seq so
// the cloud can order them even if a batch arrives out of turn.
func (b *chatBus) offer(kind string, seq int64, payload map[string]any) {
	if kind != busFrameKinds || !busConfigured() {
		return
	}
	frame := make(map[string]any, len(payload)+3)
	for k, v := range payload {
		frame[k] = v
	}
	frame["kind"] = kind
	frame["hostSeq"] = seq
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.frames) >= busBufferMax {
		b.frames = b.frames[1:]
	}
	b.frames = append(b.frames, frame)
	if seq > b.lastSeq {
		b.lastSeq = seq
	}
}

// push sends buffered frames if enough time has passed since the last one.
// It runs on the hub's publish path, so it must never block the caller.
func (b *chatBus) push(force bool) {
	if !busConfigured() {
		return
	}
	b.mu.Lock()
	if len(b.frames) == 0 {
		b.mu.Unlock()
		return
	}
	if !force && time.Since(b.lastPush) < busFlushEvery {
		b.mu.Unlock()
		return
	}
	batch := b.frames
	if len(batch) > busBatchMax {
		batch = batch[:busBatchMax]
	}
	b.lastPush = time.Now()
	b.mu.Unlock()

	// The batch is only removed on success; a failed push keeps the frames
	// for the next attempt, bounded by the ring.
	if err := b.post(batch); err != nil {
		log.Printf("chat bus push: %v", err)
		return
	}
	b.mu.Lock()
	b.frames = b.frames[len(batch):]
	b.mu.Unlock()
}

func (b *chatBus) post(batch []map[string]any) error {
	body, err := json.Marshal(map[string]any{
		"instanceId": strings.TrimSpace(os.Getenv(busInstanceId)),
		"frames":     batch,
	})
	if err != nil {
		return err
	}
	url := strings.TrimRight(strings.TrimSpace(os.Getenv(chatBusCloudURL)), "/") +
		"/api/internal/chat-mirror"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-vectra-bot-capability", strings.TrimSpace(os.Getenv("VECTRABOT_CLOUD_TOKEN")))
	res, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &busStatusError{res.StatusCode}
	}
	return nil
}

type busStatusError struct{ status int }

func (e *busStatusError) Error() string { return "cloud answered " + http.StatusText(e.status) }
