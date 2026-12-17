package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveChatBrowser drives a real desktop browser. It runs only inside a
// workspace sandbox: VECTRABOT_LIVE_CDP=http://127.0.0.1:9222 go test -run Live
func TestLiveChatBrowser(t *testing.T) {
	base := os.Getenv("VECTRABOT_LIVE_CDP")
	if base == "" {
		t.Skip("set VECTRABOT_LIVE_CDP to a DevTools endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, err := dialCDP(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	step := func(a browserAction) browserResult {
		t.Helper()
		actx, acancel := context.WithTimeout(ctx, browserActionLimit)
		defer acancel()
		res, err := b.Do(actx, a)
		if err != nil {
			t.Fatalf("%s: %v", a.Action, err)
		}
		t.Logf("%s -> %s", a.Action, strings.ReplaceAll(clipBrowser(res.Text, 300), "\n", " | "))
		return res
	}
	page := os.Getenv("VECTRABOT_LIVE_FORM")
	if page == "" {
		page = "http://localhost:8000/form.html"
	}
	res := step(browserAction{Action: "open", URL: page})
	if !strings.Contains(res.Text, "Title: Vectra form") {
		t.Fatalf("form page not read: %s", res.Text)
	}
	if !strings.Contains(res.Text, "[e1] input:text") || !strings.Contains(res.Text, "[e2] input:password") {
		t.Fatalf("refs missing: %s", res.Text)
	}
	actx, acancel := context.WithTimeout(ctx, browserActionLimit)
	_, err = b.Do(actx, browserAction{Action: "fill", Fields: []browserField{{Ref: "e2", Value: "x"}}})
	acancel()
	if err == nil || !strings.Contains(err.Error(), "belongs to the person") {
		t.Fatalf("password field was not refused: %v", err)
	}
	step(browserAction{Action: "fill", Fields: []browserField{{Ref: "e1", Value: "Ada Lovelace"}, {Ref: "e3", Value: "Blue"}}})
	res = step(browserAction{Action: "click", Ref: "e4"})
	if !strings.Contains(res.Text, "Hello Ada Lovelace, you picked Blue") {
		t.Fatalf("click did not submit: %s", res.Text)
	}
	step(browserAction{Action: "open", URL: page})
	step(browserAction{Action: "fill", Fields: []browserField{{Ref: "e1", Value: "Grace"}}})
	res = step(browserAction{Action: "press", Key: "Enter"})
	if !strings.Contains(res.Text, "Hello Grace") {
		t.Fatalf("Enter did not submit: %s", res.Text)
	}
	shot := step(browserAction{Action: "screenshot"})
	if len(shot.Image) < 1000 || shot.Image[0] != 0xFF || shot.Image[1] != 0xD8 {
		t.Fatalf("screenshot is not a JPEG (%d bytes)", len(shot.Image))
	}
	if web := os.Getenv("VECTRABOT_LIVE_WEB"); web != "" {
		res = step(browserAction{Action: "open", URL: web})
		if !strings.Contains(res.Text, "Example Domain") {
			t.Fatalf("public page not read: %s", res.Text)
		}
		ref := ""
		for _, line := range strings.Split(res.Text, "\n") {
			if strings.HasPrefix(line, "[e") && strings.Contains(line, " a ") {
				ref = strings.TrimPrefix(strings.SplitN(line, "]", 2)[0], "[")
				break
			}
		}
		if ref == "" {
			t.Fatalf("no link on the public page: %s", res.Text)
		}
		res = step(browserAction{Action: "click", Ref: ref})
		if strings.Contains(res.URL, "example.com") && !strings.Contains(res.URL, "iana") {
			t.Logf("link click stayed on %s", res.URL)
		}
	}
}
