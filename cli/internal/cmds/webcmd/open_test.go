package webcmd_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

const opForm = "/config/extensions?op=github.app_begin&github.app_begin.owner=acme&github.app_begin.workflows=true"

// The login link's fragment carries --open's page as to=PATH (a URI component), with --detach too: the tunnel stays
// in the background, and the page opens on the op form after the login.
func TestOpenCarriesThePageInTheLoginLink(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	w.h.Runner.On("testopen")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "--detach", "--open", opForm); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, w.h.Out.String(), w.h.Err.String())
	}
	want := "http://127.0.0.1:49390/#grant=" + token + "&box=prod&boxes=prod:49390&seen=1794312000" +
		"&to=%2Fconfig%2Fextensions%3Fop%3Dgithub.app_begin%26github.app_begin.owner%3Dacme%26github.app_begin.workflows%3Dtrue"
	if got := w.openedLink(t); got != want {
		t.Fatalf("opened %q, want %q", got, want)
	}
	if !strings.Contains(w.h.Out.String(), "open in the background") {
		t.Fatalf("stdout %q", w.h.Out.String())
	}
}

// A held tunnel (the flow's second hand-off) still opens the page with --detach --open; --detach alone starts nothing.
func TestOpenOnAHeldTunnelOpensThePage(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.On("testopen")
	w.held(t, "foreground")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "--detach", "--open", "/settings/x/github"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if got := w.openedLink(t); got != "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000&to=%2Fsettings%2Fx%2Fgithub" {
		t.Fatalf("opened %q", got)
	}
	if len(w.tunnelCalls("-N")) != 0 || len(w.tunnelCalls("-f")) != 0 {
		t.Fatalf("a tunnel was opened: %v", w.h.Runner.Calls())
	}
}

// The start comment's follow command (runner/src/run/comments.ts followText: /tasks/ and the key encoded as a URI
// component) is a page --open takes; the link carries it encoded once more, and the web decodes it back
// (web/src/lib/box.test.ts holds the same vectors).
func TestOpenTakesATasksPage(t *testing.T) {
	for page, to := range map[string]string{
		"/tasks/github%3Aowner%2Frepo%2342": "%2Ftasks%2Fgithub%253Aowner%252Frepo%252342",
		"/tasks/linear%3AENG-12":            "%2Ftasks%2Flinear%253AENG-12",
	} {
		w := newWorld(t)
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Runner.On("testopen")
		w.held(t, "foreground")
		if code := w.h.Run(w.reg, "-b", "prod", "web", "--detach", "--open", page); code != 0 {
			t.Fatalf("%q: exit %d, stderr %q", page, code, w.h.Err.String())
		}
		if got := w.openedLink(t); got != "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000&to="+to {
			t.Fatalf("%q: opened %q", page, got)
		}
	}
}

// Any other page is a usage error before anything runs, from a client and on the box.
func TestOpenRefusesAnyOtherPage(t *testing.T) {
	for _, page := range []string{
		"/", "/config", "/config/boxes/", "/config/boxes?x=1", "/settings/x/", "/settings/x/Bad", "/settings/x/github?x=1", "/settings/x/a/b", "http://evil.example/config/extensions?op=a.b",
		"//evil.example/settings/x/github", "/config/extensions", "/config/extensions?op=github", "/config/extensions?op=github.Bad",
		"/config/extensions?op=github.a&op=github.b", "/config/extensions?op=github.a&other.a.x=1", "/config/extensions?op=github.a&github.a.x=1&github.a.x=2",
		"/config/extensions?op=github.a#x", "/config/extensions?op=github.a&github.a.Bad=1", "settings/x/github",
		// a task's page: one encoded segment, SOURCE:THREAD (web/src/lib/box.test.ts holds the same vectors)
		"/tasks", "/tasks/", "/tasks/a/b", "/tasks/github%3Ax?y=1", "/tasks/github%3Ax#y", "/tasks//github%3Ax", "//tasks/github%3Ax",
		"/tasks/github%3Ax/", "/tasks/github", "/tasks/%3Ax", "/tasks/github%3A", "/tasks/github:x", "/tasks/github%3Aa b",
		"/tasks/github%3Ax%0A", "/tasks/github%3Ax%zz", "/tasks/github%3A%FF", "/tasks/github%3A" + strings.Repeat("a", 2100),
	} {
		w := newWorld(t)
		code := w.h.Run(w.reg, "-b", "prod", "web", "--open", page)
		if code != 2 || !strings.Contains(w.h.Err.String(), "--open takes a task's page (/tasks/KEY), an extension's op form") || len(w.h.Runner.Calls()) != 0 {
			t.Errorf("%q: exit %d, stderr %q, calls %v", page, code, w.h.Err.String(), w.h.Runner.Calls())
		}
	}
}

// On the box itself the link it prints carries the page.
func TestOpenOnTheBoxPutsThePageInTheLink(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	code, out, errOut := w.run("web", "--open", "/settings/x/github")
	if code != 0 || !strings.Contains(out, "#grant=") || !strings.Contains(out, "&to=%2Fsettings%2Fx%2Fgithub\n") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := w.run("web", "--open", "/config"); code != 2 || !strings.Contains(errOut, "--open takes") {
		t.Fatalf("a bad page on the box: exit %d %q", code, errOut)
	}
}
