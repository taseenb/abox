package webcmd

import (
	"fmt"
	"io"
	"time"

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
)

// tunnelBlock is the one description of a box's web tunnel that abox web, web status and web close show: what holds
// the box's local web port (st nil: nothing does), its link, and the commands that open the page or stop it. Every
// command it names exists and names the box.
type tunnelBlock struct {
	box string
	st  *remote.TunnelState
	now time.Time // what "since" is told against, in its location
}

func newTunnelBlock(box string, st *remote.TunnelState, now time.Time) tunnelBlock {
	return tunnelBlock{box: box, st: st, now: now}
}

func (b tunnelBlock) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "abox web: %s\n\n", b.box)
	b.rows(w)
}

func (b tunnelBlock) rows(w io.Writer) {
	for _, row := range b.lines() {
		fmt.Fprintf(w, "  %-12s%s\n", row[0], row[1])
	}
}

func (b tunnelBlock) lines() [][2]string {
	st, web := b.st, "abox -b "+b.box+" web"
	if st == nil {
		return [][2]string{{"Tunnel", "none open"}, {"Open one", web}}
	}
	since := b.since()
	port := fmt.Sprintf("127.0.0.1:%d, %s's local web port", st.Port, b.box)
	other := "abox -b " + st.To + " web"
	switch {
	case st.Own() && st.Kind == remote.TunnelForeground:
		return [][2]string{
			{"Open at", st.URL},
			{"Held by", fmt.Sprintf("abox web (pid %d), in another terminal%s", st.PID, since)},
			{"Open it", web + " (a fresh login link, through this tunnel)"},
			{"Stop it", "Ctrl-C in its terminal, or: " + web + " close"},
		}
	case st.Own():
		return [][2]string{
			{"Open at", st.URL},
			{"Held by", fmt.Sprintf("abox web --detach (pid %d), in the background%s", st.PID, since)},
			{"Open it", web + " (a fresh login link, through this tunnel)"},
			{"Stop it", web + " close"},
		}
	case st.Kind == remote.TunnelForeground && st.To != "":
		return [][2]string{
			{"Port", port},
			{"Held by", fmt.Sprintf("abox web to %s (pid %d), in another terminal%s", st.To, st.PID, since)},
			{"Free it", "Ctrl-C in its terminal, or: " + other + " close"},
		}
	case st.Kind == remote.TunnelForeground: // its ssh's parent names it; no session file names its box
		return [][2]string{
			{"Port", port},
			{"Held by", fmt.Sprintf("abox web (pid %d), in another terminal", st.PID)},
			{"Free it", "Ctrl-C in its terminal"},
		}
	case st.Kind == remote.TunnelDetached:
		return [][2]string{
			{"Port", port},
			{"Held by", fmt.Sprintf("abox web --detach to %s (pid %d), in the background%s", st.To, st.PID, since)},
			{"Free it", other + " close"},
		}
	case st.Kind == remote.TunnelLeftover:
		return [][2]string{
			{"Port", port},
			{"Held by", fmt.Sprintf("ssh (pid %d), a tunnel abox left behind", st.PID)},
			{"Stop it", web + " close"},
		}
	}
	// not abox's: never abox's to stop (a VM's forwarded port, another program), so the box moves to a free port
	return [][2]string{
		{"Port", port},
		{"Held by", st.HolderWords()},
		{"Move it", st.MoveWords()},
	}
}

// since: ", since 10:02" today, ", since Nov 9 10:02" before; "" when unknown.
func (b tunnelBlock) since() string {
	t, ok := b.st.Started()
	if !ok {
		return ""
	}
	t = t.In(b.now.Location())
	if y, m, d := t.Date(); y == b.now.Year() && m == b.now.Month() && d == b.now.Day() {
		return ", since " + t.Format("15:04")
	}
	return ", since " + t.Format("Jan 2 15:04")
}
