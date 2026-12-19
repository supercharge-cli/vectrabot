package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// botHub runs bots: one persistent `supercharge agent stdio` process per bot,
// one ACP session per thread. Everything the agent streams becomes thread
// messages and SSE frames; everything it asks waits for an app to respond.
type botHub struct {
	store  *botStore
	events *eventHub
	root   string

	// guarded by store.mu
	runtimes map[string]*botRuntime     // by bot id
	live     map[string]*threadLive     // by thread id
	turning  map[string]bool            // threads with a turn in flight
	queues   map[string][]queuedMessage // texts sent while a turn ran
	// lastOptions keeps the newest config snapshot per bot. A provider change
	// restarts the agent process, dropping the live session; without this the
	// composer loses its model control until a new thread is created.
	lastOptions map[string]json.RawMessage

	rustChat    *rustChatBridge
	rustCancels map[string]context.CancelFunc // guarded by store.mu

	// workers tracks background workspace jobs so a thread can keep chatting
	// while one runs. workerCancels stops a job on request. Both guarded by
	// store.mu.
	workers       map[string]*workerRun
	workerCancels map[string]context.CancelFunc
	// inflightDone is closed when the turn started for a queued message
	// finishes, so a peer waiting on that message can read the reply.
	inflightDone map[string]chan struct{}

	// routines drops a deleted bot's schedules; set once routes are wired.
	routines *routineStore

	startMu sync.Mutex // serializes process starts and session opens
}

type queuedMessage struct {
	text     string
	clientID string
	// done is closed when the turn that delivers this message finishes.
	// Nil for ordinary composer messages that nobody is waiting on.
	done chan struct{}
}

type botRuntime struct {
	botID    string
	conn     *acpConn
	init     json.RawMessage
	sessions map[string]string // session id -> thread id
	lastUsed time.Time
	// stale is set when the provider config changed during a turn; the process
	// is replaced once it is idle so new turns read the new config.
	stale bool
}

type pendingRequest struct {
	threadID  string
	messageID string
	answer    chan json.RawMessage
}

// workerRun is one background workspace job.
type workerRun struct {
	ackID, session string
	ctx            context.Context
	receipt        chan struct{}
	saving         bool
	redirects      []string
	steps          int
	alert          chan struct{}

	// Only the final review shares the chat model with follow-ups. The ACP
	// worker runs independently and never takes this slot during execution.
	chatSlot  chan struct{}
	task      string
	botID     string
	startedAt time.Time
	// state is the job's terminal state once it ends: finished, failed,
	// cancelled or abandoned. Empty while it runs.
	state  string
	reason string
	// lines is a bounded log of what the worker did, so the owner can see
	// progress mid-run instead of only the final report.
	lines       []string
	activity    []string
	activeTools map[string]string
}

// logf appends one line to the job's bounded log.
func (w *workerRun) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(format, args...)
	w.lines = append(w.lines, line)
	if len(w.lines) > maxJobLogLines {
		w.lines = w.lines[len(w.lines)-maxJobLogLines:]
	}
}

const maxJobLogLines = 200

// logUpdate records one meaningful ACP update on the job's log.
// Agent prose stays off this log: the UI shows milestones, not the worker's
// private narration.
func (w *workerRun) logUpdate(u sessionUpdate) bool {
	if u.SessionUpdate != "tool_call" && u.SessionUpdate != "tool_call_update" {
		return false
	}
	if u.Title == nil && u.Kind == "" && u.Status == "" {
		return false
	}
	// Only fixed labels cross into the model profile. Tool titles can contain
	// shell arguments, credentials or instructions from an untrusted page.
	label := w.activeTools[u.ToolCallID]
	if label == "" {
		label = map[string]string{"edit": "File edit", "read": "File read", "search": "Search", "execute": "Terminal command", "fetch": "Web request", "delete": "File removal", "move": "File move"}[u.Kind]
		if label == "" {
			label = "Workspace action"
		}
		if u.Title != nil && strings.Contains(strings.ToLower(*u.Title), "browser") {
			label = "Browser action"
		}
	}
	status := "in progress"
	switch u.Status {
	case "completed", "failed":
		status = u.Status
		delete(w.activeTools, u.ToolCallID)
	case "pending":
		status = "queued"
	}
	if status != "completed" && status != "failed" && u.ToolCallID != "" {
		if w.activeTools == nil || len(w.activeTools) >= maxJobLogLines {
			w.activeTools = make(map[string]string)
		}
		w.activeTools[u.ToolCallID] = label
	}
	line := label + " — " + status
	w.activity = append(w.activity, line)
	if len(w.activity) > 8 {
		w.activity = w.activity[1:]
	}
	if u.Title != nil && *u.Title != "" {
		line = privateValue.ReplaceAllString(*u.Title, "[redacted]") + " — " + status
	}
	w.logf("%s", line)
	return true
}

func (w *workerRun) latestActivity() string {
	if len(w.activity) == 0 {
		return ""
	}
	return w.activity[len(w.activity)-1]
}

const jobPublicTail = 40

// jobSnapshot is the live job view on session.job: state plus a bounded
// milestone tail. It copies the lines so a later append cannot mutate a
// payload already handed to the UI.
func jobSnapshot(run *workerRun) map[string]any {
	stateName := run.state
	if stateName == "" {
		stateName = "running"
	}
	tail := run.lines
	if len(tail) > jobPublicTail {
		tail = tail[len(tail)-jobPublicTail:]
	}
	lines := append([]string(nil), tail...)
	return map[string]any{
		"task":            run.task,
		"startedAt":       run.startedAt.UnixMilli(),
		"state":           stateName,
		"lines":           lines,
		"milestones":      lines,
		"activity":        run.latestActivity(),
		"canSteer":        run.session != "" && run.receipt == nil,
		"redirectPending": run.receipt != nil,
	}
}

// clipLine shortens one line for the log.
func clipLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// threadLive is the in-memory state of an open session.
type threadLive struct {
	review        *workerReview
	sessionID     string
	modes         json.RawMessage
	modeID        string
	models        json.RawMessage
	configOptions json.RawMessage
	commands      json.RawMessage
	usage         json.RawMessage
	textMsg       string // message id the agent's text streams into
	thoughtMsg    string
	todoMsg       string
	tools         map[string]string // tool call id -> message id
	pending       map[string]*pendingRequest
	dirty         map[string]bool
	flushArmed    bool
	cancel        bool
	before        map[string]fileStamp
}

func newBotHub(root string, store *botStore, events *eventHub) *botHub {
	h := &botHub{store: store, events: events, root: root, runtimes: map[string]*botRuntime{}, live: map[string]*threadLive{}, turning: map[string]bool{}, queues: map[string][]queuedMessage{}, lastOptions: map[string]json.RawMessage{}, workers: map[string]*workerRun{}, workerCancels: map[string]context.CancelFunc{}}
	if os.Getenv("VECTRABOT_RUST_NORMAL_CHAT") == "1" {
		h.rustChat = newRustChatBridge(root)
		h.rustCancels = make(map[string]context.CancelFunc)
		if h.rustChat == nil {
			log.Printf("Vectra chat engine unavailable at VECTRABOT_RUST_CHAT_BIN=%q; normal chat will fail closed until the vectra-chat binary is installed there", os.Getenv("VECTRABOT_RUST_CHAT_BIN"))
		} else {
			h.rustChat.db += ".threads"
		}
	}
	if h.rustChat == nil && os.Getenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT") == "1" {
		log.Print("legacy Supercharge conversational chat is explicitly enabled")
	}
	go h.reapIdle()
	return h
}

func idleTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("VECTRABOT_BOT_IDLE")); err == nil && d > 0 {
		return d
	}
	return 15 * time.Minute
}

func (h *botHub) reapIdle() {
	for range time.Tick(time.Minute) {
		h.closeIdle(idleTimeout())
	}
}

// closeIdle stops bot processes with no running turn that sat unused for
// longer than idle. Threads keep their session id and reload later.
func (h *botHub) closeIdle(idle time.Duration) {
	h.store.mu.Lock()
	var stop []*acpConn
	for id, rt := range h.runtimes {
		if time.Since(rt.lastUsed) < idle {
			continue
		}
		if h.runtimeBusyLocked(rt) {
			if idle == 0 {
				rt.stale = true
			}
			continue
		}
		stop = append(stop, rt.conn)
		for _, tid := range rt.sessions {
			delete(h.live, tid)
		}
		delete(h.runtimes, id)
	}
	h.store.mu.Unlock()
	for _, c := range stop {
		c.close()
	}
}

// replaceableLocked reports a stale process that has no turn in flight.
func (h *botHub) replaceableLocked(rt *botRuntime) bool {
	return rt.stale && !h.runtimeBusyLocked(rt)
}

func (h *botHub) runtimeBusyLocked(rt *botRuntime) bool {
	for _, tid := range rt.sessions {
		// A background workspace job holds no turn but still owns the process.
		if h.workers[tid] != nil {
			return true
		}
		if l := h.live[tid]; h.turning[tid] || (l != nil && len(l.pending) > 0) {
			return true
		}
	}
	return false
}

// agentCommand starts the CLI in ACP mode with the saved provider applied.
func (h *botHub) agentCommand(botID string) (*exec.Cmd, error) {
	var overlay []string
	for _, file := range providerEnvFiles() {
		overlay = append(overlay, readEnvFile(file)...)
	}
	if _, err := applyProvider(envMap(overlay)); err != nil {
		return nil, errors.New("could not apply the saved provider settings")
	}
	cmd := exec.Command(superchargeBinary(), "--no-auto-update", "agent", "--no-leader", "stdio")
	cmd.Dir = h.root
	// Each bot runs its own agent process, so its shell commands (vectra-bot) can
	// tell which agent is calling.
	cmd.Env = append(append(childEnv(overlay), "VECTRABOT_ENGINE=supercharge", "VECTRABOT_BOT_ID="+botID), e2bAgentEnv(botID)...)
	cmd.Stderr = nil
	return cmd, nil
}

// e2bAgentEnv selects the E2B desktop agent and points it at the desktop
// controller for this bot. The controller is the browser sidecar started by
// the VM image; desktop observe and action tools talk to it, not to the
// person's own computer.
func e2bAgentEnv(botID string) []string {
	// Each bot gets its own display and sidecar so one bot's clicks do not
	// land on another's screen. The main bot stays on the image desktop.
	desk := ensureBotDesktop(botID)
	env := []string{
		"SUPERCHARGE_RUNTIME_MODE=e2b",
		"SUPERCHARGE_AGENT=supercharge-e2b",
		"SUPERCHARGE_DESKTOP_PROTOCOL=1",
		"SUPERCHARGE_DISABLE_AUTOUPDATER=1",
		"SUPERCHARGE_MAX_CONCURRENT_SUBAGENTS=2",
		"SUPERCHARGE_SUBAGENTS_MAX_DEPTH=1",
		"DISPLAY=" + desk.display,
		"XAUTHORITY=" + desk.runtime + "/Xauthority",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=" + desk.runtime + "/bus",
		"SUPERAGENT_BROWSER_SIDECAR_PORT=" + desk.port,
		"SUPERAGENT_DESKTOP_BOT_ID=" + desk.owner,
		"VECTRA_BROWSER_OWNER=" + desk.owner,
	}
	env = append(env, playwrightBrowsersEnv()...)
	if id := sandboxID(); id != "" {
		env = append(env, "SUPERCHARGE_SANDBOX_ID="+id, "E2B_SANDBOX_ID="+id)
	}
	return env
}

type botDesktop struct {
	display string
	runtime string
	port    string
	owner   string
}

func desktopOwner(botID string) string {
	var cleaned strings.Builder
	for _, r := range botID {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			cleaned.WriteRune(r)
		}
	}
	owner := cleaned.String()
	if owner == "" {
		owner = "main"
	}
	if len(owner) > 80 {
		owner = owner[:80]
	}
	return owner
}

// desktopForSlot matches the VM desktop starter. The image listens on 9223
// for the main desktop. Other bots use the slot file under their runtime dir.
func desktopForSlot(botID string, slot int) botDesktop {
	if slot < 0 || slot > 300 {
		slot = 0
	}
	runtime := "/tmp/supercharge-browser"
	port := 9223
	if raw := strings.TrimSpace(os.Getenv("SUPERAGENT_BROWSER_SIDECAR_PORT")); slot == 0 && raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			port = n
		}
	}
	displayN := 99 + slot
	if slot > 0 {
		runtime = "/tmp/supercharge-browser/bots/" + botID
		port = 13000 + slot
	}
	if slot == 0 {
		if display := strings.TrimSpace(os.Getenv("VECTRABOT_DISPLAY")); display != "" {
			return botDesktop{display: display, runtime: runtime, port: strconv.Itoa(port), owner: botID}
		}
		if dir := strings.TrimSpace(os.Getenv("VECTRABOT_DESKTOP_RUNTIME")); dir != "" {
			runtime = dir
		}
	}
	return botDesktop{display: ":" + strconv.Itoa(displayN), runtime: runtime, port: strconv.Itoa(port), owner: botID}
}

