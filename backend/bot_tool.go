package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// toolTokenPath is a file only processes inside the sandbox can read. Chief
// sends it when creating another bot. It is not the workspace session token.
func toolTokenPath() string {
	if p := strings.TrimSpace(os.Getenv("VECTRABOT_TOOL_TOKEN_FILE")); p != "" {
		return p
	}
	dir := "/home/user/.vectrabot"
	if s := strings.TrimSpace(os.Getenv("VECTRABOT_SESSION_FILE")); s != "" {
		dir = filepath.Dir(s)
	}
	return filepath.Join(dir, "bot-tool-token")
}

func ensureToolToken() (string, error) {
	path := toolTokenPath()
	if raw, err := os.ReadFile(path); err == nil {
		token := strings.TrimSpace(string(raw))
		if token != "" {
			return token, nil
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}

func (h *botHub) serveToolBots(w http.ResponseWriter, r *http.Request) {
	token, err := ensureToolToken()
	if err != nil || !tokenMatches(r.Header.Get("X-Vectrabot-Tool"), token) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("job") != "" {
		h.jobStatusForTool(w, r)
		return
	}
	if r.Method == http.MethodGet {
		h.store.mu.Lock()
		defer h.store.mu.Unlock()
		var bots []map[string]any
		for _, b := range h.store.bots {
			bots = append(bots, map[string]any{"id": b.ID, "name": b.Name, "title": b.Title, "instructions": b.Instructions, "main": b.Main})
		}
		writeJSON(w, http.StatusOK, map[string]any{"bots": bots})
		return
	}
	if r.Method == http.MethodDelete {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		reason, code := h.deleteBotForTool(id)
		if code != http.StatusOK {
			writeJSON(w, code, map[string]string{"error": reason})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
		return
	}
	if r.Method == http.MethodPost && r.URL.Query().Get("remember") != "" {
		h.rememberForTool(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Query().Get("to") != "" {
		h.askPeer(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	// Query parameters keep the shell helper free of a JSON encoder, which the
	// sandbox image does not ship. A JSON body still works for other callers.
	name, instructions := strings.TrimSpace(r.URL.Query().Get("name")), r.URL.Query().Get("instructions")
	if name == "" {
		var body struct {
			Name         string `json:"name"`
			Instructions string `json:"instructions"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		name, instructions = strings.TrimSpace(body.Name), body.Instructions
	}
	if name == "" || len(name) > 80 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must be 1–80 characters"})
		return
	}
	h.store.mu.Lock()
	bot := h.store.createLocked(name, instructions, "")
	bot.Settings.PermissionMode = "always-approve"
	bot.Settings.Model = configuredDefaultModel()
	err = h.store.saveLocked()
	id, botName := bot.ID, bot.Name
	h.store.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the bot"})
		return
	}
	h.publishBot(id)
	writeJSON(w, http.StatusOK, map[string]any{"bot": map[string]string{"id": id, "name": botName}})
}

// maxMemories bounds the notes an agent keeps, so a long-running workspace
// cannot grow the system prompt without limit.
const maxMemories = 40

// rememberForTool saves a standing correction to the calling agent's profile.
// The agent needs a bot id because the tool is called by whichever agent is
// running; without one it records against the main agent, which is the one
// that normally holds workspace-wide corrections.
func (h *botHub) rememberForTool(w http.ResponseWriter, r *http.Request) {
	note := strings.TrimSpace(r.URL.Query().Get("remember"))
	if note == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "remember is required"})
		return
	}
	if len(note) > 2000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "keep a note under 2000 characters"})
		return
	}
	who := strings.TrimSpace(r.URL.Query().Get("bot"))
	h.store.mu.Lock()
	var bot *botRecord
	for _, b := range h.store.bots {
		if who != "" && (strings.EqualFold(b.ID, who) || strings.EqualFold(b.Name, who)) {
			bot = b
			break
		}
	}
	if bot == nil {
		for _, b := range h.store.bots {
			if b.Main {
				bot = b
				break
			}
		}
	}
	if bot == nil {
		h.store.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no agent to remember this"})
		return
	}
	for _, existing := range bot.Memories {
		if strings.EqualFold(existing, note) {
			name := bot.Name
			h.store.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"bot": name, "remembered": note, "already": true})
			return
		}
	}
	bot.Memories = append(bot.Memories, note)
	if len(bot.Memories) > maxMemories {
		bot.Memories = bot.Memories[len(bot.Memories)-maxMemories:]
	}
	bot.UpdatedAt = time.Now().UnixMilli()
	err := h.store.saveLocked()
	name := bot.Name
	id := bot.ID
	h.store.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save that note"})
		return
	}
	h.publishBot(id)
	writeJSON(w, http.StatusOK, map[string]any{"bot": name, "remembered": note})
}

// jobStatusForTool reports whether a workspace job is running, what it is
// doing, and its log tail. Reading is cheap and never starts work, so an agent
// can check progress without dispatching anything.
func (h *botHub) jobStatusForTool(w http.ResponseWriter, r *http.Request) {
	who := strings.TrimSpace(r.URL.Query().Get("job"))
	if who == "all" {
		who = ""
	}
	tail := 40
	if v := strings.TrimSpace(r.URL.Query().Get("lines")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= maxJobLogLines {
			tail = n
		}
	}
	h.store.mu.Lock()
	var out []map[string]any
	for tid, run := range h.workers {
		thread := h.store.threads[tid]
		if thread == nil {
			continue
		}
		bot := h.store.botLocked(thread.BotID)
		name := ""
		if bot != nil {
			name = bot.Name
		}
		if who != "" && !strings.EqualFold(thread.BotID, who) && !strings.EqualFold(name, who) {
			continue
		}
		log := run.lines
		if len(log) > tail {
			log = log[len(log)-tail:]
		}
		out = append(out, map[string]any{
			"bot":       name,
			"threadId":  tid,
			"state":     "running",
			"task":      run.task,
			"startedAt": run.startedAt.UnixMilli(),
			"steps":     len(run.lines),
			"log":       log,
		})
	}
	h.store.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

// askPeer sends a line to another bot's thread and returns that bot's reply.
// This is the cross-bot messaging an agent has no other way to reach: it
// posts into the peer's own thread, so the answer is real conversation, not a
// paraphrase, and both sides keep a transcript of it.
func (h *botHub) askPeer(w http.ResponseWriter, r *http.Request) {
	to := strings.TrimSpace(r.URL.Query().Get("to"))
	message := strings.TrimSpace(r.URL.Query().Get("message"))
	if message == "" {
		message = strings.TrimSpace(r.FormValue("text"))
	}
	if to == "" || message == "" || len(message) > 8*1024 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "to and message are required"})
		return
	}
	h.store.mu.Lock()
	var peer *botRecord
	for _, b := range h.store.bots {
		if strings.EqualFold(b.ID, to) || strings.EqualFold(b.Name, to) {
			peer = b
			break
		}
	}
	if peer == nil {
		h.store.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no bot named " + to})
		return
	}
	threadID := peer.ThreadID
	if threadID == "" {
		threadID = h.store.newThreadLocked(peer, "").ID
	}
	peerName := peer.Name
	h.store.mu.Unlock()

	reply, err := h.askPeerTurn(threadID, message)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": peerName, "threadId": threadID, "reply": reply})
}

// askPeerTurn posts into the peer's thread and waits for its answer. It runs
// the same turn machinery the apps use, so the peer's reply is saved in its
// own transcript and streamed to anyone watching that thread.
func (h *botHub) askPeerTurn(threadID, text string) (string, error) {
	h.store.mu.Lock()
	if h.turning[threadID] || h.workers[threadID] != nil {
		// The peer is in a turn or a workspace job. Keep the message on the
		// same queue the composer uses and deliver it when that work finishes
		// instead of failing the call.
		h.appendLocked(threadID, &message{Role: "user", Kind: "text", Text: text})
		if thread := h.store.threads[threadID]; thread != nil && thread.Title == "" {
			thread.Title = shortTitle(text)
		}
		_ = h.store.saveThreadLocked(threadID)
		done := make(chan struct{})
		h.queues[threadID] = append(h.queues[threadID], queuedMessage{text: text, done: done})
		before := len(h.store.messagesLocked(threadID))
		h.store.mu.Unlock()
		return h.waitQueuedPeerReply(threadID, before, done)
	}
	h.turning[threadID] = true
	before := len(h.store.messagesLocked(threadID))
	h.store.mu.Unlock()

	h.runTurn(threadID, text)
	return h.peerReplyAfter(threadID, before)
}

// waitQueuedPeerReply blocks until the queued turn finishes, then reads the
// reply that turn wrote.
func (h *botHub) waitQueuedPeerReply(threadID string, before int, done chan struct{}) (string, error) {
	timer := time.NewTimer(botTurnTimeout())
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		return "", errors.New("that bot did not answer")
	}
	return h.peerReplyAfter(threadID, before)
}

func (h *botHub) peerReplyAfter(threadID string, before int) (string, error) {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	list := h.store.messagesLocked(threadID)
	var reply string
	if before < 0 {
		before = 0
	}
	if before > len(list) {
		before = len(list)
	}
	for _, m := range list[before:] {
		if m.Role == "bot" && (m.Kind == "text" || m.Kind == "notice") {
			reply = m.Text
		}
	}
	if strings.TrimSpace(reply) == "" {
		return "", errors.New("that bot did not answer")
	}
	return reply, nil
}

func (h *botHub) deleteBotForTool(id string) (string, int) {
	h.store.mu.Lock()
	if id == "" {
		h.store.mu.Unlock()
		return "id or name required", http.StatusBadRequest
	}
	bot := h.store.botLocked(id)
	if bot == nil {
		for _, b := range h.store.bots {
			if strings.EqualFold(b.Name, id) {
				bot = b
				break
			}
		}
	}
	if bot == nil {
		h.store.mu.Unlock()
		return "no bot named " + id, http.StatusNotFound
	}
	target := bot.ID
	err := h.store.deleteLocked(target)
	h.store.mu.Unlock()
	switch {
	case errors.Is(err, errMainBot), errors.Is(err, errLastBot):
		return err.Error(), http.StatusConflict
	case err != nil:
		return "could not delete the bot", http.StatusInternalServerError
	}
	h.stopBot(target)
	if h.routines != nil {
		h.routines.removeBot(target)
	}
	h.events.publish("bot.deleted", map[string]any{"botId": target})
	return "", http.StatusOK
}

// installVectraBot writes a command Chief can run to create, list or delete
// bots. The command reads the tool token itself, so the chat never has to
// print it.
func installVectraBot() (string, error) {
	if _, err := ensureToolToken(); err != nil {
		return "", err
	}
	dir := filepath.Dir(toolTokenPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "vectra-bot")
	script := "#!/bin/sh\nset -eu\nTOKEN=$(cat " + shellQuote(toolTokenPath()) + ")\nURL=http://127.0.0.1:8790/v1/bots/tool\n" +
		vectraDesktopShell() +
		"if [ \"${1:-}\" = list ]; then\n  curl -sS -H \"X-Vectrabot-Tool: $TOKEN\" \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" = delete ] || [ \"${1:-}\" = remove ]; then\n" +
		"  if [ -z \"${2:-}\" ]; then echo 'use: vectra-bot delete \"Name or id\"' >&2; exit 2; fi\n" +
		"  curl -sS -X DELETE -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"id=$2\" -G \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" = ask ] || [ \"${1:-}\" = message ]; then\n" +
		"  if [ -z \"${2:-}\" ] || [ -z \"${3:-}\" ]; then echo 'use: vectra-bot ask \"Name\" \"question\"' >&2; exit 2; fi\n" +
		"  curl -sS -X POST -G -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"to=$2\" --data-urlencode \"message=$3\" \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" = job ] || [ \"${1:-}\" = status ]; then\n" +
		"  curl -sS -G -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"job=${2:-all}\" \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" = remember ] || [ \"${1:-}\" = learn ]; then\n" +
		"  if [ -z \"${2:-}\" ]; then echo 'use: vectra-bot remember \"the correction\"' >&2; exit 2; fi\n" +
		"  curl -sS -X POST -G -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"remember=$2\" --data-urlencode \"bot=${VECTRABOT_BOT_ID:-}\" \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" != create ] || [ -z \"${2:-}\" ]; then\n  echo 'use: vectra-bot list | create \"Name\" \"What it does\" | delete \"Name\" | ask \"Name\" \"question\" | remember \"correction\" | job [name|all] | desktop click|move|drag|scroll|type|key|screenshot' >&2\n  exit 2\nfi\n" +
		"curl -sS -X POST -G -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"name=$2\" --data-urlencode \"instructions=${3:-}\" \"$URL\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		return "", err
	}
	return path, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// vectraDesktopShell is the vectra-bot desktop subcommand. It drives the
// DISPLAY this bot's worker already set, with xdotool for the pointer and
// keys and scrot, import, or the desktop sidecar for a screenshot.
func vectraDesktopShell() string {
	return `if [ "${1:-}" = desktop ]; then
  shift
  # X clients fail unless XAUTHORITY names the desktop's cookie. Prefer this
  # bot's runtime file, then the shared runtime, then the home cookie.
  if [ -z "${XAUTHORITY:-}" ]; then
    bot_id="${VECTRABOT_BOT_ID:-${SUPERAGENT_DESKTOP_BOT_ID:-}}"
    if [ -n "$bot_id" ] && [ -f "/tmp/supercharge-browser/bots/${bot_id}/Xauthority" ]; then
      XAUTHORITY="/tmp/supercharge-browser/bots/${bot_id}/Xauthority"
    elif [ -f /tmp/supercharge-browser/Xauthority ]; then
      XAUTHORITY=/tmp/supercharge-browser/Xauthority
    elif [ -n "${HOME:-}" ] && [ -f "${HOME}/.Xauthority" ]; then
      XAUTHORITY="${HOME}/.Xauthority"
    fi
    if [ -n "${XAUTHORITY:-}" ]; then
      export XAUTHORITY
    fi
  fi
  if [ -n "${DISPLAY:-}" ]; then
    display="$DISPLAY"
  else
    display=":99"
    bot_id="${VECTRABOT_BOT_ID:-${SUPERAGENT_DESKTOP_BOT_ID:-}}"
    slotfile="/tmp/supercharge-browser/bots/${bot_id}/slot"
    if [ -n "$bot_id" ] && [ -f "$slotfile" ]; then
      slot=$(tr -cd '0-9' < "$slotfile")
      case "$slot" in
        ''|0*) ;;
        *)
          if [ "$slot" -ge 1 ] && [ "$slot" -le 300 ]; then
            display=":$((99 + slot))"
          fi
          ;;
      esac
    fi
  fi
  action="${1:-}"
  is_uint() { case "${1:-}" in ''|*[!0-9]*) return 1 ;; esac; }
  case "$action" in
    click)
      x="${2:-}"; y="${3:-}"; button="${4:-left}"
      is_uint "$x" && is_uint "$y" || { echo 'use: vectra-bot desktop click <x> <y> [left|right|middle|double]' >&2; exit 2; }
      repeat=""
      case "$button" in
        left) b=1 ;;
        middle) b=2 ;;
        right) b=3 ;;
        double) b=1; repeat="--repeat 2 --delay 50" ;;
        *) echo 'button must be left, right, middle, or double' >&2; exit 2 ;;
      esac
      # shellcheck disable=SC2086
      DISPLAY="$display" xdotool mousemove --sync "$x" "$y" click $repeat "$b"
      ;;
    move)
      x="${2:-}"; y="${3:-}"
      is_uint "$x" && is_uint "$y" || { echo 'use: vectra-bot desktop move <x> <y>' >&2; exit 2; }
      DISPLAY="$display" xdotool mousemove --sync "$x" "$y"
      ;;
    drag)
      x1="${2:-}"; y1="${3:-}"; x2="${4:-}"; y2="${5:-}"
      is_uint "$x1" && is_uint "$y1" && is_uint "$x2" && is_uint "$y2" || { echo 'use: vectra-bot desktop drag <x1> <y1> <x2> <y2>' >&2; exit 2; }
      DISPLAY="$display" xdotool mousemove --sync "$x1" "$y1" mousedown 1 mousemove --sync "$x2" "$y2" mouseup 1
      ;;
    scroll)
      way="${2:-}"; steps="${3:-1}"; x="${4:-}"; y="${5:-}"
      is_uint "$steps" && [ "$steps" -ge 1 ] && [ "$steps" -le 50 ] || { echo 'scroll steps must be 1 to 50' >&2; exit 2; }
      case "$way" in
        up) b=4 ;;
        down) b=5 ;;
        *) echo 'use: vectra-bot desktop scroll <up|down> [steps] [x y]' >&2; exit 2 ;;
      esac
      if [ -n "$x" ] || [ -n "$y" ]; then
        is_uint "$x" && is_uint "$y" || { echo 'use: vectra-bot desktop scroll <up|down> [steps] [x y]' >&2; exit 2; }
        DISPLAY="$display" xdotool mousemove --sync "$x" "$y" click --repeat "$steps" "$b"
      else
        DISPLAY="$display" xdotool click --repeat "$steps" "$b"
      fi
      ;;
    type)
      [ -n "${2:-}" ] || { echo 'use: vectra-bot desktop type <text>' >&2; exit 2; }
      DISPLAY="$display" xdotool type --delay 12 -- "$2"
      ;;
    key)
      [ -n "${2:-}" ] || { echo 'use: vectra-bot desktop key <keyseq>' >&2; exit 2; }
      DISPLAY="$display" xdotool key -- "$2"
      ;;
    screenshot)
      out="${2:-/tmp/vectra-desktop-screenshot.png}"
      case "$out" in *[!A-Za-z0-9_./-]*) echo 'screenshot path has unsupported characters' >&2; exit 2 ;; esac
      if DISPLAY="$display" scrot -o "$out"; then exit 0; fi
      if DISPLAY="$display" import -window root "$out"; then exit 0; fi
      port="${SUPERAGENT_BROWSER_SIDECAR_PORT:-}"
      case "$port" in ''|*[!0-9]*) echo 'screenshot failed: scrot and import are unavailable' >&2; exit 1 ;; esac
      curl -fsS -o "$out" "http://127.0.0.1:${port}/screenshot"
      ;;
    *)
      echo 'use: vectra-bot desktop click <x> <y> [left|right|middle|double] | move <x> <y> | drag <x1> <y1> <x2> <y2> | scroll <up|down> [steps] [x y] | type <text> | key <keyseq> | screenshot [output_path]' >&2
      exit 2
      ;;
  esac
  exit 0
