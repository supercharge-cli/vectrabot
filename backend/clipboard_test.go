package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2BAgentEnvPointsAtDesktopController(t *testing.T) {
	t.Setenv("VECTRABOT_DISPLAY", ":99")
	t.Setenv("VECTRABOT_DESKTOP_RUNTIME", "/tmp/supercharge-browser")
	t.Setenv("SUPERAGENT_BROWSER_SIDECAR_PORT", "9224")
	got := strings.Join(e2bAgentEnv("main"), "\n")
	for _, want := range []string{
		"SUPERCHARGE_RUNTIME_MODE=e2b",
		"SUPERCHARGE_AGENT=supercharge-e2b",
		"SUPERCHARGE_DESKTOP_PROTOCOL=1",
		"DISPLAY=:99",
		"SUPERAGENT_BROWSER_SIDECAR_PORT=9224",
		"VECTRA_BROWSER_OWNER=main",
		"XAUTHORITY=/tmp/supercharge-browser/Xauthority",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	env := e2bAgentEnv("bad bot!")
	if env[len(env)-1] != "VECTRA_BROWSER_OWNER=badbot" {
		t.Fatal(env[len(env)-1])
	}
	other := desktopForSlot("helper", 2)
	if other.display != ":101" || other.port != "13002" || !strings.HasSuffix(other.runtime, "/bots/helper") {
		t.Fatalf("%+v", other)
	}
	// A bot with no slot file stays on the live main desktop. A made-up port
	// would fail the worker's desktop handshake.
	t.Setenv("VECTRABOT_DESKTOP_START", filepath.Join(t.TempDir(), "missing-start.sh"))
	unassigned := ensureBotDesktop("scout")
	if unassigned.owner != "scout" || unassigned.port != "9224" || unassigned.display != ":99" {
		t.Fatalf("unassigned desktop %+v", unassigned)
	}
}

func TestPlaywrightBrowsersPathAndDeadSidecarFallback(t *testing.T) {
	browsers := t.TempDir()
	t.Setenv("VECTRABOT_PLAYWRIGHT_BROWSERS", browsers)
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "")
	t.Setenv("VECTRABOT_DISPLAY", ":99")
	t.Setenv("VECTRABOT_DESKTOP_RUNTIME", "/tmp/supercharge-browser")
	t.Setenv("SUPERAGENT_BROWSER_SIDECAR_PORT", "9224")
	t.Setenv("VECTRABOT_DESKTOP_START", filepath.Join(t.TempDir(), "missing-start.sh"))
	env := strings.Join(e2bAgentEnv("main"), "\n")
	if !strings.Contains(env, "PLAYWRIGHT_BROWSERS_PATH="+browsers) {
		t.Fatalf("worker env missing browsers path: %s", env)
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "/already/set")
	env = strings.Join(playwrightBrowsersEnv(), "\n")
	if env != "" {
		t.Fatalf("overrode an existing browsers path: %q", env)
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "")

	owner := "slotbot"
	slotDir := filepath.Join("/tmp/supercharge-browser/bots", owner)
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(slotDir) })
	if err := os.WriteFile(filepath.Join(slotDir, "slot"), []byte("2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock := "/tmp/.X101-lock"
	if err := os.WriteFile(lock, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(lock) })
	prev := sidecarReachable
	sidecarReachable = func(string) bool { return false }
	t.Cleanup(func() { sidecarReachable = prev })
	desk := ensureBotDesktop(owner)
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatal("stale X lock was kept")
	}
	if desk.port != "9224" || desk.display != ":99" {
		t.Fatalf("dead sidecar was not replaced with the main desktop: %+v", desk)
	}
}