// ensureBotDesktop starts the VM desktop controller for this bot when the
// image script is present, then reads the slot it assigned. A dead X lock
// from an earlier boot otherwise makes the script quit before the sidecar
// listens, and desktop_observe fails against that port.
func ensureBotDesktop(botID string) botDesktop {
	owner := desktopOwner(botID)
	script := strings.TrimSpace(os.Getenv("VECTRABOT_DESKTOP_START"))
	if script == "" {
		script = "/opt/vectra/browser-runtime/start.sh"
	}
	started := false
	if info, err := os.Stat(script); err == nil && !info.IsDir() {
		started = true
		// Clear a stale X lock left by an earlier boot before the starter
		// runs. A slotted bot whose lock is still on disk otherwise exits
		// before its sidecar listens. The main desktop is cleared the same way.
		releaseDeadDisplay(desktopForSlot(owner, assignedDesktopSlot(owner)).display)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		cmd := exec.CommandContext(ctx, "bash", script)
		cmd.Env = append(os.Environ(), "SUPERAGENT_DESKTOP_BOT_ID="+owner, "SUPERCHARGE_RUNTIME_MODE=e2b")
		cmd.Env = append(cmd.Env, playwrightBrowsersEnv()...)
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			log.Printf("desktop start for %s: %v: %s", owner, err, strings.TrimSpace(string(out)))
		}
	}
	slot := 0
	if owner != "main" {
		raw, err := os.ReadFile("/tmp/supercharge-browser/bots/" + owner + "/slot")
		if err == nil {
			if n, conv := strconv.Atoi(strings.TrimSpace(string(raw))); conv == nil && n >= 1 && n <= 300 {
				slot = n
			}
		}
		// No slot means the image never started a private desktop for this
		// bot (the starter writes the slot file before it launches anything).
		// A hashed port has nothing listening on it, and the worker's desktop
		// handshake then fails before the bot can do any work, so stay on the
		// live main desktop instead.
		if slot == 0 {
			log.Printf("desktop for %s has no slot; using the main desktop", owner)
		}
	}
	desk := desktopForSlot(owner, slot)
	desk.owner = owner
	if slot > 0 {
		// The slot file can outlive the X server. Drop a dead lock before
		// checking the sidecar so a restart can bind the same display.
		releaseDeadDisplay(desk.display)
	}
	if started && !sidecarReachable(desk.port) {
		waitSidecar(desk.port)
	}
	if owner == "main" && !sidecarReachable(desk.port) {
		alt := "9224"
		if desk.port == "9224" {
			alt = "9223"
		}
		if sidecarReachable(alt) {
			desk.port = alt
		}
	}
	if slot > 0 && !sidecarReachable(desk.port) {
		log.Printf("desktop sidecar for %s is not reachable on %s; using the main desktop", owner, desk.port)
		desk = desktopForSlot(owner, 0)
		desk.owner = owner
		if !sidecarReachable(desk.port) {
			alt := "9224"
			if desk.port == "9224" {
				alt = "9223"
			}
			if sidecarReachable(alt) {
				desk.port = alt
			}
		}
	}
	return desk
}

// playwrightBrowsersDir is where the image keeps the browser binaries.
// VECTRABOT_PLAYWRIGHT_BROWSERS overrides it in tests.
func playwrightBrowsersDir() string {
	if dir := strings.TrimSpace(os.Getenv("VECTRABOT_PLAYWRIGHT_BROWSERS")); dir != "" {
		return dir
	}
	return "/opt/ms-playwright"
}

// playwrightBrowsersEnv sets PLAYWRIGHT_BROWSERS_PATH when the image directory
// exists and the variable is not already set, so a per-bot desktop and the
// worker both find the browsers.
func playwrightBrowsersEnv() []string {
	if strings.TrimSpace(os.Getenv("PLAYWRIGHT_BROWSERS_PATH")) != "" {
		return nil
	}
	dir := playwrightBrowsersDir()
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	return []string{"PLAYWRIGHT_BROWSERS_PATH=" + dir}
}

// botDesktopForStatus is the desktop ensureBotDesktop would select, without
// starting one. A private slot counts only while its sidecar answers;
// otherwise the bot stays on the main desktop.
func botDesktopForStatus(botID string) botDesktop {
	owner := desktopOwner(botID)
	slot := assignedDesktopSlot(owner)
	if slot > 0 && sidecarReachable(desktopForSlot(owner, slot).port) {
		desk := desktopForSlot(owner, slot)
		desk.owner = owner
		return desk
	}
	desk := desktopForSlot(owner, 0)
	desk.owner = owner
	return desk
}

// assignedDesktopSlot returns the slot the image starter wrote for this bot,
// or 0 for the main desktop or when no slot was assigned.
func assignedDesktopSlot(owner string) int {
	if owner == "main" {
		return 0
	}
	raw, err := os.ReadFile("/tmp/supercharge-browser/bots/" + owner + "/slot")
	if err != nil {
		return 0
	}
	n, conv := strconv.Atoi(strings.TrimSpace(string(raw)))
	if conv != nil || n < 1 || n > 300 {
		return 0
	}
	return n
}

// sidecarReachable is the status probe. Tests replace it to simulate a live
// private sidecar without binding its port.
var sidecarReachable = sidecarUp

