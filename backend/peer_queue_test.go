package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBusyPeerMessageIsQueuedUntilTheTurnFinishes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_FAKE_ACP", "1")
	t.Setenv("VECTRABOT_SUPERCHARGE_BIN", os.Args[0])
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", filepath.Join(dir, "config.toml"))
	t.Setenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT", "1")
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newBotHub(root, openBotStore(root, nil), newEventHub())
	h.store.mu.Lock()
	peer := h.store.createLocked("github", "Watches repos.", "")
	tid := peer.ThreadID
	h.workers[tid] = &workerRun{task: "still going", botID: peer.ID, startedAt: time.Now()}
	h.store.mu.Unlock()

	replyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		reply, err := h.askPeerTurn(tid, "what are you doing")
		if err != nil {
			errCh <- err
			return
		}
		replyCh <- reply
	}()

	deadline := time.Now().Add(2 * time.Second)
	queued := false
	for time.Now().Before(deadline) {
		h.store.mu.Lock()
		n := len(h.queues[tid])
		h.store.mu.Unlock()
		if n == 1 {
			queued = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !queued {
		t.Fatal("busy peer did not queue the message")
	}

	// The worker finishing is what drains a message that arrived while the
	// peer had no free turn.
	h.finishWorker(tid, nil, "end_turn")

	select {
	case err := <-errCh:
		t.Fatal(err)
	case reply := <-replyCh:
		if strings.Contains(strings.ToLower(reply), "busy") || strings.TrimSpace(reply) == "" {
			t.Fatalf("queued reply %q", reply)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("queued peer message was not delivered")
	}
}
