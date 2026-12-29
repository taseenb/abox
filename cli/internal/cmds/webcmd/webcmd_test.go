package webcmd_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/webcmd"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

const (
	token      = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefg"
	statusJSON = `{"installed":true,"enabled_choice":true,"active":"active","enabled":"enabled","port":49381,"listening":true,"version":"0.4.0"}`
	linkJSON   = `{"tunnel":"ssh -N -L 49381:127.0.0.1:49381 tester@abox-v0","url":"http://127.0.0.1:49381/#grant=` + token + `","expires_at":"2026-11-10T12:05:00Z"}`
	healthz    = `{"ok":true,"version":"0.4.0"}`
)

type world struct {
	h      *clitest.Harness
	reg    *cli.Registry
	client *remote.Client
	cfg    string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "ABOX_OPEN": "testopen", "HOME": "/home/t", "USER": "t"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	registry.ClearDefault() // these worlds test a box named by -b; the default box has its own tests (cmds/client, cli)
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	webcmd.Register(reg, rc)
	return &world{h: h, reg: reg, client: rc, cfg: cfg}
}

// addBox registers one more box; call it before the first command loads the registry.
func (w *world) addBox(t *testing.T, name, dest string) {
	t.Helper()
	path := filepath.Join(w.cfg, "abox", "boxes.json")
	registry, err := remote.Load(sys.OSFS{NoSync: true}, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: name, Dest: dest}, nil); err != nil {
		t.Fatal(err)
	}
	registry.ClearDefault() // these worlds test a box named by -b; the default box has its own tests (cmds/client, cli)
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
}

func lastArg(c sys.Cmd) string { return c.Args[len(c.Args)-1] }

func (w *world) boxAnswers(status, link string) {
	r := w.h.Runner
	r.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(lastArg(c), "web status --json") }).Prints(status + "\n")
	r.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(lastArg(c), "exec sudo -n abox") && strings.HasSuffix(lastArg(c), " sh web --json")
	}).Prints(link + "\n")
}

func isTunnel(c sys.Cmd) bool {
	if c.Name != "ssh" {
		return false
	}
	has := map[string]bool{}
	for _, a := range c.Args {
		has[a] = true
	}
	return has["-N"] && has["-L"] && !has["-f"]
}

func (w *world) tunnelAndBrowser() {
	w.h.Runner.OnCmd(isTunnel).Blocks()
	w.h.Runner.On("testopen")
	w.h.Net.Answers = []systest.FakeAnswer{{Err: errors.New("connection refused")}, {Status: 200, Body: healthz}}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (w *world) runUntilOpened(t *testing.T, args ...string) int {
	t.Helper()
	stop := w.start(t, "prod", args...)
	return stop()
}

func (w *world) start(t *testing.T, box string, args ...string) (stop func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- w.h.RunContext(ctx, w.reg, append([]string{"-b", box, "web"}, args...)...) }()
	waitFor(t, "the page to be shown", func() bool {
		return w.h.Runner.Called("testopen") || strings.Contains(w.h.Err.String(), "tunnel up")
	})
	waitFor(t, "the tunnel message", func() bool { return strings.Contains(w.h.Err.String(), "tunnel up") })
	return func() int {
		t.Helper()
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("the command did not end after Ctrl-C")
			return -1
		}
	}
}

func (w *world) openedLink(t *testing.T) string {
	t.Helper()
	for _, line := range w.h.Runner.Calls() {
		if link, ok := strings.CutPrefix(line, "testopen "); ok {
			return link
		}
	}
	t.Fatalf("no link was opened: %v", w.h.Runner.Calls())
	return ""
}

var switchFragment = regexp.MustCompile(`&switch=([0-9]+)/([A-Za-z0-9_-]{43})$`)