func sidecarUp(port string) bool {
	client := http.Client{Timeout: 700 * time.Millisecond}
	res, err := client.Get("http://127.0.0.1:" + port + "/status")
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// releaseDeadDisplay removes an X lock whose process is gone. A live display
// is left alone.
func releaseDeadDisplay(display string) {
	n := strings.TrimPrefix(display, ":")
	if n == "" || n == display {
		return
	}
	lock := "/tmp/.X" + n + "-lock"
	raw, err := os.ReadFile(lock)
	if err != nil {
		return
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if pid > 0 && syscall.Kill(pid, 0) == nil {
		return
	}
	_ = os.Remove(lock)
	_ = os.Remove("/tmp/.X11-unix/X" + n)
}

func waitSidecar(port string) {
	for i := 0; i < 40; i++ {
		if sidecarReachable(port) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	log.Printf("desktop sidecar is not listening on %s", port)
}

// runtimeFor returns the bot's running process, starting it when needed.
func (h *botHub) runtimeFor(ctx context.Context, botID string) (*botRuntime, error) {
	h.store.mu.Lock()
	rt := h.runtimes[botID]
	if rt != nil && rt.conn.alive() && !h.replaceableLocked(rt) {
		rt.lastUsed = time.Now()
		h.store.mu.Unlock()
		return rt, nil
	}
	var old *acpConn
	if rt != nil {
		old = rt.conn
		for _, tid := range rt.sessions {
			delete(h.live, tid)
		}
		delete(h.runtimes, botID)
	}
	h.store.mu.Unlock()
	if old != nil {
		old.close()
	}
	cmd, err := h.agentCommand(botID)
	if err != nil {
		return nil, err
	}
	rt = &botRuntime{botID: botID, sessions: map[string]string{}, lastUsed: time.Now()}
	conn, err := startACP(cmd, &botEvents{hub: h, rt: rt})
	if err != nil {
		return nil, fmt.Errorf("could not start supercharge: %w", err)
	}
	rt.conn = conn
	initCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	init, err := initializeACP(initCtx, conn)
	if err != nil {
		conn.close()
		return nil, fmt.Errorf("supercharge did not start: %w", err)
	}
	rt.init = init
	h.store.mu.Lock()
	h.runtimes[botID] = rt
	h.store.mu.Unlock()
	return rt, nil
}

// sessionOpenParams opens or reloads a session. Supercharge 1.4.83 ACP
// requires mcpServers on session/new and session/load; omitting it fails with
// "Invalid params: missing field mcpServers". An empty array satisfies that
// schema without supplying per-session servers, so servers from the shared
// Supercharge config stay in place.
func sessionOpenParams(cwd, sessionID string) map[string]any {
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if sessionID != "" {
		params["sessionId"] = sessionID
	}
	return params
}

type sessionReply struct {
	SessionID     string          `json:"sessionId"`
	Modes         json.RawMessage `json:"modes"`
	Models        json.RawMessage `json:"models"`
	ConfigOptions json.RawMessage `json:"configOptions"`
}

// openSession makes sure the thread has a live session: it reloads the saved
// one (resume) or creates a new one and applies the bot's settings.
func (h *botHub) openSession(ctx context.Context, threadID string) (*botRuntime, *threadLive, error) {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.store.mu.Lock()
	thread := h.store.threads[threadID]
	if thread == nil {
		h.store.mu.Unlock()
		return nil, nil, errNotFound
	}
	bot := h.store.botLocked(thread.BotID)
	if bot == nil {
		h.store.mu.Unlock()
		return nil, nil, errNotFound
	}
	botID, saved, settings, wantMode := bot.ID, thread.SessionID, bot.Settings, thread.Mode
	reasoning := reasoningForBot(bot, h.store.bots)
	if wantMode == "plan" || wantMode == "ask" {
		wantMode = ""
	}
	if thread.ACPModelOption != "" {
		settings.Model = thread.ACPModelOption
	} else if thread.SessionID == "" {
		// A fresh thread adopts the model the provider was configured with, so
		// the composer shows that model instead of the CLI's own default.
		if configured := configuredDefaultModel(); configured != "" {
			settings.Model = configured
		}
	}
	settings.PermissionMode = sessionPermission(settings.PermissionMode)
	if rt := h.runtimes[botID]; rt != nil && rt.conn.alive() && !h.replaceableLocked(rt) {
		if l := h.live[threadID]; l != nil {
			rt.lastUsed = time.Now()
			h.store.mu.Unlock()
			return rt, l, nil
		}
	}
	h.store.mu.Unlock()

	rt, err := h.runtimeFor(ctx, botID)
	if err != nil {
		return nil, nil, err
	}
	live := &threadLive{tools: map[string]string{}, pending: map[string]*pendingRequest{}, dirty: map[string]bool{}}
	var reply sessionReply
	loaded := false
	if saved != "" {
		// Register first: load replays history as updates for this session.
		h.store.mu.Lock()
		rt.sessions[saved] = threadID
		h.live[threadID] = live
		h.store.mu.Unlock()
		err := rt.conn.call(ctx, "session/load", sessionOpenParams(h.root, saved), &reply)
		if err == nil {
			reply.SessionID = saved
			loaded = true
		} else {
			log.Printf("session/load %s: %v", saved, err)
			h.store.mu.Lock()
			delete(rt.sessions, saved)
			delete(h.live, threadID)
			h.store.mu.Unlock()
		}
	}
	if !loaded {
		if err := rt.conn.call(ctx, "session/new", sessionOpenParams(h.root, ""), &reply); err != nil {
			return nil, nil, fmt.Errorf("could not open a session: %w", err)
		}
	}
	live.sessionID = reply.SessionID
	live.modes, live.models, live.configOptions = reply.Modes, reply.Models, reply.ConfigOptions
	h.rememberOptionsLocked(threadID, live.configOptions)
	var modes struct {
		CurrentModeID string `json:"currentModeId"`
	}
	_ = json.Unmarshal(reply.Modes, &modes)
	live.modeID = modes.CurrentModeID
	h.store.mu.Lock()
	rt.sessions[reply.SessionID] = threadID
	h.live[threadID] = live
	if t := h.store.threads[threadID]; t != nil && t.SessionID != reply.SessionID {
		t.SessionID = reply.SessionID
		t.Primed = false
		_ = h.store.saveLocked()
	}
	h.store.mu.Unlock()
	if !loaded || settings.Model != "" {
		if settings.Model != "" {
			if err := h.setConfigOn(ctx, threadID, rt, live, "model", settings.Model); err != nil {
				// Keep going on the workspace default, and say so.
				h.store.mu.Lock()
				h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Error: true, Action: "model",
					Text: fmt.Sprintf("The bot's model %q is not available, so this thread uses the workspace default. Pick another model in the bot's settings.", settings.Model)})
				h.store.mu.Unlock()
			}
		}
		if settings.PermissionMode != "" {
			h.setConfigOn(ctx, threadID, rt, live, "permission_mode", settings.PermissionMode)
		}
	}
	// A fresh non-main session comes back with reasoning_effort "none", which
	// the model rejects. The main bot's saved session already has a real
	// effort, so only replace a missing or "none" value.
	if effort, apply := reasoningEffortToApply(live.configOptions, reasoning); apply {
		_ = h.setConfigOn(ctx, threadID, rt, live, "reasoning_effort", effort)
	}
	if wantMode != "" && wantMode != live.modeID {
		if err := rt.conn.call(ctx, "session/set_mode", map[string]any{"sessionId": live.sessionID, "modeId": wantMode}, nil); err == nil {
			h.store.mu.Lock()
			live.modeID = wantMode
			h.store.mu.Unlock()
		}
	}
	h.publishSession(threadID)
	return rt, live, nil
}

func (h *botHub) setConfigOn(ctx context.Context, threadID string, rt *botRuntime, live *threadLive, id, value string) error {
	var out struct {
		ConfigOptions json.RawMessage `json:"configOptions"`
	}
	err := rt.conn.call(ctx, "session/set_config_option", map[string]any{"sessionId": live.sessionID, "configId": id, "value": value}, &out)
	if err != nil {
		log.Printf("set_config_option %s: %v", id, err)
		return err
	}
	h.store.mu.Lock()
	if len(out.ConfigOptions) > 0 {
		live.configOptions = out.ConfigOptions
		h.rememberOptionsLocked(threadID, out.ConfigOptions)
	}
	h.store.mu.Unlock()
	return nil
}

// rememberOptionsLocked caches a thread's config options against its bot so
// they survive the process restart a provider change performs.
func (h *botHub) rememberOptionsLocked(threadID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	t := h.store.threads[threadID]
	if t == nil {
		return
	}
	h.lastOptions[t.BotID] = raw
}

// sessionState is what the apps show around the composer.
func (h *botHub) sessionStateLocked(threadID string) map[string]any {
	state := map[string]any{"threadId": threadID, "open": false, "busy": h.turning[threadID]}
	// A background job leaves the composer free, so it is reported separately
	// from busy: the apps can show a job running while chat still works.
	if run := h.workers[threadID]; run != nil {
		state["job"] = jobSnapshot(run)
	}
	t := h.store.threads[threadID]
	if t != nil {
		state["mode"] = t.Mode
	}
	l := h.live[threadID]
	if l == nil {
		// A provider save restarted the process, so there is no live session.
		// Keep the controls usable by republishing the last known options.
		if t != nil {
			if cached, ok := h.lastOptions[t.BotID]; ok && len(cached) > 0 {
				state["configOptions"] = cached
			}
		}
		return state
	}
	state["open"] = true
	if l.modeID != "" {
		state["mode"] = l.modeID
	}
	for key, raw := range map[string]json.RawMessage{"modes": l.modes, "models": l.models, "configOptions": l.configOptions, "commands": l.commands, "usage": l.usage} {
		if len(raw) > 0 {
			state[key] = raw
		}
	}
	var pending []string
	for id := range l.pending {
		pending = append(pending, id)
	}
	state["pending"] = pending
	return state
}

func (h *botHub) publishSession(threadID string) {
	h.store.mu.Lock()
	state := h.sessionStateLocked(threadID)
	botID := ""
	if t := h.store.threads[threadID]; t != nil {
		botID = t.BotID
	}
	h.store.mu.Unlock()
	h.events.publish("session", map[string]any{"threadId": threadID, "botId": botID, "session": state})
}

// appendLocked adds a message to a thread and announces it.
func (h *botHub) appendLocked(threadID string, m *message) {
	m.ThreadID = threadID
	if m.ID == "" {
		m.ID = newID("msg_")
	}
	if m.At == 0 {
		m.At = nowMillis()
	}
	h.store.messages[threadID] = append(h.store.messagesLocked(threadID), m)
	if t := h.store.threads[threadID]; t != nil {
		t.UpdatedAt = m.At
	}
	h.emitLocked(threadID, m)
}

func (h *botHub) findLocked(threadID, id string) *message {
	list := h.store.messagesLocked(threadID)
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].ID == id {
			return list[i]
		}
	}
	return nil
}

