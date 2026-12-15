package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// deleteBotForTool removes a bot by id or exact name and reports a status the
// calling agent can read back.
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
		"if [ \"${1:-}\" = list ]; then\n  curl -sS -H \"X-Vectrabot-Tool: $TOKEN\" \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" = delete ] || [ \"${1:-}\" = remove ]; then\n" +
		"  if [ -z \"${2:-}\" ]; then echo 'use: vectra-bot delete \"Name or id\"' >&2; exit 2; fi\n" +
		"  curl -sS -X DELETE -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"id=$2\" -G \"$URL\"\n  exit 0\nfi\n" +
		"if [ \"${1:-}\" != create ] || [ -z \"${2:-}\" ]; then\n  echo 'use: vectra-bot list | vectra-bot create \"Name\" \"What this bot does\" | vectra-bot delete \"Name\"' >&2\n  exit 2\nfi\n" +
		"curl -sS -X POST -G -H \"X-Vectrabot-Tool: $TOKEN\" --data-urlencode \"name=$2\" --data-urlencode \"instructions=${3:-}\" \"$URL\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		return "", err
	}
	return path, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// sessionPermission is the mode a thread starts in. Ask was the old default;
// the workspace now runs with every action allowed unless a bot chose auto.
func sessionPermission(mode string) string {
	if mode == "" || mode == "ask" {
		return "always-approve"
	}
	return mode
}
