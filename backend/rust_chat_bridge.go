package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The optional Rust chat route uses the same workspace session as the host.
// It forwards only chat.send, never job.run, a shell command, or a client path.
type rustChatBridge struct {
	bin     string
	db      string
	root    string
	mu      sync.Mutex
	running map[[2]string]string // key is agent+thread, value is the bot id counted toward the per-bot cap
	// profiles remembers the system prompt last written for an agent so a turn
	// does not spawn a second process to re-save an unchanged profile.
	profiles map[string]string
}

func newRustChatBridge(root string) *rustChatBridge {
	bin, db := os.Getenv("VECTRABOT_RUST_CHAT_BIN"), os.Getenv("VECTRABOT_RUST_CHAT_DB")
	if !filepath.IsAbs(bin) || !filepath.IsAbs(db) {
		log.Printf("Vectra chat engine disabled: VECTRABOT_RUST_CHAT_BIN (%q) and VECTRABOT_RUST_CHAT_DB (%q) must both be absolute paths", bin, db)
		return nil
	}
	info, err := os.Stat(bin)
	switch {
	case err != nil:
		log.Printf("Vectra chat engine disabled: cannot read VECTRABOT_RUST_CHAT_BIN %s: %v", bin, err)
		return nil
	case !info.Mode().IsRegular():
		log.Printf("Vectra chat engine disabled: VECTRABOT_RUST_CHAT_BIN %s is not a regular file", bin)
		return nil
	case info.Mode().Perm()&0111 == 0:
		log.Printf("Vectra chat engine disabled: VECTRABOT_RUST_CHAT_BIN %s is not executable", bin)
		return nil
	}
	return &rustChatBridge{bin: bin, db: db, root: root, running: make(map[[2]string]string), profiles: make(map[string]string)}
}

type rustChatInput struct {
	review bool
	// browserStep marks a message as a chat browser observation, which the
	// Rust store keeps as a short record rather than as the person's words.
	browserStep bool
	Agent       string `json:"agent"`
	Thread      string `json:"thread"`
	Message     string `json:"message"`
	Model       string `json:"model,omitempty"`
	// Bot is the workspace bot id used for the per-bot concurrency cap.
	// It is not sent to the chat process.
	Bot string `json:"-"`
}

const rustChatMaxGlobal = 8
const rustChatMaxPerBot = 2

func (p rustChatInput) concurrencyBot() string {
	if p.Bot != "" {
		return p.Bot
	}
	return p.Agent
}

const rustChatMaxBody = 96 * 1024
const rustChatMaxMessage = 8 * 1024
const rustChatMaxReply = 256 * 1024

var rustChatID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (b *rustChatBridge) reserve(p rustChatInput) (func(), bool) {
	key := [2]string{p.Agent, p.Thread}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, busy := b.running[key]; busy || len(b.running) >= rustChatMaxGlobal {
		return nil, false
	}
	bot := p.concurrencyBot()
	perBot := 0
	for _, id := range b.running {
		if id == bot {
			perBot++
		}
	}
	if perBot >= rustChatMaxPerBot {
		return nil, false
	}
	b.running[key] = bot
	return func() {
		b.mu.Lock()
		delete(b.running, key)
		b.mu.Unlock()
	}, true
}

type boundedChatReply struct{ bytes.Buffer }

func (b *boundedChatReply) Write(p []byte) (int, error) {
	if b.Len()+len(p) > rustChatMaxReply {
		return 0, errors.New("Rust chat reply exceeded limit")
	}
	return b.Buffer.Write(p)
}

func (b *rustChatBridge) call(ctx context.Context, p rustChatInput) (string, error) {
	return b.rpc(ctx, "chat.send", p, nil)
}

// ensureProfile stores the system prompt only when it changed. Each call is a
// process launch, so skipping an unchanged prompt halves the cost of a turn.
func (b *rustChatBridge) ensureProfile(ctx context.Context, agent, system string, overlay []string) error {
	b.mu.Lock()
	known := b.profiles[agent]
	b.mu.Unlock()
	if known == system {
		return nil
	}
	if _, err := b.rpc(ctx, "profile.set", map[string]string{"agent": agent, "system": system}, overlay); err != nil {
		return err
	}
	b.mu.Lock()
	b.profiles[agent] = system
	b.mu.Unlock()
	return nil
}

// forgetProfile drops the cached prompt so the next turn rewrites it. The
// bridge cannot see what the stored database holds, so a failed turn must not
// leave a stale claim behind.
func (b *rustChatBridge) forgetProfile(agent string) {
	b.mu.Lock()
	delete(b.profiles, agent)
	b.mu.Unlock()
}

func (b *rustChatBridge) rpc(ctx context.Context, method string, params any, overlay []string) (string, error) {
	body, err := json.Marshal(struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{"chat", method, params})
	if err != nil {
		return "", err
	}
	var output boundedChatReply
	cmd := exec.CommandContext(ctx, b.bin, "serve")
	cmd.Dir = b.root
	// The model-only chat bridge is opt-in inside the CLI. Without this the
	// agent advertises vectraChatModelOnlyVersion: null and every chat.send
	// is rejected, which is what "did not return a reply" really meant.
	cmd.Env = append(childEnv(overlay), "VECTRA_CHAT_DB="+b.db, "VECTRA_SUPERCHARGE_BIN="+superchargeBinary(), "SUPERCHARGE_VECTRA_MODEL_ONLY=1")
	cmd.Stdin = bytes.NewReader(append(body, '\n'))
	cmd.Stdout = &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	var reply struct {
		ID     string          `json:"id"`
		Error  json.RawMessage `json:"error"`
		Result *struct {
			Text  string `json:"text"`
			Saved bool   `json:"saved"`
		} `json:"result"`
	}
	if err := json.Unmarshal(output.Bytes(), &reply); err != nil || reply.ID != "chat" || reply.Error != nil || reply.Result == nil || (method == "profile.set" && !reply.Result.Saved) || (method == "chat.send" && strings.TrimSpace(reply.Result.Text) == "") {
		return "", errors.New("Rust chat did not return a reply")
	}
	return reply.Result.Text, nil
}

func (b *rustChatBridge) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var p rustChatInput
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, rustChatMaxBody))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil || d.Decode(new(any)) != io.EOF ||
		!rustChatID.MatchString(p.Agent) || !rustChatID.MatchString(p.Thread) ||
		len(p.Message) > rustChatMaxMessage || strings.TrimSpace(p.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid chat request"})
		return
	}
	release, ok := b.reserve(p)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "another chat request is running"})
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	text, err := b.call(ctx, p)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "chat timed out; its reply may still be saved"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "chat engine did not return a reply"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}