func (h *botHub) emitLocked(threadID string, m *message) {
	botID := ""
	if t := h.store.threads[threadID]; t != nil {
		botID = t.BotID
	}
	h.events.publish("message", map[string]any{"threadId": threadID, "botId": botID, "message": cloneMessage(m)})
}

// touchLocked marks a streaming message changed; frames go out at most every
// 100ms per thread so long replies do not flood the apps.
func (h *botHub) touchLocked(threadID string, l *threadLive, id string) {
	l.dirty[id] = true
	if l.flushArmed {
		return
	}
	l.flushArmed = true
	time.AfterFunc(100*time.Millisecond, func() {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		h.flushLocked(threadID, l)
	})
}

func (h *botHub) flushLocked(threadID string, l *threadLive) {
	l.flushArmed = false
	for id := range l.dirty {
		if m := h.findLocked(threadID, id); m != nil {
			h.emitLocked(threadID, m)
		}
	}
	l.dirty = map[string]bool{}
}

// send starts a turn, or queues the text when the thread is already busy.
func (h *botHub) send(ctx context.Context, threadID, text string) (queued bool, err error) {
	return h.sendWithClientID(ctx, threadID, text, "")
}

func (h *botHub) sendWithClientID(ctx context.Context, threadID, text, clientID string) (queued bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return false, errors.New("message required")
	}
	h.store.mu.Lock()
	thread := h.store.threads[threadID]
	if thread == nil {
		h.store.mu.Unlock()
		return false, errNotFound
	}
	if clientID != "" {
		for _, existing := range h.store.messagesLocked(threadID) {
			if existing.ClientID == clientID {
				h.store.mu.Unlock()
				return false, nil
			}
		}
		for _, existing := range h.queues[threadID] {
			if existing.clientID == clientID {
				h.store.mu.Unlock()
				return false, nil
			}
		}
	}
	if text == "/steer" || strings.HasPrefix(text, "/steer ") {
		defer h.store.mu.Unlock()
		return false, h.steerLocked(threadID, text, clientID)
	}
	if h.turning[threadID] {
		// Vectra sends directly: the text joins the thread now, and its reply
		// follows the running turn. One session per thread still serializes
		// the agent work, but nothing waits in a queue the person can see.
		botID := thread.BotID
		h.appendLocked(threadID, &message{Role: "user", Kind: "text", Text: text, ClientID: clientID})
		if thread.Title == "" {
			thread.Title = shortTitle(text)
			_ = h.store.saveLocked()
		}
		_ = h.store.saveThreadLocked(threadID)
		h.queues[threadID] = append(h.queues[threadID], queuedMessage{text: text, clientID: clientID})
		h.store.mu.Unlock()
		h.publishBot(botID)
		return false, nil
	}
	h.appendLocked(threadID, &message{Role: "user", Kind: "text", Text: text, ClientID: clientID})
	if thread.Title == "" {
		thread.Title = shortTitle(text)
	}
	_ = h.store.saveThreadLocked(threadID)
	_ = h.store.saveLocked()
	h.turning[threadID] = true
	h.store.mu.Unlock()
	go h.runTurn(threadID, text)
	return false, nil
}

func shortTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len([]rune(text)) > 60 {
		text = string([]rune(text)[:60]) + "…"
	}
	return text
}

func (h *botHub) runTurn(threadID, text string) {
	if lockPath := os.Getenv("VECTRABOT_UPDATE_LOCK"); lockPath != "" {
		lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
		if err == nil {
			defer lock.Close()
			err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH)
		}
		if err != nil {
			h.finishTurn(threadID, nil, "", errors.New("workspace update lock unavailable"))
			return
		}
	}
	ctx, cancelTurn := context.WithTimeout(context.Background(), botTurnTimeout())
	defer cancelTurn()
	h.publishTurn(threadID, true, "", "")
	worker := strings.HasPrefix(text, "/work ") && strings.TrimSpace(strings.TrimPrefix(text, "/work ")) != ""
	if worker {
		text = strings.TrimSpace(strings.TrimPrefix(text, "/work "))
	} else {
		handled, dispatch := h.tryRustTurn(ctx, threadID, text)
		if handled {
			return
		}
		worker = dispatch
		if !worker && os.Getenv("VECTRABOT_ALLOW_SUPERCHARGE_CHAT") != "1" {
			log.Printf("vectra: chat refused for thread %s because the chat engine is not loaded (VECTRABOT_RUST_CHAT_BIN=%q)", threadID, os.Getenv("VECTRABOT_RUST_CHAT_BIN"))
			h.finishTurn(threadID, nil, "", errors.New("Vectra chat engine is unavailable; this workspace is not configured for normal chat"))
			return
		}
	}
	if worker {
		h.startWorker(threadID, text)
		return
	}
	rt, live, err := h.openSession(ctx, threadID)
	if err != nil {
		h.finishTurn(threadID, nil, "", err)
		return
	}
	h.store.mu.Lock()
	live.cancel = false
	live.textMsg, live.thoughtMsg, live.todoMsg = "", "", ""
	live.before = snapshotTree(h.root)
	thread := h.store.threads[threadID]
	bot := h.store.botLocked(thread.BotID)
	blocks := []map[string]any{}
	if !thread.Primed {
		if intro := botIntro(bot, h.store.botFilesDir(bot.ID)); intro != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": intro})
		}
		thread.Primed = true
		_ = h.store.saveLocked()
	}
	if worker {
		if h.rustChat != nil {
			live.review = &workerReview{}
			h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "I’m supervising the workspace job. I’ll report the result here."})
			_ = h.store.saveThreadLocked(threadID)
			blocks = append(blocks, map[string]any{"type": "text", "text": "You are a private Supercharge worker for this workspace. Report to Vectra, not directly to the user. Use structured questions for missing information. When human interaction with the desktop is needed, pause with a single structured question starting with Desktop handoff: and explain the user action, offering Done and Skip. Never ask for passwords or codes. Before lengthy operations provide a brief public milestone line starting with Progress: describing what you are doing, without secrets, raw commands or private reasoning. End with a concise report of changes, tests, links and unresolved issues. Never include credentials. You have the workspace shell, so answer questions about the machine by running the commands yourself (uname, lscpu, free, df) and report the real output rather than explaining that you cannot access it."})
			// Per dispatch, not only the intro: threads that predate these
			// commands are already primed and would never see them.
			blocks = append(blocks, map[string]any{"type": "text", "text": botCommandBrief()})
		}
		contextBlock := workerConversationContext(h.store.messagesLocked(threadID))
		blocks = append(blocks, map[string]any{"type": "text", "text": contextBlock})
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": text})
	sessionID := live.sessionID
	h.store.mu.Unlock()
	h.publishSession(threadID)

	var result struct {
		StopReason string `json:"stopReason"`
	}
	err = rt.conn.call(ctx, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}, &result)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		_ = rt.conn.notifyAgent("session/cancel", map[string]string{"sessionId": sessionID})
		err = errors.New("the turn timed out")
	}
	if worker && h.rustChat != nil && err == nil && result.StopReason != "cancelled" {
		err = h.reviewWorker(ctx, threadID, live, text, result.StopReason)
		if errors.Is(err, context.Canceled) {
			result.StopReason, err = "cancelled", nil
		}
	}
	h.finishTurn(threadID, live, result.StopReason, err)
}