// startLink holds neither the login's grant nor the service's token.
var startLink = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/start/[A-Za-z0-9_-]{43}$`)

func (w *world) pageLink(t *testing.T) string {
	t.Helper()
	link := w.openedLink(t)
	if !startLink.MatchString(link) {
		return link
	}
	res := get(t, "GET", link, nil)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the start link answered %d", res.StatusCode)
	}
	return res.Header.Get("Location")
}

func TestTheTunnelOpensLogsInAndClosesOnCtrlC(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	stop := w.start(t, "prod")
	var tunnel sys.Cmd
	for _, c := range w.h.Runner.Recorded() {
		if isTunnel(c.Cmd) {
			tunnel = c.Cmd
		}
	}
	d := tunnel.Describe()
	for _, want := range []string{"-N", "-T", "-L 127.0.0.1:49390:127.0.0.1:49381", "ExitOnForwardFailure=yes", "ServerAliveInterval=15", "-- admin@box.example.com"} {
		if !strings.Contains(d, want) {
			t.Errorf("the tunnel command lacks %q: %s", want, d)
		}
	}
	// no command line holds the grant or the service's token
	opened := w.openedLink(t)
	if !startLink.MatchString(opened) {
		t.Fatalf("the opener got %q", opened)
	}
	page := w.pageLink(t)
	m := switchFragment.FindStringSubmatch(page)
	if !strings.HasPrefix(page, "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000&switch=") || m == nil {
		t.Fatalf("the start link sent the browser to %q", page)
	}
	for _, line := range w.h.Runner.Calls() {
		if strings.Contains(line, token) || strings.Contains(line, m[2]) {
			t.Fatalf("a command line holds the grant or the switch token: %s", line)
		}
	}
	if res := get(t, "GET", opened, nil); res.StatusCode != http.StatusNotFound || res.Header.Get("Location") != "" {
		t.Fatalf("the start link worked twice: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "tunnel to prod closed") {
		t.Fatalf("stdout %q", w.h.Out.String())
	}
	if strings.Contains(w.h.Out.String()+w.h.Err.String(), token) {
		t.Fatalf("the login link was printed without --print:\nstdout %q\nstderr %q", w.h.Out.String(), w.h.Err.String())
	}
	if !strings.Contains(w.h.Err.String(), "tunnel up: http://127.0.0.1:49390/ (Ctrl-C closes it)") {
		t.Fatalf("stderr %q", w.h.Err.String())
	}
	if len(w.h.Net.Gets) < 2 || w.h.Net.Gets[0] != "http://127.0.0.1:49390/healthz" {
		t.Fatalf("the tunnel is only announced once the web server answers through it: %v", w.h.Net.Gets)
	}
}

func TestPrintShowsTheLinkAndDoesNotOpenABrowser(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	if code := w.runUntilOpened(t, "--print"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "http://127.0.0.1:49390/#grant="+token+"&box=prod&boxes=prod:49390&seen=1794312000&switch=") || w.h.Runner.Called("testopen") {
		t.Fatalf("stdout %q, calls %v", w.h.Out.String(), w.h.Runner.Calls())
	}
}

func TestNoLoginAsksForNoLinkAndOpensThePlainPage(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	stop := w.start(t, "prod", "--no-login")
	for _, line := range w.h.Runner.Calls() {
		if strings.Contains(line, "sh web --json") {
			t.Fatalf("no link was wanted, but one was minted: %s", line)
		}
	}
	if !startLink.MatchString(w.openedLink(t)) || strings.Contains(strings.Join(w.h.Runner.Calls(), "\n"), "grant=") {
		t.Fatalf("%v", w.h.Runner.Calls())
	}
	if page := w.pageLink(t); !strings.HasPrefix(page, "http://127.0.0.1:49390/#box=prod&boxes=prod:49390&seen=1794312000&switch=") || !switchFragment.MatchString(page) {
		t.Fatalf("the start link sent the browser to %q", page)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
}

func TestWithoutABrowserTheLinkIsPrintedBecauseItWouldBeWasted(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.OnCmd(isTunnel).Blocks()
	w.h.Runner.On("testopen").Exits(1)
	w.h.Net.Answers = []systest.FakeAnswer{{Status: 200, Body: healthz}}
	stop := w.start(t, "prod")
	if res := get(t, "GET", w.openedLink(t), nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("the start link of a browser that did not open answered %d", res.StatusCode)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "#grant="+token) || !strings.Contains(w.h.Err.String(), "Here is a login link instead") {
		t.Fatalf("stdout %q stderr %q", w.h.Out.String(), w.h.Err.String())
	}
}

func TestALinkThatPointsAnywhereElseIsRefusedBeforeAnythingIsOpened(t *testing.T) {
	good := "http://127.0.0.1:49381/#grant=" + token
	bad := map[string]string{
		"another host":        "http://evil.example/#grant=" + token,
		"https":               "https://127.0.0.1:49381/#grant=" + token,
		"another port":        "http://127.0.0.1:8080/#grant=" + token,
		"localhost":           "http://localhost:49381/#grant=" + token,
		"a path":              "http://127.0.0.1:49381/login#grant=" + token,
		"a query":             "http://127.0.0.1:49381/?next=http://evil.example#grant=" + token,
		"userinfo":            "http://user@127.0.0.1:49381/#grant=" + token,
		"no grant":            "http://127.0.0.1:49381/",
		"another fragment":    "http://127.0.0.1:49381/#other=" + token,
		"a short grant":       "http://127.0.0.1:49381/#grant=abc",
		"a grant with markup": "http://127.0.0.1:49381/#grant=" + token + "<script>",
		"a file":              "file:///etc/passwd",
		"nothing":             "",
	}
	for name, url := range bad {
		w := newWorld(t)
		w.boxAnswers(statusJSON, `{"tunnel":"x","url":"`+url+`","expires_at":"x"}`)
		w.tunnelAndBrowser()
		code := w.h.Run(w.reg, "-b", "prod", "web")
		if code != 1 || !strings.Contains(w.h.Err.String(), "login link") {
			t.Errorf("%s: exit %d, stderr %q", name, code, w.h.Err.String())
		}
		for _, line := range w.h.Runner.Calls() {
			if strings.HasPrefix(line, "testopen") || strings.Contains(line, " -N ") {
				t.Errorf("%s: something was opened or started: %s", name, line)
			}
		}
	}
	w := newWorld(t)
	if _, err := remote.ParseLoginLink(good, 49381); err != nil {
		t.Fatalf("the genuine form is accepted: %v", err)
	}
	_ = w
}

func TestWhatTheBoxHasIsCheckedFirst(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   string
	}{
		{"no unit", `{"installed":false,"enabled_choice":true,"active":"unknown","enabled":"unknown","port":49381,"listening":false,"version":null}`, "has no web UI unit"},
		{"turned off", `{"installed":true,"enabled_choice":false,"active":"inactive","enabled":"disabled","port":49381,"listening":false,"version":null}`, "turned off on prod. Turn it on with abox -b prod web enable"},
		{"not answering", `{"installed":true,"enabled_choice":true,"active":"failed","enabled":"enabled","port":49381,"listening":false,"version":null}`, "not running on prod"},
		{"a port that is not one", `{"installed":true,"enabled_choice":true,"active":"active","enabled":"enabled","port":99999,"listening":true,"version":"0.4.0"}`, "is not a port"},
	}
	for _, c := range cases {
		w := newWorld(t)
		w.boxAnswers(c.status, linkJSON)
		w.tunnelAndBrowser()
		if code := w.h.Run(w.reg, "-b", "prod", "web"); code != 1 || !strings.Contains(w.h.Err.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q, want %q", c.name, code, w.h.Err.String(), c.want)
		}
		for _, line := range w.h.Runner.Calls() {
			if strings.Contains(line, "sh web --json") {
				t.Errorf("%s: a login link was minted for a UI that cannot be reached", c.name)
			}
		}
	}
}

// A port held by what is not abox's (a VM's forwarded port, as the user's limactl) is never abox's to stop: the block
// names a free port above a box's own to move to, and the refusal names the port with no link to click.
func TestAPortHeldByAVMNamesAPortToMoveToAndNothingToStop(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Net.Held = map[int]error{49390: errors.New("address already in use")}
	w.h.Runner.On("lsof").Prints("p55210\nclimactl\n")
	w.h.Runner.On("ps", "-o", "ppid=", "-p", "55210").Prints("  1\n")
	w.h.Runner.On("ps", "-o", "comm=", "-p", "1").Prints("launchd\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(255)
	code := w.h.Run(w.reg, "-b", "prod", "web")
	want := "abox web: prod\n\n" +
		"  Port        127.0.0.1:49390, prod's local web port\n" +
		"  Held by     limactl (pid 55210), not abox\n" +
		"  Move it     abox remove prod, then abox add prod admin@box.example.com --web-port 49391\n" +
		"\nabox: prod's page was not opened: what holds 127.0.0.1:49390 is not a tunnel to prod\n"
	if got := w.h.Err.String(); code != 1 || got != want || strings.Contains(strings.ToLower(got), "stop") || strings.Contains(got, "http://") {
		t.Fatalf("exit %d, stderr %q", code, got)
	}
}

// web close is offered only for an orphaned tunnel, never a live abox web's or someone's own ssh; no kill is ever said.
func TestATakenPortNamesWhoHoldsIt(t *testing.T) {
	for _, c := range []struct {
		name, parent, parentCommand, want string
		close                             bool
	}{
		{"a tunnel left behind", "1", "", "  Held by     ssh (pid 4242), a tunnel abox left behind\n  Stop it     abox -b prod web close\n", true},
		{"taken in by a user systemd", "880", "systemd", "  Held by     ssh (pid 4242), a tunnel abox left behind\n", true},
		{"an older abox web", "777", "/opt/homebrew/bin/abox", "  Held by     abox web (pid 777), in another terminal\n  Free it     Ctrl-C in its terminal\n", false},
		{"someone's own ssh", "900", "-zsh", "  Held by     ssh (pid 4242), not abox\n  Move it     abox remove prod, then abox add prod admin@box.example.com --web-port PORT\n", false},
	} {
		w := newWorld(t)
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Net.FreeErr = errors.New("address already in use")
		w.h.Runner.On("lsof").Prints("p4242\ncssh\n")
		w.h.Runner.On("ps", "-o", "ppid=", "-p", "4242").Prints("  " + c.parent + "\n")
		w.h.Runner.On("ps", "-o", "comm=", "-p", c.parent).Prints(c.parentCommand + "\n")
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(255)
		code := w.h.Run(w.reg, "-b", "prod", "web")
		got := w.h.Err.String()
		if code != 1 || !strings.HasPrefix(got, "abox web: prod\n\n  Port        127.0.0.1:49390, prod's local web port\n") || !strings.Contains(got, c.want) ||
			strings.Contains(got, "web close") != c.close || strings.Contains(got, "kill") || strings.Contains(got, "switch from it") ||
			!strings.HasSuffix(got, "\nabox: prod's page was not opened: what holds 127.0.0.1:49390 is not a tunnel to prod\n") {
			t.Errorf("%s: exit %d, stderr %q", c.name, code, got)
		}
		for _, line := range w.h.Runner.Calls() {
			if strings.HasPrefix(line, "kill") || strings.Contains(line, "pgrep") {
				t.Errorf("%s: nothing is killed: %s", c.name, line)
			}
		}
		if w.h.Runner.Called("sh web --json") {
			t.Errorf("%s: no link may be minted when the tunnel cannot open", c.name)
		}
	}
}

// A session file is believed only for a live abox, and only when lsof names that abox's ssh as the port's holder.
func TestASessionFileIsBelievedOnlyForTheAboxThatHoldsThePort(t *testing.T) {
	for _, c := range []struct {
		name, comm, holderParent string
		own                      bool
	}{
		{"its ssh holds the port", "abox", "5151", true},
		{"python3 holds the port", "abox", "1", false},
		{"its pid is no abox now", "python3", "5151", false},
		{"its pid is gone", "", "5151", false},
	} {
		w := newWorld(t)
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Runner.On("testopen")
		w.h.Net.FreeErr = errors.New("address already in use")
		w.writeSessionAt(t, 5151, "prod", 49390, "2026-11-10T10:02:00Z")
		if c.comm == "" {
			w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Exits(1)
		} else {
			w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Prints(c.comm + "\n")
		}
		holder := "p777\ncpython3\n"
		if c.own {
			holder = "p5252\ncssh\n"
		}
		w.h.Runner.On("lsof").Prints(holder)
		w.h.Runner.On("ps", "-o", "ppid=", "-p").Prints(c.holderParent + "\n")
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(255)
		code := w.h.Run(w.reg, "-b", "prod", "web")
		got := w.h.Out.String() + w.h.Err.String()
		if c.own {
			if code != 0 || !strings.Contains(got, "Held by     abox web (pid 5151), in another terminal, since 10:02") || w.mints() != 1 {
				t.Errorf("%s: exit %d, output %q", c.name, code, got)
			}
			continue
		}
		if code != 1 || !strings.Contains(got, "Held by     python3 (pid 777), not abox") || strings.Contains(got, "5151") || w.mints() != 0 {
			t.Errorf("%s: exit %d, output %q", c.name, code, got)
		}
	}
}

func TestATunnelThatCannotBeOpenedSaysWhy(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.OnCmd(isTunnel).Exits(255).Complains("bind [127.0.0.1]:49390: Address already in use\r\nchannel_setup_fwd_listener_tcpip: cannot listen to port: 49390\r\n")
	w.h.Runner.On("testopen")
	w.h.Net.Answers = []systest.FakeAnswer{{Err: errors.New("refused")}}
	code := w.h.Run(w.reg, "-b", "prod", "web")
	if code != 1 || !strings.Contains(w.h.Err.String(), "the local port is taken") || w.h.Runner.Called("testopen") {
		t.Fatalf("exit %d, stderr %q, calls %v", code, w.h.Err.String(), w.h.Runner.Calls())
	}
}

func TestDetachKeepsTheTunnelInTheBackgroundUnderAControlSocket(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	w.h.Runner.On("testopen")
	code := w.h.Run(w.reg, "-b", "prod", "web", "--detach")
	if code != 0 || !strings.Contains(w.h.Out.String(), "open in the background on http://127.0.0.1:49390/. Close it with abox -b prod web close") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, w.h.Out.String(), w.h.Err.String())
	}
	var detach sys.Cmd
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" && contains(c.Cmd.Args, "-f") {
			detach = c.Cmd
		}
	}
	if !detach.Quiet {
		t.Fatal("ssh -f must not be given pipes: it would hold them open for as long as it lives")
	}
	args := detach.Args
	sock := args[indexOf(args, "-S")+1]
	if !filepath.IsAbs(sock) || len(sock) > 100 || !strings.HasSuffix(sock, ".sock") {
		t.Fatalf("control socket %q", sock)
	}
	info, err := os.Stat(filepath.Dir(sock))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the socket directory is private: %v %v", info, err)
	}
	if !contains(args, "-M") || !contains(args, "-N") || !contains(args, "ExitOnForwardFailure=yes") {
		t.Fatalf("%v", args)
	}
	// the local end is pinned to loopback: a `GatewayPorts yes` in the user's ssh config would open it to the network
	if !contains(args, "127.0.0.1:49390:127.0.0.1:49381") {
		t.Fatalf("the forward must name its bind address: %v", args)
	}
}

func TestCloseEndsADetachedTunnelAndIsHonestWhenThereIsNone(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(0).Once()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "exit") }).Exits(0)
	if code := w.h.Run(w.reg, "-b", "prod", "web", "close"); code != 0 || w.h.Out.String() != "Closed the tunnel to prod (abox web --detach, http://127.0.0.1:49390/).\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, w.h.Out.String(), w.h.Err.String())
	}
	calls := w.h.Runner.Calls()
	if len(calls) != 2 || !strings.Contains(calls[0], "-O check") || !strings.Contains(calls[1], "-O exit") {
		t.Fatalf("%v", calls)
	}

	w = newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Exits(255).Complains("Control socket connect: No such file or directory\n")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "close"); code != 0 || w.h.Out.String() != blockNone {
		t.Fatalf("exit %d, stdout %q", code, w.h.Out.String())
	}
}

func TestTheBoxNeedsToBeNamed(t *testing.T) {
	w := newWorld(t)
	if code := w.h.Run(w.reg, "web"); code != 2 || !strings.Contains(w.h.Err.String(), "web needs a box. Run abox -b BOX web") {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if code := w.h.Run(w.reg, "-b", "prod", "web", "--print", "--no-login"); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if code := w.h.Run(w.reg, "-b", "prod", "web", "--json"); code != 2 {
		t.Fatalf("a tunnel has no --json: exit %d", code)
	}
}

func TestStatusIsDecodedAndTheHintsNameTheBox(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(statusJSON + "\n")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	clitest.Golden(t, "status.txt", w.h.Out.String())

	off := `{"installed":true,"enabled_choice":false,"active":"inactive","enabled":"disabled","port":50000,"listening":false,"version":null}`
	w = newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(off + "\n")
	w.h.Run(w.reg, "-b", "prod", "web", "status")
	clitest.Golden(t, "status-off.txt", w.h.Out.String())

	missing := `{"installed":false,"enabled_choice":true,"active":"unknown","enabled":"unknown","port":49381,"listening":false,"version":null}`
	w = newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(missing + "\n")
	w.h.Run(w.reg, "-b", "prod", "web", "status")
	clitest.Golden(t, "status-not-installed.txt", w.h.Out.String())

	w = newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(statusJSON + "\n")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "status", "--json"); code != 0 || w.h.Out.String() != strings.TrimSuffix(statusJSON, "}")+`,"tunnel":null}`+"\n" {
		t.Fatalf("--json re-encodes the box's answer byte for byte, with this machine's tunnel: exit %d, %q", code, w.h.Out.String())
	}
}

func TestEnableAndDisableAreDecoded(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(`{"ok":true,"enabled":true}` + "\n")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "enable"); code != 0 || w.h.Out.String() != "the web UI is on. Get a login link with abox -b prod web\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, w.h.Out.String(), w.h.Err.String())
	}
	w = newWorld(t)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(`{"ok":true,"enabled":false}` + "\n")
	if code := w.h.Run(w.reg, "-b", "prod", "web", "disable"); code != 0 || w.h.Out.String() != "the web UI is off and stays off across upgrades. Turn it on again with abox -b prod web enable\n" {
		t.Fatalf("exit %d, stdout %q", code, w.h.Out.String())
	}
}

func contains(list []string, s string) bool { return indexOf(list, s) >= 0 }

func indexOf(list []string, s string) int {
	for i, item := range list {
		if item == s {
			return i
		}
	}
	return -1
}

func TestATakenPortNamesTheBoxWhoseDetachedTunnelHoldsIt(t *testing.T) {
	w := newWorld(t)
	w.addBox(t, "home", "admin@home.example.com")
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Net.FreeErr = errors.New("address already in use")
	w.h.Runner.On("lsof").Prints("p4242\ncssh\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && contains(c.Args, "check") && contains(c.Args, "admin@home.example.com")
	}).Exits(0).Complains("Master running (pid=4242)\r\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(255)
	code := w.h.Run(w.reg, "-b", "prod", "web")
	got := w.h.Err.String()
	if code != 1 || !strings.Contains(got, "  Held by     abox web --detach to home (pid 4242), in the background\n  Free it     abox -b home web close\n") || strings.Contains(got, "abox -b prod web close") {
		t.Fatalf("exit %d, stderr %q", code, got)
	}
}

func TestATakenPortHeldByAnythingElseGetsNoCloseOrKillAdvice(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Net.FreeErr = errors.New("address already in use")
	w.h.Runner.On("lsof").Prints("p777\ncpython3\n")
	code := w.h.Run(w.reg, "-b", "prod", "web")
	got := w.h.Err.String()
	if code != 1 || !strings.Contains(got, "  Held by     python3 (pid 777), not abox\n") || strings.Contains(got, "kill") || strings.Contains(got, "web close") || w.mints() != 0 {
		t.Fatalf("exit %d, stderr %q", code, got)
	}
}

// A killed detached ssh leaves its control socket, and the next forward is a tunnel `web close` cannot see.
func TestDetachOverAStaleControlSocketClearsItFirst(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	dir, sock := remote.SocketPath(w.h.Env.Getenv, "prod")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(255).Complains("Control socket connect(" + sock + "): Connection refused\r\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	if code := w.h.Run(w.reg, "-b", "prod", "web", "--detach", "--no-login"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if _, err := os.Stat(sock); err == nil {
		t.Fatal("the stale socket is still there when ssh -M starts")
	}
}

func TestDetachOverALiveControlSocketLeavesItAlone(t *testing.T) {
	w := newWorld(t)
	w.boxAnswers(statusJSON, linkJSON)
	dir, sock := remote.SocketPath(w.h.Env.Getenv, "prod")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") }).Exits(0).Complains("Master running (pid=99)\r\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	w.h.Run(w.reg, "-b", "prod", "web", "--detach", "--no-login")
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("a live master's socket must not be removed: %v", err)
	}
}

func TestCloseClearsTheTunnelsLogAndAStaleSocket(t *testing.T) {
	for _, name := range []string{"a live tunnel", "no tunnel"} {
		w := newWorld(t)
		dir, sock := remote.SocketPath(w.h.Env.Getenv, "prod")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{sock, sock + ".log"} {
			if err := os.WriteFile(f, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		live := name == "a live tunnel"
		check := w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "check") })
		if live {
			check.Exits(0)
		} else {
			check.Exits(255)
		}
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "exit") }).Exits(0)
		if code := w.h.Run(w.reg, "-b", "prod", "web", "close"); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, w.h.Err.String())
		}
		if _, err := os.Stat(sock + ".log"); err == nil {
			t.Errorf("%s: the log is still there", name)
		}
		if !live {
			if _, err := os.Stat(sock); err == nil {
				t.Errorf("%s: the stale socket is still there", name)
			}
		}
	}
}
