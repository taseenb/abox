package remote

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Connection sharing (ControlMaster=auto, a minute) for request/response connections; tunnels are their own ssh.

const muxPersist = 60

// controlPathLimit: macOS's 103-byte socket path less ssh's .<16 random> suffix: 86 bytes works, 87 fails.
const controlPathLimit = 86

func muxEnabled(getenv func(string) string) bool {
	return getenv("ABOX_SSH_MUX") != "0"
}

// MuxPath is the shared connection's socket. It belongs to the destination, not the box's name: a name registered again
// for another host must never find the old host's master (and hand it the sudo password).
func MuxPath(getenv func(string) string, box Box) (dir, sock string) {
	key := box.Dest
	if d, err := ParseDest(box.Dest); err == nil {
		key = d.Target + "\x00" + strconv.Itoa(d.Port)
	}
	return controlPath(getenv, "mux\x00"+key, ".mux", controlPathLimit, 8)
}

// muxOptions are nil when sharing is off or the control directory cannot be secured (EnsureDir refuses somebody
// else's, so a socket planted in a shared /tmp is never used): that costs the sharing, never the command.
func muxOptions(s sys.Session, box Box) []string {
	if !muxEnabled(s.Getenv) || s.FS == nil {
		return nil
	}
	dir, sock := MuxPath(s.Getenv, box)
	if err := s.FS.EnsureDir(dir, 0o700); err != nil {
		return nil
	}
	return []string{"-o", "ControlMaster=auto", "-o", "ControlPersist=" + strconv.Itoa(muxPersist), "-o", "ControlPath=" + sock}
}

func Disconnect(ctx context.Context, s sys.Session, box Box) (closed bool, err error) {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return false, fmt.Errorf("box %s: %w", box.Name, err)
	}
	_, sock := MuxPath(s.Getenv, box)
	check, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "check"), Timeout: sys.TimeoutQuick})
	if err != nil {
		return false, err
	}
	if !check.OK() {
		return false, nil // nothing answers on that socket; a socket file left by a killed master is ssh's to clear
	}
	exit, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "exit"), Timeout: sys.TimeoutQuick})
	if err != nil {
		return false, err
	}
	if !exit.OK() {
		return false, fmt.Errorf("the shared connection to %s did not close: %s", box.Name, lastLine(string(exit.Stderr)))
	}
	return true, nil
}

// staleHint: a failure naming ssh's multiplexing is a stale shared connection, which says nothing about the box.
func staleHint(box Box) string {
	return fmt.Sprintf("The connection that abox shares between commands may be stale. Run abox -b %s disconnect to end it, or set ABOX_SSH_MUX=0 to turn sharing off", box.Name)
}

func explainFor(s sys.Session, box Box, dest Dest, code int, diag string) string {
	msg := explain(box, dest, code, diag)
	if code == 255 && muxEnabled(s.Getenv) && strings.Contains(diag, "mux_client") {
		// explain's hint may end in "?", and ssh's own line in "."
		sep := ". "
		if strings.HasSuffix(msg, "?") {
			sep = " "
		}
		msg = strings.TrimRight(msg, ".") + sep + staleHint(box)
	}
	return msg
}
