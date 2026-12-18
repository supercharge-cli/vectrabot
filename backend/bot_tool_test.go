package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChiefCanCreateABotWithTheToolToken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	intro := botIntro(h.store.bots[0], dir)
	if !strings.Contains(intro, "one of the workspace's agents") || !strings.Contains(intro, "vectra-bot create") {
		t.Fatalf("intro missing create instructions:\n%s", intro)
	}
	if strings.Contains(intro, dir+"/token") {
		t.Fatal("intro must not tell the bot to print the token path")
	}
	no := httptest.NewRecorder()
	h.serveToolBots(no, httptest.NewRequest(http.MethodPost, "/v1/bots/tool", strings.NewReader(`{"name":"Reviewer"}`)))
	if no.Code != 401 {
		t.Fatal(no.Code)
	}
	token, err := os.ReadFile(dir + "/token")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/bots/tool", strings.NewReader(`{"name":"Reviewer","instructions":"Review changes"}`))
	req.Header.Set("X-Vectrabot-Tool", strings.TrimSpace(string(token)))
	yes := httptest.NewRecorder()
	h.serveToolBots(yes, req)
	if yes.Code != 200 || !strings.Contains(yes.Body.String(), "Reviewer") {
		t.Fatalf("%d %s", yes.Code, yes.Body.String())
	}
	if sessionPermission("ask") != "always-approve" || sessionPermission("auto") != "auto" {
		t.Fatal(sessionPermission("ask"), sessionPermission("auto"))
	}
}

// The chat agent asked where a new bot should live because nothing told it a
// bot is a workspace agent. Its worker must now be able to remove one too.
func TestChiefBotCommandCreatesListsAndDeletes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	brief := botCommandBrief()
	for _, want := range []string{"vectra-bot create", "vectra-bot delete", "vectra-bot list", "agents"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("brief missing %q:\n%s", want, brief)
		}
	}
	if path, err := installVectraBot(); err != nil || path == "" {
		t.Fatalf("install command: %q %v", path, err)
	}
	token, err := os.ReadFile(dir + "/token")
	if err != nil {
		t.Fatal(err)
	}
	auth := strings.TrimSpace(string(token))
	call := func(method, query, body string) (int, string) {
		req := httptest.NewRequest(method, "/v1/bots/tool"+query, strings.NewReader(body))
		req.Header.Set("X-Vectrabot-Tool", auth)
		rec := httptest.NewRecorder()
		h.serveToolBots(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := call(http.MethodPost, "", `{"name":"Reviewer","instructions":"Review changes"}`); code != 200 || !strings.Contains(body, "Reviewer") {
		t.Fatalf("create: %d %s", code, body)
	}
	if code, body := call(http.MethodGet, "", ""); code != 200 || !strings.Contains(body, "Reviewer") {
		t.Fatalf("list: %d %s", code, body)
	}
	mainID := h.store.bots[0].ID
	if code, body := call(http.MethodDelete, "?id="+mainID, ""); code != http.StatusConflict || !strings.Contains(body, "main bot") {
		t.Fatalf("main bot delete: %d %s", code, body)
	}
	if code, body := call(http.MethodDelete, "?id=Reviewer", ""); code != 200 {
		t.Fatalf("delete by name: %d %s", code, body)
	}
	if code, _ := call(http.MethodDelete, "?id=Reviewer", ""); code != http.StatusNotFound {
		t.Fatalf("second delete: %d", code)
	}
	if len(h.store.bots) != 1 {
		t.Fatalf("bots left: %d", len(h.store.bots))
	}
}

// A new agent must start on the model the provider was set up with, or the
// composer shows the CLI default and the person sees a model they never picked.
func TestCreatedBotUsesTheConfiguredModel(t *testing.T) {
	dir := t.TempDir()
	cfgPath := dir + "/config.toml"
	cfg := "[models]\ndefault = \"deepseek-v4-1-flash-1017\"\n\n[model.x]\nmodel = \"x\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VECTRABOT_TOOL_TOKEN_FILE", dir+"/token")
	t.Setenv("VECTRABOT_SUPERCHARGE_CONFIG", cfgPath)
	h := newBotHub(dir, openBotStore(dir, nil), newEventHub())
	if _, err := installVectraBot(); err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(dir + "/token")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/bots/tool", strings.NewReader(`{"name":"GitHub"}`))
	req.Header.Set("X-Vectrabot-Tool", strings.TrimSpace(string(token)))
	rec := httptest.NewRecorder()
	h.serveToolBots(rec, req)
	if rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var made *botRecord
	for _, b := range h.store.bots {
		if b.Name == "GitHub" {
			made = b
		}
	}
	if made == nil || made.Settings.Model != "deepseek-v4-1-flash-1017" {
		t.Fatalf("created bot model = %q", made.Settings.Model)
	}
}

