package remote

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What holds a box's local web port: one description that abox web, web status and web close all read.

type TunnelKind string

const (
	// TunnelForeground: an `abox web` in a terminal holds the port (its session file names its box; an older one, or
	// one that could not write the file, is named by its ssh's parent, its box unknown).
	TunnelForeground TunnelKind = "foreground"
	// TunnelDetached: the ssh master `abox web --detach` (or the switch service) left open under its control socket.
	TunnelDetached TunnelKind = "detached"
	// TunnelLeftover: an ssh whose abox is gone, a tunnel nobody can close but by its pid.
	TunnelLeftover TunnelKind = "leftover"
	// TunnelOther: anything else, or a holder lsof does not name.
	TunnelOther TunnelKind = "other"
)

// TunnelState: what holds Box's local web port. To is the box an abox tunnel goes to (Box's own when they match; ""
// when unknown: a leftover, an abox web with no session file). PID is the holder's (the abox's for a foreground
// session, the ssh's otherwise); Since, RFC 3339 in UTC, when it is known.
type TunnelState struct {
	Box    string     `json:"box"`
	Port   int        `json:"port"`
	URL    string     `json:"url"`
	Kind   TunnelKind `json:"kind"`
	To     string     `json:"to,omitempty"`
	PID    int        `json:"pid,omitempty"`
	Since  string     `json:"since,omitempty"`
	Holder string     `json:"holder,omitempty"`

	dest    string // Box's destination, for the words that move it to another port
	moveTo  int    // a port to move Box to when the holder is not abox's (0: none found)
	unnamed bool   // lsof named no holder: the session file is believed for the words only
}

// Usable: Box's own tunnel, and lsof named its holder, so a login link may go through it and close may signal it.
func (st TunnelState) Usable() bool { return st.Own() && !st.unnamed }

// Unnamed: a session file names the holder, but lsof did not (missing, or it cannot see the process).
func (st TunnelState) Unnamed() bool { return st.unnamed }

// Own: a tunnel abox keeps open to Box itself, which a fresh login link can go through.
func (st TunnelState) Own() bool {
	return (st.Kind == TunnelForeground || st.Kind == TunnelDetached) && st.To == st.Box
}

// Started is Since as a time; false when it is unknown.
func (st TunnelState) Started() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, st.Since)
	return t, err == nil
}

// TunnelAt says what holds box's local web port; nil when it is free. A session file is believed only for the abox it
// names, and only when that abox (or its ssh) is what lsof says holds the port, when lsof says.
func TunnelAt(ctx context.Context, s sys.Session, boxes []Box, box Box, port int) *TunnelState {
	if s.Net.PortFree(port) == nil {
		return nil
	}
	st := &TunnelState{Box: box.Name, Port: port, URL: BaseURL(port), Kind: TunnelOther, dest: box.Dest}
	defer func() {
		if st.Kind == TunnelOther {
			st.moveTo = freeWebPort(s, boxes)
		}
	}()
	command, pid := portHolder(ctx, s, port)
	if ws, ok := liveSession(ctx, s, port); ok && holds(ctx, s, pid, ws.PID) {
		st.Kind, st.To, st.PID, st.Holder, st.unnamed = TunnelForeground, ws.Box, ws.PID, "abox", pid == ""
		if t, err := time.Parse(time.RFC3339, ws.Started); err == nil {
			st.Since = t.UTC().Format(time.RFC3339)
		}
		return st
	}
	if pid == "" {
		return st
	}
	st.PID, _ = strconv.Atoi(pid)
	st.Holder = command
	if owner := detachedTunnelOwner(ctx, s, boxes, pid); owner != "" {
		st.Kind, st.To = TunnelDetached, owner
		_, sock := SocketPath(s.Getenv, owner)
		if info, err := s.FS.Stat(sock); err == nil { // the master makes its control socket as it starts
			st.Since = info.ModTime().UTC().Format(time.RFC3339)
		}
		return st
	}
	if command == "ssh" {
		switch owner, orphan := leftBehind(ctx, s, pid); {
		case owner != "":
			st.Kind, st.Holder = TunnelForeground, "abox"
			st.PID, _ = strconv.Atoi(owner)
		case orphan:
			st.Kind = TunnelLeftover
		}
	}
	return st
}

// holds: the port's holder (pid, "" when lsof does not say) is the session's abox or one of its children.
func holds(ctx context.Context, s sys.Session, pid string, session int) bool {
	want := strconv.Itoa(session)
	return pid == "" || pid == want || parentOf(ctx, s, pid) == want
}

// PortHeld is FreePort's answer for a held port: what holds it, for the command to show.
type PortHeld struct{ State TunnelState }

