package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBrowserWatchUsesMainViewOnlyAndExistingAuth(t *testing.T) {
	addr, _ := fakeVNC(t)
	t.Setenv("VECTRABOT_VNC_ADDR", addr)
	server := httptest.NewServer(newServer(testTokens(), t.TempDir()))
	defer server.Close()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	get := func(path, token string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, c := range []struct {
		path, token string
		status      int
	}{
		{"/v1/computer/browser", "", 401},
		{"/v1/computer/browser?botId=child", "secret", 404},
		{"/v1/computer/browser?botId=invalid%2Fid", "secret", 400},
	} {
		res := get(c.path, c.token)
		res.Body.Close()
		if res.StatusCode != c.status {
			t.Fatalf("got %d for %s; want %d", res.StatusCode, c.path, c.status)
		}
	}
	req := get("/v1/computer/browser?botId=main", "secret")
	defer req.Body.Close()
	if req.StatusCode != 200 || !strings.HasPrefix(req.Header.Get("Content-Type"), "text/event-stream") || !strings.Contains(req.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("unexpected live stream response: %d", req.StatusCode)
	}
	scanner := bufio.NewScanner(req.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event browserWatchEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type != "frame" {
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(event.Data))
		if err != nil || img.Bounds().Dx() != 4 || !event.Desktop || !event.Connected {
			t.Fatalf("invalid browser frame: %v", err)
		}
		return
	}
	t.Fatalf("no screenshot arrived: %v", scanner.Err())
}
