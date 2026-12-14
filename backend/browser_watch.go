package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"time"
)

const maxBrowserJPEG = 1 << 20

type browserWatchEvent struct {
	Type      string `json:"type"`
	Connected bool   `json:"connected"`
	Desktop   bool   `json:"desktop"`
	Data      []byte `json:"data,omitempty"`
}

// browserJPEG uses the same view-only display as the main bot's mobile frame
// endpoint. Never substitute it for a differently named bot's desktop.
func (g *screenGrabber) browserJPEG(after uint64) ([]byte, uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensure()
	version := g.version
	if g.frame == nil || version <= after {
		return nil, version
	}
	if g.jpegVer != version {
		var encoded bytes.Buffer
		if jpeg.Encode(&encoded, g.frame, &jpeg.Options{Quality: 72}) != nil {
			return nil, version
		}
		g.jpegData, g.jpegVer = encoded.Bytes(), version
	}
	if len(g.jpegData) > maxBrowserJPEG {
		return nil, version
	}
	return g.jpegData, version
}

func browserWatch(screen *screenGrabber) http.HandlerFunc {
	slots := make(chan struct{}, 8)
	return func(w http.ResponseWriter, r *http.Request) {
		id, valid := requestBotID(r.URL.Query().Get("botId"))
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid botId"})
			return
		}
		if id != "main" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "This stream is only for the main desktop"})
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Too many desktop viewers"})
			return
		}
		if _, ok := w.(http.Flusher); !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Live streaming is unavailable"})
			return
		}
		rctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		controller := http.NewResponseController(w)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		send := func(event browserWatchEvent) bool {
			if rctx.Err() != nil {
				return false
			}
			_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
			b, err := json.Marshal(event)
			if err != nil {
				return false
			}
			if _, err := w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
				return false
			}
			return controller.Flush() == nil
		}
		if !send(browserWatchEvent{Type: "status", Desktop: true}) {
			return
		}
		tick := time.NewTicker(250 * time.Millisecond)
		heartbeat := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		defer heartbeat.Stop()
		var since uint64
		for {
			select {
			case <-rctx.Done():
				return
			case <-tick.C:
				data, version := screen.browserJPEG(since)
				since = version
				if len(data) > 0 && !send(browserWatchEvent{Type: "frame", Connected: true, Desktop: true, Data: data}) {
					return
				}
			case <-heartbeat.C:
				if !send(browserWatchEvent{Type: "status", Connected: since > 0, Desktop: true}) {
					return
				}
			}
		}
	}
}