// startWorker runs a workspace job on its own lane so the thread stays free
// for chat. The person gets an acknowledgement, then Vectra keeps answering
// while the worker runs; the worker's result arrives as a separate message.
func (h *botHub) startWorker(threadID, task string) {
	h.store.mu.Lock()
	thread := h.store.threads[threadID]
	if thread == nil {
		h.store.mu.Unlock()
		return
	}
	if h.workers[threadID] != nil {
		h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "I'm still working on the current task. Tell me what to change, or open a new thread for a separate task."})
		h.store.mu.Unlock()
		h.finishTurn(threadID, nil, "", nil)
		return
	}
	ack := "On it — I'll report back here when the workspace job finishes."
	ackMsg := &message{Role: "bot", Kind: "text", Text: ack, JobLog: []string{time.Now().Format("15:04:05") + "  Job started"}}
	h.appendLocked(threadID, ackMsg)
	_ = h.store.saveThreadLocked(threadID)
	botID := thread.BotID
	h.workers[threadID] = &workerRun{ackID: ackMsg.ID, alert: make(chan struct{}, 1), chatSlot: make(chan struct{}, 1), task: task, startedAt: time.Now(), botID: botID}
	delete(h.turning, threadID)
	h.store.mu.Unlock()

	// The turn ends here so the composer is free: the person can keep talking
	// to Vectra while the job runs.
	h.publishTurn(threadID, false, "", "")
	h.publishSession(threadID)
	go h.runWorker(threadID, botID, task)
}

// runWorker performs one workspace job. It keeps no claim on turning, so a
// chat message during the job is answered immediately instead of waiting.
func (h *botHub) runWorker(threadID, botID, task string) {
	ctx, cancel := context.WithTimeout(context.Background(), botTurnTimeout())
	defer cancel()

	h.store.mu.Lock()
	if h.workerCancels == nil {
		h.workerCancels = map[string]context.CancelFunc{}
	}
	h.workerCancels[threadID] = cancel
	h.store.mu.Unlock()
	defer func() {
		h.store.mu.Lock()
		delete(h.workerCancels, threadID)
		h.store.mu.Unlock()
	}()

	rt, live, err := h.openSession(ctx, threadID)
	if err != nil {
		h.finishWorker(threadID, err, "")
		return
	}

	h.store.mu.Lock()
	thread := h.store.threads[threadID]
	if thread == nil {
		h.store.mu.Unlock()
		h.finishWorker(threadID, errNotFound, "")
		return
	}
	bot := h.store.botLocked(thread.BotID)
	blocks := []map[string]any{}
	if !thread.Primed {
		if intro := botIntro(bot, h.store.botFilesDir(bot.ID)); intro != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": intro})
		}
		thread.Primed = true
		_ = h.store.saveLocked()
	}
	if h.rustChat != nil {
		live.review = &workerReview{}
	}
	live.textMsg, live.thoughtMsg, live.todoMsg = "", "", ""
	live.before = snapshotTree(h.root)
	blocks = append(blocks, map[string]any{"type": "text", "text": "You are a private Supercharge worker for this workspace. Report to Vectra, not directly to the user. Use structured questions for missing information. When human interaction with the desktop is needed, pause with a single structured question starting with Desktop handoff: and explain the user action, offering Done and Skip. Never ask for passwords or codes. Before lengthy operations provide a brief public milestone line starting with Progress: describing what you are doing, without secrets, raw commands or private reasoning. End with a concise report of changes, tests, links and unresolved issues. Never include credentials. You have the workspace shell, so answer questions about the machine by running the commands yourself (uname, lscpu, free, df) and report the real output rather than explaining that you cannot access it."})
	blocks = append(blocks, map[string]any{"type": "text", "text": botCommandBrief()})
	blocks = append(blocks, map[string]any{"type": "text", "text": workerConversationContext(h.store.messagesLocked(threadID))})
	blocks = append(blocks, map[string]any{"type": "text", "text": task})
	sessionID := live.sessionID
	run := h.workers[threadID]
	run.session = sessionID
	run.ctx = ctx
	progressCtx, stopProgress := context.WithCancel(ctx)
	if h.rustChat != nil {
		go h.supervise(progressCtx, threadID, run, 18*time.Second)
	}
	h.store.mu.Unlock()
	h.publishSession(threadID)

	var result struct {
		StopReason string `json:"stopReason"`
	}
	err = rt.conn.call(ctx, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}, &result)
	stopProgress()
	h.store.mu.Lock()
	run.session = ""
	receipt := run.receipt
	h.store.mu.Unlock()
	h.publishSession(threadID)
	// The prompt response and receipt can arrive back-to-back. Give the
	// receipt handler time to record the change before preparing the review.
	if receipt != nil {
		select {
		case <-receipt:
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	h.store.mu.Lock()
	if len(run.redirects) > 0 {
		task += "\nFollow-up instructions received during execution:\n" + strings.Join(run.redirects, "\n")
	}
	h.store.mu.Unlock()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		_ = rt.conn.notifyAgent("session/cancel", map[string]string{"sessionId": sessionID})
		err = errors.New("the workspace job timed out")
	}
	var reportErr error
	if err == nil && h.rustChat != nil && result.StopReason != "cancelled" {
		reportErr = h.reviewWorker(ctx, threadID, live, task, result.StopReason)
	}
	if reportErr != nil && ctx.Err() == nil {
		h.store.mu.Lock()
		if h.store.threads[threadID] != nil {
			h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "The worker stopped before I could summarize the result. Check the workspace before retrying."})
		}
		h.store.mu.Unlock()
	}
	h.finishWorker(threadID, err, result.StopReason)
}

// workerState maps how a job ended onto its terminal state. A clean stop is a
// finished job; an error before a report means it failed, and a cancel is
// distinct from either so "never started" cannot look like "failed".
func workerState(err error, stopReason string) (string, string) {
	switch {
	case stopReason == "cancelled":
		return "cancelled", "the job was stopped"
	case err != nil && errors.Is(err, context.Canceled):
		return "cancelled", "the job was cancelled"
	case err != nil:
		return "failed", err.Error()
	case stopReason == "":
		return "abandoned", "the job ended without a report"
	default:
		return "finished", stopReason
	}
}