func (p *PortHeld) Error() string {
	st := p.State
	at := fmt.Sprintf("127.0.0.1:%d, %s's local web port, is held by ", st.Port, st.Box)
	box, to := "abox -b "+st.Box+" web", "abox -b "+st.To+" web"
	switch {
	case st.Kind == TunnelForeground && st.To == st.Box:
		return at + fmt.Sprintf("your abox web to %s (pid %d) in another terminal. Open the page with %s", st.Box, st.PID, box)
	case st.Kind == TunnelForeground && st.To != "":
		return at + fmt.Sprintf("abox web to %s (pid %d) in another terminal. Stop it there with Ctrl-C, or run %s close", st.To, st.PID, to)
	case st.Kind == TunnelForeground:
		return at + fmt.Sprintf("abox web (pid %d) in another terminal. Stop it there with Ctrl-C", st.PID)
	case st.Kind == TunnelDetached && st.To == st.Box:
		return at + fmt.Sprintf("abox web --detach to %s (pid %d). Open the page with %s, or close it with %s close", st.Box, st.PID, box, box)
	case st.Kind == TunnelDetached:
		return at + fmt.Sprintf("abox web --detach to %s (pid %d). Close it with %s close", st.To, st.PID, to)
	case st.Kind == TunnelLeftover:
		return at + fmt.Sprintf("ssh (pid %d), a tunnel that abox left behind. Stop it with %s close", st.PID, box)
	}
	return at + fmt.Sprintf("%s. Give %s another port with %s", st.HolderWords(), st.Box, st.MoveWords())
}

// HolderWords names what holds the port when it is not abox's.
func (st TunnelState) HolderWords() string {
	if st.PID == 0 {
		return "a process that lsof does not name"
	}
	return fmt.Sprintf("%s (pid %d), not abox", st.Holder, st.PID)
}

// MoveWords: the commands that give Box another local port (the box verbs have no edit), naming a free one when there
// is one. A holder that is not abox's is never abox's to stop: Box moves instead.
func (st TunnelState) MoveWords() string {
	port := "PORT"
	if st.moveTo != 0 {
		port = strconv.Itoa(st.moveTo)
	}
	return fmt.Sprintf("abox remove %s, then abox add %s %s --web-port %s", st.Box, st.Box, st.dest, port)
}

// freeWebPort: the first port from FirstWebPort that no registered box holds and that is free now; 0 when none of the
// next hundred is.
func freeWebPort(s sys.Session, boxes []Box) int {
	held := map[int]bool{}
	for _, b := range boxes {
		held[b.WebPort] = true
	}
	for port := FirstWebPort; port < FirstWebPort+100 && port <= 65535; port++ {
		if !held[port] && !box.InPortBlock(port) && s.Net.PortFree(port) == nil {
			return port
		}
	}
	return 0
}

// FreePort: nil when box's local port is free, else a *PortHeld saying what holds it.
func FreePort(ctx context.Context, s sys.Session, boxes []Box, box Box, port int) error {
	if st := TunnelAt(ctx, s, boxes, box, port); st != nil {
		return &PortHeld{State: *st}
	}
	return nil
}

var (
	stopWait = 5 * time.Second
	stopPoll = 100 * time.Millisecond
)

// StopTunnel stops what holds box's local web port when it is box's own foreground `abox web` (SIGINT: it closes its
// tunnel and session file as on Ctrl-C) or a tunnel abox left behind (SIGTERM), then waits up to 5 s for the port to
// free. It acts on what TunnelAt says now, so only a pid its checks name is ever signalled; st is nil when the port is
// free, stopped false when what holds it is not one of those.
func StopTunnel(ctx context.Context, s sys.Session, boxes []Box, box Box, port int) (st *TunnelState, stopped bool, err error) {
	st = TunnelAt(ctx, s, boxes, box, port)
	var signal string
	switch {
	case st == nil:
		return nil, false, nil
	case st.PID <= 1: // kill 0 would be this process group's, kill -1 every process's
		return st, false, nil
	case st.unnamed: // a stale session file's pid may be another abox now: only lsof's word is enough to signal
		return st, false, nil
	case st.Kind == TunnelForeground && st.To == box.Name:
		signal = "INT"
	case st.Kind == TunnelLeftover:
		signal = "TERM"
	default:
		return st, false, nil
	}
	pid := strconv.Itoa(st.PID)
	if res, err := s.Runner.Run(ctx, sys.Cmd{Name: "kill", Args: []string{"-s", signal, pid}, Timeout: sys.TimeoutQuick}); err != nil || !res.OK() {
		return st, false, fmt.Errorf("could not stop pid %s, which holds the tunnel of %s on %s. Run abox -b %s web status to see it", pid, box.Name, st.URL, box.Name)
	}
	deadline := time.Now().Add(stopWait)
	for s.Net.PortFree(port) != nil {
		if time.Now().After(deadline) {
			way := "stop it in its terminal with Ctrl-C"
			if st.Kind == TunnelLeftover {
				way = "stop it with kill -s KILL " + pid
			}
			return st, false, fmt.Errorf("pid %s still holds %s %s after SIG%s. To free the port, %s", pid, st.URL, stopWait, signal, way)
		}
		select {
		case <-ctx.Done():
			return st, false, ctx.Err()
		case <-time.After(stopPoll):
		}
	}
	return st, true, nil
}
