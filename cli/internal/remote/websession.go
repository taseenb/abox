package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A foreground `abox web` keeps a session file (pid, box, port) so another can tell a live session from a leftover.

type WebSession struct {
	PID     int    `json:"pid"`
	Box     string `json:"box"`
	Port    int    `json:"port"`
	Started string `json:"started"`
}

func sessionPath(getenv func(string) string, box string) string {
	dir, _ := SocketPath(getenv, box)
	return filepath.Join(dir, "web-"+box+".json")
}

func WriteSession(s sys.Session, ws WebSession) (remove func(), err error) {
	path := sessionPath(s.Getenv, ws.Box)
	if err := s.FS.EnsureDir(filepath.Dir(path), 0o700); err != nil {
		return func() {}, err
	}
	data, _ := json.Marshal(ws)
	if err := s.FS.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return func() {}, err
	}
	return func() { _ = s.FS.Remove(path) }, nil
}

// liveSession is the session file whose tunnel listens on port; a dead pid makes the file stale.
func liveSession(ctx context.Context, s sys.Session, port int) (WebSession, bool) {
	dir, _ := SocketPath(s.Getenv, "")
	if !privateDir(s.FS, dir) {
		return WebSession{}, false // a directory someone else made or can write: its files could be planted
	}
	entries, err := s.FS.ReadDir(dir)
	if err != nil {
		return WebSession{}, false
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "web-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := s.FS.ReadFileLimit(filepath.Join(dir, name), 4096)
		var ws WebSession
		if err != nil || json.Unmarshal(data, &ws) != nil || ws.Port != port || ws.PID <= 0 || "web-"+ws.Box+".json" != name {
			continue
		}
		if isAbox(processCommand(ctx, s, strconv.Itoa(ws.PID))) {
			return ws, true
		}
	}
	return WebSession{}, false
}

func processCommand(ctx context.Context, s sys.Session, pid string) string {
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "ps", Args: []string{"-o", "comm=", "-p", pid}, Timeout: sys.TimeoutProcessTable})
	if err != nil || !res.OK() {
		return ""
	}
	return filepath.Base(strings.TrimSpace(string(res.Stdout)))
}

func parentOf(ctx context.Context, s sys.Session, pid string) string {
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "ps", Args: []string{"-o", "ppid=", "-p", pid}, Timeout: sys.TimeoutProcessTable})
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func isAbox(command string) bool { return command == "abox" }

// leftBehind: an ssh holder whose parent is gone is a tunnel nobody owns; one whose parent is an abox is live.
func leftBehind(ctx context.Context, s sys.Session, pid string) (owner string, orphan bool) {
	ppid := parentOf(ctx, s, pid)
	if ppid == "" {
		return "", false
	}
	if ppid == "1" {
		return "", true
	}
	switch command := processCommand(ctx, s, ppid); {
	case isAbox(command):
		return ppid, false
	case command == "systemd" || command == "launchd":
		return "", true
	}
	return "", false
}

// privateDir: dir is a directory (not a link) of this user, open to nobody else.
func privateDir(fsys sys.FS, dir string) bool {
	info, err := fsys.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