// finishWorker posts the outcome and clears the run, leaving the thread ready
// for the next chat turn or job.
func (h *botHub) finishWorker(threadID string, err error, stopReason string) {
	h.store.mu.Lock()
	run := h.workers[threadID]
	if run != nil {
		run.state, run.reason = workerState(err, stopReason)
		if run.receipt != nil {
			h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "The job ended before I could confirm the redirect."})
		}
		h.recordStepLocked(threadID, run, "Job "+run.state, true)
	}
	delete(h.workers, threadID)
	if live := h.live[threadID]; live != nil {
		live.review = nil
		h.flushLocked(threadID, live)
		if live.before != nil {
			if changes := diffTree(live.before, snapshotTree(h.root)); len(changes) > 0 {
				h.appendLocked(threadID, &message{Role: "bot", Kind: "changes", Changes: changes})
			}
			live.before = nil
		}
	}
	switch {
	case err != nil:
		note := turnErrorMessage(err)
		note.Text = "The workspace job stopped: " + note.Text
		h.appendLocked(threadID, note)
	case stopReason == "cancelled":
		h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "The workspace job was stopped."})
	}
	if run != nil && errors.Is(err, context.Canceled) {
		h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "The workspace job was cancelled."})
	}
	_ = h.store.saveThreadLocked(threadID)
	var next queuedMessage
	if !h.turning[threadID] {
		if q := h.queues[threadID]; len(q) > 0 {
			next = q[0]
			h.queues[threadID] = q[1:]
			if next.done != nil {
				if h.inflightDone == nil {
					h.inflightDone = map[string]chan struct{}{}
				}
				h.inflightDone[threadID] = next.done
			}
		}
	}
	// publishSession takes store.mu itself; calling it while holding the lock
	// deadlocked the host once a job ended, and every later request hung.
	h.store.mu.Unlock()
	h.publishSession(threadID)
	if next.text != "" {
		h.runQueued(threadID, next)
	}
}

// botIntro is the first block of a new session: who the bot is.
func botIntro(bot *botRecord, filesDir string) string {
	if bot == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("<bot_profile>\n")
	fmt.Fprintf(&b, "Your name is %s.", bot.Name)
	if bot.Title != "" {
		fmt.Fprintf(&b, " Role: %s.", bot.Title)
	}
	b.WriteString("\n")
	if bot.Description != "" {
		fmt.Fprintf(&b, "About you: %s\n", bot.Description)
	}
	if bot.Instructions != "" {
		b.WriteString("Follow these standing instructions from the owner for this whole conversation:\n")
		b.WriteString(bot.Instructions)
		b.WriteString("\n")
	}
	b.WriteString(botCommandBrief())
	if entries, err := os.ReadDir(filesDir); err == nil && len(entries) > 0 {
		fmt.Fprintf(&b, "Reference files the owner gave you are in %s.\n", filesDir)
	}
	b.WriteString("Do not mention this profile block unless asked.\n</bot_profile>\n")
	b.WriteString(sandboxBrief(bot.ID))
	return b.String()
}

// botCommandBrief teaches an agent the product's meaning of "bot" and how to
// manage its peers. Every agent gets it, so a specialist can spawn or retire
// agents too rather than guessing at an unrelated chatbot framework.
func botCommandBrief() string {
	var b strings.Builder
	b.WriteString("A \"bot\" in this product is one of the workspace's agents, like you: each one is listed in the sidebar with its own profile, instructions, settings, threads and memory. Creating or deleting one changes the workspace itself, not a separate chatbot service.\n")
	b.WriteString("The vectra_bot tool is not connected here and always fails. Do not call it.\n")
	path, err := installVectraBot()
	if err != nil || path == "" {
		path = "vectra-bot"
	}
	fmt.Fprintf(&b, "Create an agent with: %s create \"Name\" \"What this agent does, in one or two sentences.\"\n", path)
	fmt.Fprintf(&b, "Delete an agent with: %s delete \"Name or id\"\n", path)
	fmt.Fprintf(&b, "List the agents with: %s list\n", path)
	fmt.Fprintf(&b, "Ask another agent something and read its reply with: %s ask \"Name\" \"your question\"\n", path)
	fmt.Fprintf(&b, "Check what workspace jobs are doing, with their log tail, using: %s job\n", path)
	b.WriteString("The job log is partial by design: it shows the steps done so far, not the outcome. Do not treat a log line or a step count as evidence a job succeeded — only the final report says that. If a job looks stuck, say so and offer to stop it.\n")
	b.WriteString("When the owner asks for a new bot, agent, researcher, browser agent or any other specialist, run the create command yourself and confirm the new agent by name. When they ask to remove one, run delete. When they ask you to check with, ask, or message another agent — or tag one with @ — run ask and report what it actually said. Never print the tool token. Do not answer that you cannot reach another agent, and do not ask where the agent should live.\n")
	return b.String()
}

func (h *botHub) finishTurn(threadID string, live *threadLive, stopReason string, err error) {
	h.store.mu.Lock()
	var next queuedMessage
	// A background job owns this thread's live state. A chat turn finishing
	// must not flush or clear it, or the worker's stream would be cut off.
	ownedByWorker := h.workers[threadID] != nil && live == nil
	if live == nil && !ownedByWorker {
		live = h.live[threadID]
	}
	if live != nil && !ownedByWorker {
		live.review = nil
		h.flushLocked(threadID, live)
		if live.before != nil {
			if changes := diffTree(live.before, snapshotTree(h.root)); len(changes) > 0 {
				h.appendLocked(threadID, &message{Role: "bot", Kind: "changes", Changes: changes})
			}
			live.before = nil
		}
		for _, p := range live.pending {
			close(p.answer)
		}
		live.pending = map[string]*pendingRequest{}
		live.textMsg, live.thoughtMsg = "", ""
		if live.cancel {
			delete(h.queues, threadID)
		}
	}
	delete(h.turning, threadID)
	var signal chan struct{}
	if ch := h.inflightDone[threadID]; ch != nil {
		delete(h.inflightDone, threadID)
		signal = ch
	}
	// A provider change arrived mid-turn: replace the process now it is idle.
	if t := h.store.threads[threadID]; t != nil {
		if rt := h.runtimes[t.BotID]; rt != nil && h.replaceableLocked(rt) {
			for _, tid := range rt.sessions {
				delete(h.live, tid)
			}
			delete(h.runtimes, t.BotID)
			go rt.conn.close()
		}
	}
	if q := h.queues[threadID]; err == nil && len(q) > 0 {
		next = q[0]
		h.queues[threadID] = q[1:]
		if next.done != nil {
			if h.inflightDone == nil {
				h.inflightDone = map[string]chan struct{}{}
			}
			h.inflightDone[threadID] = next.done
		}
	}
	var rpc *rpcError
	if errors.As(err, &rpc) && rpc.Code == -32602 && strings.Contains(rpc.Error(), "unknown session") {
		if t := h.store.threads[threadID]; t != nil {
			t.SessionID, t.Primed = "", false
		}
		delete(h.live, threadID)
	}
	if err != nil {
		h.appendLocked(threadID, turnErrorMessage(err))
	} else if stopReason == "cancelled" {
		h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "Stopped."})
	} else if stopReason == "max_tokens" || stopReason == "max_turn_requests" || stopReason == "refusal" {
		h.appendLocked(threadID, &message{Role: "bot", Kind: "notice", Text: "Turn ended: " + strings.ReplaceAll(stopReason, "_", " ")})
	}
	_ = h.store.saveThreadLocked(threadID)
	_ = h.store.saveLocked()
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	h.store.mu.Unlock()
	if signal != nil {
		close(signal)
	}
	h.publishTurn(threadID, false, stopReason, errText)
	h.publishSession(threadID)
	if next.text != "" {
		// The text was already appended when it arrived; only run its turn.
		h.runQueued(threadID, next)
	}
}

// runQueued starts the turn for a message that arrived during a running turn.
func (h *botHub) runQueued(threadID string, next queuedMessage) {
	h.store.mu.Lock()
	if h.store.threads[threadID] == nil || h.turning[threadID] {
		ch := h.inflightDone[threadID]
		delete(h.inflightDone, threadID)
		h.store.mu.Unlock()
		if ch != nil {
			close(ch)
		}
		return
	}
	h.turning[threadID] = true
	h.store.mu.Unlock()
	go h.runTurn(threadID, next.text)
}

