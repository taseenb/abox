package webcmd_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// What holds a box's local web port, said the same way by web, web status and web close (the status block).

const (
	blockForeground = "abox web: prod\n\n" +
		"  Open at     http://127.0.0.1:49390/\n" +
		"  Held by     abox web (pid 5151), in another terminal, since 10:02\n" +
		"  Open it     abox -b prod web (a fresh login link, through this tunnel)\n" +
		"  Stop it     Ctrl-C in its terminal, or: abox -b prod web close\n"
	blockDetached = "abox web: prod\n\n" +
		"  Open at     http://127.0.0.1:49390/\n" +
		"  Held by     abox web --detach (pid 4242), in the background, since 10:05\n" +
		"  Open it     abox -b prod web (a fresh login link, through this tunnel)\n" +
		"  Stop it     abox -b prod web close\n"
	blockLeftover = "abox web: prod\n\n" +
		"  Port        127.0.0.1:49390, prod's local web port\n" +
		"  Held by     ssh (pid 4242), a tunnel abox left behind\n" +
		"  Stop it     abox -b prod web close\n"
	blockOther = "abox web: prod\n\n" +
		"  Port        127.0.0.1:49390, prod's local web port\n" +
		"  Held by     python3 (pid 777), not abox\n" +
		"  Move it     abox remove prod, then abox add prod admin@box.example.com --web-port 49391\n"
	blockAnotherBox = "abox web: prod\n\n" +
		"  Port        127.0.0.1:49390, prod's local web port\n" +
		"  Held by     abox web to lab (pid 5151), in another terminal, since 10:02\n" +
		"  Free it     Ctrl-C in its terminal, or: abox -b lab web close\n"
	blockNone = "abox web: prod\n\n" +
		"  Tunnel      none open\n" +
		"  Open one    abox -b prod web\n"
)

// held makes prod's local port 49390 held, as kind says: the session file, the control socket, lsof and ps answer so.
func (w *world) held(t *testing.T, kind string) {
	t.Helper()
	r := w.h.Runner
	check := func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") && contains(c.Args, "check") }
	if kind == "none" {
		r.OnCmd(check).Exits(255).Complains("Control socket connect: No such file or directory\n")
		return
	}
	w.h.Net.Held = map[int]error{49390: errors.New("address already in use")}
	switch kind {
	case "foreground", "another box":
		box := "prod"
		if kind == "another box" {
			box = "lab"
		}
		w.writeSessionAt(t, 5151, box, 49390, "2026-11-10T10:02:00Z")
		r.On("ps", "-o", "comm=", "-p", "5151").Prints("/usr/local/bin/abox\n")
		r.On("lsof").Prints("p5252\ncssh\n")
		r.On("ps", "-o", "ppid=", "-p", "5252").Prints(" 5151\n")
	case "unnamed": // prod's session file names its abox, lsof names nothing
		w.writeSessionAt(t, 5151, "prod", 49390, "2026-11-10T10:02:00Z")
		r.On("ps", "-o", "comm=", "-p", "5151").Prints("/usr/local/bin/abox\n")
		r.On("lsof").Exits(1)
	case "detached":
		dir, sock := remote.SocketPath(w.h.Env.Getenv, "prod")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sock, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 11, 10, 10, 5, 0, 0, time.UTC)
		if err := os.Chtimes(sock, at, at); err != nil {
			t.Fatal(err)
		}
		r.On("lsof").Prints("p4242\ncssh\n")
		r.OnCmd(func(c sys.Cmd) bool { return check(c) && contains(c.Args, "admin@box.example.com") }).Exits(0).Complains("Master running (pid=4242)\r\n")
	case "leftover":
		r.On("lsof").Prints("p4242\ncssh\n")
		r.On("ps", "-o", "ppid=", "-p", "4242").Prints("1\n")
	case "other":
		r.On("lsof").Prints("p777\ncpython3\n")
		r.On("ps", "-o", "ppid=", "-p", "777").Prints("1\n")
	default:
		t.Fatalf("no such kind %q", kind)
	}
	r.OnCmd(check).Exits(255).Complains("Control socket connect: No such file or directory\n")
}

func (w *world) kills() []string {
	var out []string
	for _, line := range w.h.Runner.Calls() {
		if strings.HasPrefix(line, "kill") {
			out = append(out, line)
		}
	}
	return out
}