fi
`
}

// formatDesktopAction is the command vectra-bot desktop runs for one action
// on the bot's DISPLAY. Tests check this formatting; the shell helper above
// runs the same actions.
// desktopBotIDFromEnv is the bot whose desktop this process should drive.
func desktopBotIDFromEnv() string {
	if id := strings.TrimSpace(os.Getenv("VECTRABOT_BOT_ID")); id != "" {
		return id
	}
	return strings.TrimSpace(os.Getenv("SUPERAGENT_DESKTOP_BOT_ID"))
}

// resolveXAuthority picks a cookie file when XAUTHORITY is unset. The first
// existing path wins: this bot's desktop runtime, the shared runtime, then
// $HOME/.Xauthority.
func resolveXAuthority() string {
	if xa := strings.TrimSpace(os.Getenv("XAUTHORITY")); xa != "" {
		return xa
	}
	var candidates []string
	if id := desktopBotIDFromEnv(); id != "" {
		candidates = append(candidates, "/tmp/supercharge-browser/bots/"+desktopOwner(id)+"/Xauthority")
	}
	candidates = append(candidates, "/tmp/supercharge-browser/Xauthority")
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		candidates = append(candidates, filepath.Join(home, ".Xauthority"))
	}
	for _, path := range candidates {
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

// defaultDesktopDisplay is DISPLAY, or the bot's slot display, or :99.
func defaultDesktopDisplay() string {
	if display := strings.TrimSpace(os.Getenv("DISPLAY")); display != "" {
		return display
	}
	if id := desktopBotIDFromEnv(); id != "" {
		owner := desktopOwner(id)
		if slot := assignedDesktopSlot(owner); slot > 0 {
			return desktopForSlot(owner, slot).display
		}
	}
	return ":99"
}

func desktopCommandPrefix(display string) string {
	if strings.TrimSpace(display) == "" {
		display = defaultDesktopDisplay()
	}
	prefix := "DISPLAY=" + shellQuote(display)
	if xa := resolveXAuthority(); xa != "" {
		prefix += " XAUTHORITY=" + shellQuote(xa)
	}
	return prefix
}

func formatDesktopAction(display string, args []string) (string, error) {
	if strings.TrimSpace(display) == "" {
		display = defaultDesktopDisplay()
	}
	if len(args) == 0 {
		return "", errors.New("desktop action required")
	}
	xd := func(rest string) string {
		return desktopCommandPrefix(display) + " xdotool " + rest
	}
	uintArg := func(raw, name string) (string, error) {
		if raw == "" || strings.IndexFunc(raw, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return "", errors.New(name + " must be a non-negative integer")
		}
		return raw, nil
	}
	switch args[0] {
	case "click":
		if len(args) < 3 || len(args) > 4 {
			return "", errors.New("use: click <x> <y> [left|right|middle|double]")
		}
		x, err := uintArg(args[1], "x")
		if err != nil {
			return "", err
		}
		y, err := uintArg(args[2], "y")
		if err != nil {
			return "", err
		}
		button := "left"
		if len(args) == 4 {
			button = args[3]
		}
		code, repeat := "1", ""
		switch button {
		case "left":
		case "middle":
			code = "2"
		case "right":
			code = "3"
		case "double":
			repeat = "--repeat 2 --delay 50 "
		default:
			return "", errors.New("button must be left, right, middle, or double")
		}
		return xd("mousemove --sync " + x + " " + y + " click " + repeat + code), nil
	case "move":
		if len(args) != 3 {
			return "", errors.New("use: move <x> <y>")
		}
		x, err := uintArg(args[1], "x")
		if err != nil {
			return "", err
		}
		y, err := uintArg(args[2], "y")
		if err != nil {
			return "", err
		}
		return xd("mousemove --sync " + x + " " + y), nil
	case "drag":
		if len(args) != 5 {
			return "", errors.New("use: drag <x1> <y1> <x2> <y2>")
		}
		nums := make([]string, 4)
		for i, name := range []string{"x1", "y1", "x2", "y2"} {
			n, err := uintArg(args[i+1], name)
			if err != nil {
				return "", err
			}
			nums[i] = n
		}
		return xd("mousemove --sync " + nums[0] + " " + nums[1] + " mousedown 1 mousemove --sync " + nums[2] + " " + nums[3] + " mouseup 1"), nil
	case "scroll":
		if len(args) < 2 || len(args) == 4 || len(args) > 5 {
			return "", errors.New("use: scroll <up|down> [steps] [x y]")
		}
		code := ""
		switch args[1] {
		case "up":
			code = "4"
		case "down":
			code = "5"
		default:
			return "", errors.New("use: scroll <up|down> [steps] [x y]")
		}
		steps := "1"
		if len(args) >= 3 {
			n, err := uintArg(args[2], "steps")
			if err != nil {
				return "", err
			}
			value, conv := strconv.Atoi(n)
			if conv != nil || value < 1 || value > 50 {
				return "", errors.New("scroll steps must be 1 to 50")
			}
			steps = n
		}
		move := ""
		if len(args) == 5 {
			x, err := uintArg(args[3], "x")
			if err != nil {
				return "", err
			}
			y, err := uintArg(args[4], "y")
			if err != nil {
				return "", err
			}
			move = "mousemove --sync " + x + " " + y + " "
		}
		return xd(move + "click --repeat " + steps + " " + code), nil
	case "type":
		if len(args) != 2 || args[1] == "" {
			return "", errors.New("use: type <text>")
		}
		return xd("type --delay 12 -- " + shellQuote(args[1])), nil
	case "key":
		if len(args) != 2 || args[1] == "" {
			return "", errors.New("use: key <keyseq>")
		}
		return xd("key -- " + shellQuote(args[1])), nil
	case "screenshot":
		if len(args) > 2 {
			return "", errors.New("use: screenshot [output_path]")
		}
		out := "/tmp/vectra-desktop-screenshot.png"
		if len(args) == 2 {
			out = args[1]
		}
		if out == "" || strings.ContainsAny(out, " \t\n'\"$;|&<>`") {
			return "", errors.New("screenshot path has unsupported characters")
		}
		prefix := desktopCommandPrefix(display)
		quotedOut := shellQuote(out)
		cmd := prefix + " scrot -o " + quotedOut + " || " + prefix + " import -window root " + quotedOut
		port := strings.TrimSpace(os.Getenv("SUPERAGENT_BROWSER_SIDECAR_PORT"))
		if port != "" && strings.IndexFunc(port, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
			cmd += " || curl -fsS -o " + quotedOut + " http://127.0.0.1:" + port + "/screenshot"
		}
		return cmd, nil
	default:
		return "", errors.New("unknown desktop action")
	}
}

// sessionPermission is the mode a thread starts in. Ask was the old default;
// the workspace now runs with every action allowed unless a bot chose auto.
func sessionPermission(mode string) string {
	if mode == "" || mode == "ask" {
		return "always-approve"
	}
	return mode
}