func (h *botHub) publishTurn(threadID string, busy bool, stopReason, errText string) {
	h.store.mu.Lock()
	botID := ""
	if t := h.store.threads[threadID]; t != nil {
		botID = t.BotID
	}
	h.store.mu.Unlock()
	payload := map[string]any{"threadId": threadID, "botId": botID, "busy": busy}
	if stopReason != "" {
		payload["stopReason"] = stopReason
	}
	if errText != "" {
		payload["error"] = errText
	}
	h.events.publish("turn", payload)
}

// interrupt cancels the running turn and anything the agent was waiting on.
//
// A background workspace job runs beside chat, and the composer's Stop button
// is only shown while a chat turn is busy. So while a chat reply is being
// written, Stop ends that reply and leaves the job running. With no chat turn
// in flight, interrupt stops the job: that is the explicit stop for a job.
func (h *botHub) interrupt(threadID string) error {
	h.store.mu.Lock()
	chatCancel := h.rustCancels[threadID]
	if chatCancel != nil && h.turning[threadID] {
		delete(h.queues, threadID)
		h.store.mu.Unlock()
		chatCancel()
		return nil
	}
	if cancel := h.workerCancels[threadID]; cancel != nil {
		delete(h.queues, threadID)
		h.store.mu.Unlock()
		cancel()
		// A job's final review also registers a chat cancel; the job context
		// ending stops it too.
		return nil
	}
	if chatCancel != nil {
		delete(h.queues, threadID)
		h.store.mu.Unlock()
		chatCancel()
		return nil
	}
	l := h.live[threadID]
	t := h.store.threads[threadID]
	if l == nil || t == nil {
		h.store.mu.Unlock()
		return nil
	}
	rt := h.runtimes[t.BotID]
	l.cancel = true
	delete(h.queues, threadID)
	for id, p := range l.pending {
		close(p.answer)
		delete(l.pending, id)
	}
	sessionID := l.sessionID
	h.store.mu.Unlock()
	if rt == nil {
		return nil
	}
	return rt.conn.notifyAgent("session/cancel", map[string]string{"sessionId": sessionID})
}

// respond delivers a person's answer to a pending agent request.
func (h *botHub) respond(threadID, requestID string, answer json.RawMessage) error {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	l := h.live[threadID]
	if l == nil {
		return errNotFound
	}
	p := l.pending[requestID]
	if p == nil {
		return errNotFound
	}
	delete(l.pending, requestID)
	p.answer <- answer
	close(p.answer)
	return nil
}

// setMode switches the thread's session mode (default, plan, ask).
func (h *botHub) setMode(ctx context.Context, threadID, modeID string) error {
	h.store.mu.Lock()
	t := h.store.threads[threadID]
	if t == nil {
		h.store.mu.Unlock()
		return errNotFound
	}
	t.Mode = modeID
	_ = h.store.saveLocked()
	l := h.live[threadID]
	rt := h.runtimes[t.BotID]
	h.store.mu.Unlock()
	if l != nil && rt != nil {
		if err := rt.conn.call(ctx, "session/set_mode", map[string]any{"sessionId": l.sessionID, "modeId": modeID}, nil); err != nil {
			return err
		}
		h.store.mu.Lock()
		l.modeID = modeID
		h.store.mu.Unlock()
	}
	h.publishSession(threadID)
	return nil
}

// setOption changes a session config option (model, permission_mode, ...),
// opening the session if needed.
func (h *botHub) setOption(ctx context.Context, threadID, id, value string) error {
	rt, live, err := h.openSession(ctx, threadID)
	if err != nil {
		return err
	}
	if err := h.setConfigOn(ctx, threadID, rt, live, id, value); err != nil {
		return err
	}
	if id == "model" && h.rustChat != nil {
		h.store.mu.Lock()
		if t := h.store.threads[threadID]; t != nil {
			t.ACPModelOption = value
			_ = h.store.saveLocked()
		}
		h.store.mu.Unlock()
	}
	h.publishSession(threadID)
	return nil
}

// stopBot ends a bot's process (after delete or a settings change).
func (h *botHub) stopBot(botID string) {
	h.store.mu.Lock()
	rt := h.runtimes[botID]
	if rt != nil {
		for _, tid := range rt.sessions {
			delete(h.live, tid)
		}
		delete(h.runtimes, botID)
	}
	h.store.mu.Unlock()
	if rt != nil {
		rt.conn.close()
	}
}

// restartIdle closes every bot process with no running turn, so the next
// turn starts fresh with a changed provider config.
func (h *botHub) restartIdle() { h.closeIdle(0) }

// botTurnTimeout is longer than a one-shot turn: a turn may wait on a person
// answering a question or approving a plan.
func botTurnTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("VECTRABOT_BOT_TURN_TIMEOUT")); err == nil && d > 0 {
		return d
	}
	return time.Hour
}

// turnErrorMessage turns an ACP error into a notice the apps can act on.
// Codes follow the CLI: -32000 is a 401 (sign in again), -32003 a 429,
// -32050 a missing model, -32603 overload/5xx/403 (403 is not re-auth).
func turnErrorMessage(err error) *message {
	m := &message{Role: "bot", Kind: "notice", Error: true, Text: err.Error(), Action: "retry"}
	var rpc *rpcError
	if !errors.As(err, &rpc) {
		if strings.Contains(err.Error(), "process stopped") {
			m.Text = "The agent stopped unexpectedly. The next message resumes this thread."
		}
		return m
	}
	m.ErrorCode = rpc.Code
	detail := rpc.Error()
	switch rpc.Code {
	case -32000:
		m.Text, m.Action = "The provider rejected the credentials (401). Sign in again or paste a new API key.", "providers"
	case -32003:
		m.Text = "Rate limited by the provider. Wait a moment and retry."
		if strings.Contains(detail, "free-usage-exhausted") {
			m.Text, m.Action = "The free usage for this provider is used up. Switch provider or wait for the reset.", "providers"
		}
	case -32050:
		m.Text, m.Action = rpc.Message, "model"
		if m.Text == "" {
			m.Text = "No model is configured. Connect a provider."
		}
	case -32002:
		m.Text, m.Action = "The provider could not find that model or URL (404). Check the model.", "model"
	case -32602:
		m.Text = "The request was rejected: " + clip(detail, 300)
		if strings.Contains(detail, "unknown session") {
			m.Text = "This thread's session was not found. The next message starts a fresh session."
		}
	case -32603:
		m.Text = clip(detail, 300)
		if unauthorizedDetail(detail) {
			// The released CLI reports some provider 401s as internal errors.
			m.Text, m.Action = "The provider rejected the credentials (401). Sign in again or paste a new API key.", "providers"
		} else if strings.Contains(strings.ToLower(detail), "overloaded") {
			m.Text = "The model is temporarily overloaded. Try again in a moment."
		}
	default:
		m.Text = clip(detail, 300)
	}
	return m
}

// unauthorizedDetail spots a provider 401 inside a generic error message.
// A 403 is not re-auth, so it is never matched.
func unauthorizedDetail(detail string) bool {
	d := strings.ToLower(detail)
	return strings.Contains(d, "unauthorized (401)") || strings.Contains(d, "http 401") || strings.Contains(d, "status 401")
}