func TestWorkerEnvIncludesDisplayForChiefAndOtherBots(t *testing.T) {
	t.Setenv("VECTRABOT_DESKTOP_START", filepath.Join(t.TempDir(), "missing-start.sh"))
	t.Setenv("VECTRABOT_DISPLAY", ":99")
	t.Setenv("VECTRABOT_DESKTOP_RUNTIME", "/tmp/supercharge-browser")
	t.Setenv("SUPERAGENT_BROWSER_SIDECAR_PORT", "9223")
	for _, id := range []string{"main", "scout"} {
		desk := ensureBotDesktop(id)
		env := strings.Join(e2bAgentEnv(id), "\n")
		for _, want := range []string{
			"DISPLAY=" + desk.display,
			"SUPERAGENT_BROWSER_SIDECAR_PORT=" + desk.port,
			"SUPERAGENT_DESKTOP_BOT_ID=" + desk.owner,
		} {
			if !strings.Contains(env, want) {
				t.Fatalf("%s missing %s in %s", id, want, env)
			}
		}
	}
	owner := "slotworker"
	slotDir := filepath.Join("/tmp/supercharge-browser/bots", owner)
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(slotDir) })
	if err := os.WriteFile(filepath.Join(slotDir, "slot"), []byte("4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := sidecarReachable
	sidecarReachable = func(port string) bool { return port == "13004" }
	t.Cleanup(func() { sidecarReachable = prev })
	desk := ensureBotDesktop(owner)
	env := strings.Join(e2bAgentEnv(owner), "\n")
	if desk.display != ":103" || !strings.Contains(env, "DISPLAY=:103") || !strings.Contains(env, "SUPERAGENT_DESKTOP_BOT_ID="+owner) || !strings.Contains(env, "SUPERAGENT_BROWSER_SIDECAR_PORT=13004") {
		t.Fatalf("private worker env display=%s env=%s", desk.display, env)
	}
}

func TestSessionOpenParamsAlwaysSendEmptyMCPServers(t *testing.T) {
	assertEmptyMCPServers := func(params map[string]any) {
		t.Helper()
		servers, ok := params["mcpServers"].([]any)
		if !ok || servers == nil || len(servers) != 0 {
			t.Fatalf("mcpServers = %#v", params["mcpServers"])
		}
	}
	fresh := sessionOpenParams("/home/user/workspace", "")
	assertEmptyMCPServers(fresh)
	if fresh["cwd"] != "/home/user/workspace" || fresh["sessionId"] != nil {
		t.Fatalf("new session params: %#v", fresh)
	}
	loaded := sessionOpenParams("/home/user/workspace", "sess-1")
	assertEmptyMCPServers(loaded)
	if loaded["cwd"] != "/home/user/workspace" || loaded["sessionId"] != "sess-1" {
		t.Fatalf("load session params: %#v", loaded)
	}
}

func TestClipboardReadsTheDesktopSelection(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$DISPLAY\" = :7 ] || exit 3\n[ \"$*\" = \"-o -selection clipboard\" ] || exit 4\nprintf 'copied on desktop'\n"
	if err := os.WriteFile(filepath.Join(bin, "xclip"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("VECTRABOT_DISPLAY", ":7")
	rec := httptest.NewRecorder()
	serveClipboard(rec, httptest.NewRequest("GET", "/v1/computer/clipboard", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"text":"copied on desktop"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	// Sending text: both selections are written from the request body.
	got := filepath.Join(bin, "got")
	_ = os.WriteFile(filepath.Join(bin, "xclip"), []byte("#!/bin/sh\necho \"$* $(cat)\" >> "+got+"\n"), 0o755)
	rec = httptest.NewRecorder()
	serveClipboard(rec, httptest.NewRequest("POST", "/v1/computer/clipboard", strings.NewReader(`{"text":"from the PC"}`)))
	written, _ := os.ReadFile(got)
	if rec.Code != 200 || string(written) != "-i -selection clipboard from the PC\n-i -selection primary from the PC\n" {
		t.Fatalf("got %d %s / %q", rec.Code, rec.Body.String(), written)
	}
	rec = httptest.NewRecorder()
	serveClipboard(rec, httptest.NewRequest("POST", "/v1/computer/clipboard", strings.NewReader(`{}`)))
	if rec.Code != 400 {
		t.Fatalf("missing text: %d", rec.Code)
	}
	// Nothing copied yet: xclip fails, the host reports an empty clipboard.
	_ = os.WriteFile(filepath.Join(bin, "xclip"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	rec = httptest.NewRecorder()
	serveClipboard(rec, httptest.NewRequest("GET", "/v1/computer/clipboard", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"text":""`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
}