func TestVectraBotDesktopActionFormatting(t *testing.T) {
	t.Setenv("SUPERAGENT_BROWSER_SIDECAR_PORT", "13002")
	t.Setenv("XAUTHORITY", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VECTRABOT_BOT_ID", "")
	t.Setenv("SUPERAGENT_DESKTOP_BOT_ID", "")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"click", "10", "20"}, "DISPLAY=':101' xdotool mousemove --sync 10 20 click 1"},
		{[]string{"click", "10", "20", "right"}, "DISPLAY=':101' xdotool mousemove --sync 10 20 click 3"},
		{[]string{"click", "10", "20", "middle"}, "DISPLAY=':101' xdotool mousemove --sync 10 20 click 2"},
		{[]string{"click", "10", "20", "double"}, "DISPLAY=':101' xdotool mousemove --sync 10 20 click --repeat 2 --delay 50 1"},
		{[]string{"move", "4", "5"}, "DISPLAY=':101' xdotool mousemove --sync 4 5"},
		{[]string{"drag", "1", "2", "8", "9"}, "DISPLAY=':101' xdotool mousemove --sync 1 2 mousedown 1 mousemove --sync 8 9 mouseup 1"},
		{[]string{"scroll", "up", "3"}, "DISPLAY=':101' xdotool click --repeat 3 4"},
		{[]string{"scroll", "down", "2", "15", "16"}, "DISPLAY=':101' xdotool mousemove --sync 15 16 click --repeat 2 5"},
		{[]string{"type", "hello"}, "DISPLAY=':101' xdotool type --delay 12 -- 'hello'"},
		{[]string{"key", "ctrl+l"}, "DISPLAY=':101' xdotool key -- 'ctrl+l'"},
		{[]string{"screenshot", "/tmp/shot.png"}, "DISPLAY=':101' scrot -o '/tmp/shot.png' || DISPLAY=':101' import -window root '/tmp/shot.png' || curl -fsS -o '/tmp/shot.png' http://127.0.0.1:13002/screenshot"},
	}
	for _, tc := range cases {
		got, err := formatDesktopAction(":101", tc.args)
		if err != nil || got != tc.want {
			t.Fatalf("%v: %q err=%v want %q", tc.args, got, err, tc.want)
		}
	}
	if _, err := formatDesktopAction(":101", []string{"click", "x", "1"}); err == nil {
		t.Fatal("non-numeric click was accepted")
	}
	script := vectraDesktopShell()
	for _, want := range []string{"xdotool", "scrot", "import", "SUPERAGENT_BROWSER_SIDECAR_PORT", "click", "move", "drag", "scroll", "type", "key", "screenshot", "XAUTHORITY", "/tmp/supercharge-browser/Xauthority", "${HOME}/.Xauthority"} {
		if !strings.Contains(script, want) {
			t.Fatalf("desktop helper missing %q", want)
		}
	}
}

func TestDesktopXAuthorityDefaultsToExistingCookie(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XAUTHORITY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("VECTRABOT_BOT_ID", "")
	t.Setenv("SUPERAGENT_DESKTOP_BOT_ID", "github")
	if got := resolveXAuthority(); got != "" {
		t.Fatalf("missing cookies resolved to %q", got)
	}
	homeCookie := filepath.Join(home, ".Xauthority")
	if err := os.WriteFile(homeCookie, []byte("home"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveXAuthority(); got != homeCookie {
		t.Fatalf("home cookie: %q", got)
	}
	shared := "/tmp/supercharge-browser/Xauthority"
	if err := os.MkdirAll(filepath.Dir(shared), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shared, []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(shared) })
	if got := resolveXAuthority(); got != shared {
		t.Fatalf("shared cookie: %q", got)
	}
	botDir := "/tmp/supercharge-browser/bots/github"
	if err := os.MkdirAll(botDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(botDir) })
	botCookie := filepath.Join(botDir, "Xauthority")
	if err := os.WriteFile(botCookie, []byte("bot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botDir, "slot"), []byte("2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveXAuthority(); got != botCookie {
		t.Fatalf("bot cookie: %q", got)
	}
	got, err := formatDesktopAction("", []string{"move", "1", "2"})
	want := "DISPLAY=':101' XAUTHORITY=" + shellQuote(botCookie) + " xdotool mousemove --sync 1 2"
	if err != nil || got != want {
		t.Fatalf("got %q err=%v want %q", got, err, want)
	}
	t.Setenv("XAUTHORITY", "/already/set")
	if got := resolveXAuthority(); got != "/already/set" {
		t.Fatalf("kept explicit XAUTHORITY: %q", got)
	}
	if got := defaultDesktopDisplay(); got != ":101" {
		t.Fatalf("slot display: %q", got)
	}
	t.Setenv("SUPERAGENT_DESKTOP_BOT_ID", "")
	t.Setenv("VECTRABOT_BOT_ID", "")
	if got := defaultDesktopDisplay(); got != ":99" {
		t.Fatalf("main display: %q", got)
	}
}
