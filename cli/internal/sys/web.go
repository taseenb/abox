package sys

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

func WebHealth(ctx context.Context, h HTTP, port int) (bool, string) {
	res, err := h.Do(ctx, HTTPRequest{URL: fmt.Sprintf("http://127.0.0.1:%d/healthz", port), Timeout: 2 * time.Second})
	if err != nil || !res.OK() {
		return false, ""
	}
	var v struct {
		OK      bool `json:"ok"`
		Version any  `json:"version"`
	}
	if json.Unmarshal(res.Body, &v) != nil || !v.OK {
		return false, ""
	}
	if v.Version == nil || v.Version == false {
		return true, ""
	}
	return true, box.Text(v.Version)
}

func WaitWebHealth(ctx context.Context, h HTTP, port int, limit time.Duration) bool {
	for i := 0; i < int(limit/(500*time.Millisecond)); i++ {
		if ok, _ := WebHealth(ctx, h, port); ok {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
	return false
}

// WebSocketHolds: abox-web.socket holds the web port, so /healthz is answered by systemd's server, not a squatter.
func WebSocketHolds(ctx context.Context, r Runner, port int) (held bool, why string) {
	unit := box.WebSocketUnit
	res, err := r.Run(ctx, Cmd{Name: "systemctl", Args: []string{"show", "-p", "ActiveState", "-p", "Listen", unit}, Timeout: TimeoutSystemctl})
	if err != nil || !res.OK() {
		return false, "systemctl cannot say what " + unit + " listens on"
	}
	state, want := "", "127.0.0.1:"+strconv.Itoa(port)
	var listens []string
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "ActiveState":
			state = value
		case "Listen":
			for _, l := range strings.Split(value, "\n") {
				if addr, _, _ := strings.Cut(l, " "); addr != "" {
					listens = append(listens, addr)
				}
			}
		}
	}
	switch {
	case state != "active":
		if state == "" {
			state = "unknown"
		}
		return false, unit + " is " + state
	case len(listens) != 1 || listens[0] != want:
		said := "nothing"
		if len(listens) > 0 {
			said = strings.Join(listens, ", ")
		}
		return false, unit + " listens on " + said + ", not " + want
	}
	return true, ""
}
