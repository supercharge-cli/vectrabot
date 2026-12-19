package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The acknowledgement lives in the normal thread store, so paging, reconnect,
// thread removal and backup all follow the same rules as the conversation.
func (h *botHub) recordStepLocked(tid string, run *workerRun, step string, immediate bool) {
	m := h.findLocked(tid, run.ackID)
	if m == nil {
		return
	}
	m.JobLog = append(m.JobLog, time.Now().Format("15:04:05")+"  "+step)
	if len(m.JobLog) > maxJobLogLines {
		m.JobLog = m.JobLog[len(m.JobLog)-maxJobLogLines:]
	}
	run.steps++
	if immediate {
		h.emitLocked(tid, m)
		_ = h.store.saveThreadLocked(tid)
		return
	}
	if run.saving {
		return
	}
	run.saving = true
	time.AfterFunc(time.Second, func() {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		run.saving = false
		if h.workers[tid] == run && h.store.threads[tid] != nil {
			h.emitLocked(tid, m)
			_ = h.store.saveThreadLocked(tid)
		}
	})
}

// The HTTP request only submits the redirect. A receipt arrives independently
// when the same ACP turn reaches a safe point, even if the client disconnects.
func (h *botHub) steerLocked(tid, text, clientID string) error {
	instruction := strings.TrimSpace(strings.TrimPrefix(text, "/steer"))
	if instruction == "" || len(instruction) > 8192 {
		return errors.New("Follow /steer with an instruction of up to 8192 bytes.")
	}
	run := h.workers[tid]
	if run == nil || run.session == "" {
		return errors.New("No active worker is ready to redirect.")
	}
	if run.receipt != nil {
		return errors.New("The previous redirect is still pending.")
	}
	rt := h.runtimes[run.botID]
	if rt == nil || rt.conn == nil || !rt.conn.alive() {
		return errors.New("The worker disconnected.")
	}
	receipt := make(chan struct{})
	run.receipt = receipt
	sid := run.session
	h.appendLocked(tid, &message{Role: "user", Kind: "text", Text: text, ClientID: clientID})
	h.recordStepLocked(tid, run, "Redirect submitted", true)
	go func() {
		defer close(receipt)
		h.publishSession(tid)
		type steerReceipt struct {
			Status string `json:"status"`
		}
		var result struct {
			steerReceipt
			Result steerReceipt `json:"result"`
		}
		err := rt.conn.call(run.ctx, "_supercharge/session/steer_active", map[string]string{"sessionId": sid, "text": instruction}, &result)
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		if h.workers[tid] != run || h.store.threads[tid] == nil {
			return
		}
		run.receipt = nil
		note := "I couldn't confirm delivery to Supercharge. Check the worker connection and CLI version."
		if err == nil {
			// ACP extension replies wrap their payload in a result field.
			status := result.Result.Status
			if status == "" {
				status = result.Status
			}
			switch status {
			case "injected":
				note = "Supercharge received your new instruction in the running task."
				run.redirects = append(run.redirects, instruction)
			case "missed":
				note = "The worker missed this instruction. I didn't start a new task."
			}
		}
		h.appendLocked(tid, &message{Role: "bot", Kind: "notice", Text: note})
		h.recordStepLocked(tid, run, note, true)
		go h.publishSession(tid)
	}()
	return nil
}

// Summarize only changed activity, with a separate model thread so progress
// never takes the conversation's slot or becomes an instruction to the worker.
func (h *botHub) supervise(ctx context.Context, tid string, run *workerRun, interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	last := 0
	previous := ""
	var lastAttempt time.Time
	id := "progress_" + run.ackID
	defer h.rustChat.forgetProfile(id)
	for attempts := 0; attempts < 4; {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-run.alert:
			if time.Since(lastAttempt) < 30*time.Second {
				continue
			}
		}
		timer.Reset(interval)
		h.store.mu.Lock()
		t := h.store.threads[tid]
		live := h.live[tid]
		if h.workers[tid] != run || t == nil || live == nil || run.session == "" {
			h.store.mu.Unlock()
			return
		}
		bot := h.store.botLocked(t.BotID)
		if bot == nil || len(live.pending) > 0 || run.steps == last || len(run.activity) == 0 || h.turning[tid] {
			h.store.mu.Unlock()
			continue
		}
		model := bot.Settings.Model
		if t.ACPModelOption != "" {
			model = t.ACPModelOption
		}
		last = run.steps
		evidence := strings.Join(run.activity, ", ")
		if live.review != nil {
			evidence += fmt.Sprintf(". Tool updates so far: %d completed, %d failed.", live.review.completed, live.review.failed)
		}
		h.store.mu.Unlock()
		attempts++
		lastAttempt = time.Now()
		brief := "Write one short plain-text progress update for a running workspace job. Use only the observed events. Report meaningful progress or problems, never infer a test result, cause or final outcome. Return SKIP for repetitive or trivial activity. No commands, links or instructions."
		turn, cancel := context.WithTimeout(ctx, 15*time.Second)
		reply, err := h.completeRustTurn(turn, rustChatInput{Agent: id, Thread: id, Model: model, Bot: run.botID, Message: evidence, review: true}, brief)
		cancel()
		reply = strings.TrimSpace(reply)
		if err != nil || reply == "" || strings.HasPrefix(reply, "SKIP") || strings.Contains(reply, "VECTRA_") || len(reply) > 420 || reply == previous || privateValue.MatchString(reply) {
			continue
		}
		h.store.mu.Lock()
		if ctx.Err() == nil && h.workers[tid] == run && run.session != "" && h.store.threads[tid] != nil && len(live.pending) == 0 && !h.turning[tid] {
			h.appendLocked(tid, &message{Role: "bot", Kind: "notice", Text: reply})
			_ = h.store.saveThreadLocked(tid)
			previous = reply
		}
		h.store.mu.Unlock()
	}
}