func TestStatusSaysWhatHoldsTheBoxsPortFirst(t *testing.T) {
	for kind, block := range map[string]string{
		"foreground": blockForeground, "detached": blockDetached, "leftover": blockLeftover, "other": blockOther,
		"another box": blockAnotherBox, "none": blockNone,
	} {
		w := newWorld(t)
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(lastArg(c), "web status --json") }).Prints(statusJSON + "\n")
		w.held(t, kind)
		if code := w.h.Run(w.reg, "-b", "prod", "web", "status"); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", kind, code, w.h.Err.String())
		}
		want := block + "\n  Unit:       abox-web.service   active     enabled\n  Listening:  127.0.0.1:49381 on prod (healthz ok, abox 0.4.0)\n"
		if got := w.h.Out.String(); !strings.HasPrefix(got, want) || strings.Contains(got, "A login link") {
			t.Errorf("%s:\n%s\nwant it to start:\n%s", kind, got, want)
		}
		if len(w.kills()) != 0 || w.mints() != 0 {
			t.Errorf("%s: status signals nothing and mints nothing: %v", kind, w.h.Runner.Calls())
		}
	}
}

func TestStatusJSONGainsTheTunnel(t *testing.T) {
	for kind, want := range map[string]string{
		"foreground": `"tunnel":{"box":"prod","port":49390,"url":"http://127.0.0.1:49390/","kind":"foreground","to":"prod","pid":5151,"since":"2026-11-10T10:02:00Z","holder":"abox"}}`,
		"detached":   `"tunnel":{"box":"prod","port":49390,"url":"http://127.0.0.1:49390/","kind":"detached","to":"prod","pid":4242,"since":"2026-11-10T10:05:00Z","holder":"ssh"}}`,
		"leftover":   `"tunnel":{"box":"prod","port":49390,"url":"http://127.0.0.1:49390/","kind":"leftover","pid":4242,"holder":"ssh"}}`,
		"other":      `"tunnel":{"box":"prod","port":49390,"url":"http://127.0.0.1:49390/","kind":"other","pid":777,"holder":"python3"}}`,
		"none":       `"tunnel":null}`,
	} {
		w := newWorld(t)
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(lastArg(c), "web status --json") }).Prints(statusJSON + "\n")
		w.held(t, kind)
		if code := w.h.Run(w.reg, "-b", "prod", "web", "status", "--json"); code != 0 || w.h.Out.String() != strings.TrimSuffix(statusJSON, "}")+","+want+"\n" {
			t.Errorf("%s: exit %d, %s", kind, code, w.h.Out.String())
		}
	}
}

// abox web a second time: the page opens through the tunnel already open, with a fresh login link; nothing new opens.
func TestWebOnItsOwnHeldPortOpensThePageThroughIt(t *testing.T) {
	for _, kind := range []string{"foreground", "detached"} {
		w := newWorld(t)
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Runner.On("testopen")
		w.held(t, kind)
		code := w.h.Run(w.reg, "-b", "prod", "web")
		want := map[string]string{"foreground": blockForeground, "detached": blockDetached}[kind]
		if code != 0 || w.h.Out.String() != want {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", kind, code, w.h.Out.String(), w.h.Err.String())
		}
		if !strings.Contains(w.h.Err.String(), "the tunnel to prod is already open: the page opens through it\n") ||
			!strings.Contains(w.h.Err.String(), "opened the login link in your browser") {
			t.Fatalf("%s: stderr %q", kind, w.h.Err.String())
		}
		if link := w.openedLink(t); link != "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000" {
			t.Fatalf("%s: the page opened at %q", kind, link)
		}
		if len(w.tunnelCalls("-N")) != 0 || w.mints() != 1 || len(w.kills()) != 0 {
			t.Fatalf("%s: no tunnel opens, one link is minted: %v", kind, w.h.Runner.Calls())
		}
	}
}

func TestPrintNoLoginAndDetachOnAHeldPort(t *testing.T) {
	run := func(t *testing.T, args ...string) *world {
		t.Helper()
		w := newWorld(t)
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Runner.On("testopen")
		w.held(t, "foreground")
		if code := w.h.Run(w.reg, append([]string{"-b", "prod", "web"}, args...)...); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", args, code, w.h.Err.String())
		}
		if len(w.tunnelCalls("-N")) != 0 || len(w.tunnelCalls("-f")) != 0 {
			t.Fatalf("%v: a tunnel was opened: %v", args, w.h.Runner.Calls())
		}
		return w
	}

	w := run(t, "--print")
	if w.h.Out.String() != "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000\n" || w.h.Runner.Called("testopen") {
		t.Fatalf("--print: standard output is the link alone, nothing opens: %q %v", w.h.Out.String(), w.h.Runner.Calls())
	}
	if !strings.HasSuffix(w.h.Err.String(), "that login link works once, for 5 minutes\n\n"+blockForeground) {
		t.Fatalf("--print: stderr %q", w.h.Err.String())
	}

	w = run(t, "--no-login")
	if w.mints() != 0 || w.openedLink(t) != "http://127.0.0.1:49390/#box=prod&boxes=prod:49390&seen=1794312000" || w.h.Out.String() != blockForeground {
		t.Fatalf("--no-login: %v, stdout %q", w.h.Runner.Calls(), w.h.Out.String())
	}

	w = run(t, "--detach")
	if w.mints() != 0 || w.h.Runner.Called("testopen") || w.h.Out.String() != blockForeground ||
		!strings.Contains(w.h.Err.String(), "the tunnel to prod is already open: nothing new was started") {
		t.Fatalf("--detach: %v, stdout %q, stderr %q", w.h.Runner.Calls(), w.h.Out.String(), w.h.Err.String())
	}
}

// A tunnel lsof does not name (the session file may be stale, its pid another abox now) gets no login link.
func TestWebOnItsOwnPortLsofDoesNotNameSendsNoLoginThroughIt(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.On("testopen")
	w.held(t, "unnamed")
	code := w.h.Run(w.reg, "-b", "prod", "web")
	if code != 1 || !strings.HasSuffix(w.h.Err.String(), "abox: prod's page was not opened: lsof does not name what holds 127.0.0.1:49390, so abox does not send a login link to it\n") {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if w.mints() != 0 || w.h.Runner.Called("testopen") || len(w.tunnelCalls("-N")) != 0 || len(w.kills()) != 0 {
		t.Fatalf("nothing is minted, opened, started or signalled: %v", w.h.Runner.Calls())
	}
}

func TestWebOnAPortAnotherBoxsSessionHoldsShowsTheBlockAndFails(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.On("testopen")
	w.held(t, "another box")
	code := w.h.Run(w.reg, "-b", "prod", "web")
	if code != 1 || w.h.Err.String() != blockAnotherBox+"\nabox: prod's page was not opened: what holds 127.0.0.1:49390 is not a tunnel to prod\n" {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if w.mints() != 0 || w.h.Runner.Called("testopen") || len(w.tunnelCalls("-N")) != 0 {
		t.Fatalf("nothing is minted, opened or started: %v", w.h.Runner.Calls())
	}
}

// web close: SIGINT to the session's abox (it closes its tunnel as on Ctrl-C), SIGTERM to a leftover ssh, and only when
// the port then frees is it said closed.
func TestCloseStopsAForegroundSessionAndALeftover(t *testing.T) {
	for kind, c := range map[string]struct{ kill, said string }{
		"foreground": {"kill -s INT 5151", "Closed the tunnel to prod (abox web, pid 5151).\n"},
		"leftover":   {"kill -s TERM 4242", "Closed the tunnel abox left behind on http://127.0.0.1:49390/ (ssh, pid 4242).\n"},
	} {
		w := newWorld(t)
		w.held(t, kind)
		w.h.Runner.On("kill").Responds(func(sys.Cmd) sys.Result {
			w.h.Net.Held = nil // the session ends, its ssh with it
			return sys.Result{}
		})
		if code := w.h.Run(w.reg, "-b", "prod", "web", "close"); code != 0 || w.h.Out.String() != c.said {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", kind, code, w.h.Out.String(), w.h.Err.String())
		}
		if kills := w.kills(); len(kills) != 1 || kills[0] != c.kill {
			t.Fatalf("%s: %v", kind, kills)
		}
	}
}

func TestCloseNeverSignalsWhatIsNotTheBoxsOwnTunnel(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, w *world)
		block string
	}{
		{"a session file whose pid is no abox", func(t *testing.T, w *world) {
			w.writeSessionAt(t, 5151, "prod", 49390, "2026-11-10T10:02:00Z")
			w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Prints("python3\n")
			w.held(t, "other")
		}, blockOther},
		{"an abox whose ssh does not hold the port", func(t *testing.T, w *world) {
			w.writeSessionAt(t, 5151, "prod", 49390, "2026-11-10T10:02:00Z")
			w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Prints("abox\n")
			w.held(t, "other")
		}, blockOther},
		{"another box's session", func(t *testing.T, w *world) { w.held(t, "another box") }, blockAnotherBox},
	} {
		w := newWorld(t)
		c.setup(t, w)
		w.h.Runner.On("kill")
		code := w.h.Run(w.reg, "-b", "prod", "web", "close")
		if code != 1 || w.h.Out.String() != "" ||
			w.h.Err.String() != c.block+"\nabox: nothing was closed: what holds 127.0.0.1:49390 is not a tunnel to prod that web close stops\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", c.name, code, w.h.Out.String(), w.h.Err.String())
		}
		if kills := w.kills(); len(kills) != 0 {
			t.Errorf("%s: %v", c.name, kills)
		}
	}
}
