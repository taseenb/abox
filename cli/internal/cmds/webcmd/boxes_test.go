package webcmd_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Each box's tunnel has its own local port; a foreground `abox web` can open another box's tunnel.

func (w *world) tunnelCalls(flag string) []sys.Cmd {
	var out []sys.Cmd
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" && contains(c.Cmd.Args, flag) {
			out = append(out, c.Cmd)
		}
	}
	return out
}

func (w *world) mints() int {
	n := 0
	for _, line := range w.h.Runner.Calls() {
		if strings.HasSuffix(line, " sh web --json") {
			n++
		}
	}
	return n
}

func TestEachBoxTunnelsFromALocalPortOfItsOwnToTheBoxsPort(t *testing.T) {
	w := newWorld(t)
	w.addBox(t, "vm", "tester@vm.example")
	w.boxAnswers(statusJSON, linkJSON) // the box serves 49390, as every box does by default
	w.tunnelAndBrowser()
	stop := w.start(t, "vm")
	link := w.pageLink(t)
	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	tunnels := w.tunnelCalls("-N")
	if len(tunnels) != 1 || !contains(tunnels[0].Args, "127.0.0.1:49391:127.0.0.1:49381") {
		t.Fatalf("the tunnel forwards the box's local port to the box's own: %v", tunnels)
	}
	if w.h.Net.Gets[0] != "http://127.0.0.1:49391/healthz" {
		t.Fatalf("the tunnel is checked on its local port: %v", w.h.Net.Gets)
	}
	// the box's link is presented on the local port, with the boxes
	if !strings.HasPrefix(link, "http://127.0.0.1:49391/#grant="+token+"&box=vm&boxes=prod:49390,vm:49391&seen=1794312000&unsure=prod&switch=") || !switchFragment.MatchString(link) {
		t.Fatalf("link %q", link)
	}
	if !strings.Contains(w.h.Err.String(), "tunnel up: http://127.0.0.1:49391/") {
		t.Fatalf("stderr %q", w.h.Err.String())
	}
}

func TestARegistryWithoutAPortPerBoxIsGivenOneAndSaved(t *testing.T) {
	w := newWorld(t)
	path := filepath.Join(w.cfg, "abox", "boxes.json")
	older := `{"schema":1,"boxes":[{"name":"vm","dest":"tester@vm.example","web_port":49390},{"name":"prod","dest":"admin@box.example.com","web_port":49390}]}`
	if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	w.boxAnswers(statusJSON, linkJSON)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	w.h.Runner.On("testopen")
	if code := w.h.Run(w.reg, "-b", "vm", "web", "--detach"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"name": "prod",`+"\n"+`      "dest": "admin@box.example.com",`+"\n"+`      "web_port": 49390`) ||
		!strings.Contains(string(raw), `"name": "vm",`+"\n"+`      "dest": "tester@vm.example",`+"\n"+`      "web_port": 49391`) {
		t.Fatalf("the first by name keeps the shared port, the other takes the next:\n%s", raw)
	}
	if !strings.Contains(w.h.Err.String(), "gave vm a local web port of its own") {
		t.Fatalf("stderr %q", w.h.Err.String())
	}
	// a detached tunnel outlives this command: no switch service is named
	if link := w.openedLink(t); link != "http://127.0.0.1:49391/#grant="+token+"&box=vm&boxes=prod:49390,vm:49391&seen=1794312000&unsure=prod" {
		t.Fatalf("link %q", link)
	}
	if detach := w.tunnelCalls("-f"); len(detach) != 1 || !contains(detach[0].Args, "127.0.0.1:49391:127.0.0.1:49381") {
		t.Fatalf("%v", detach)
	}
}

// A registration on one of a box's own ports (49380-49389: a VM on this machine forwards them here) moves once, said
// once; web status reads the moved port, and a second run says nothing.
func TestARegistrationOnABoxsOwnPortMovesOnce(t *testing.T) {
	w := newWorld(t)
	path := filepath.Join(w.cfg, "abox", "boxes.json")
	older := `{"schema":1,"boxes":[{"name":"vm-1","dest":"tester@vm.example","web_port":49384},{"name":"prod","dest":"admin@box.example.com","web_port":49381}]}`
	if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}
	w.boxAnswers(statusJSON, linkJSON)
	if code := w.h.Run(w.reg, "-b", "vm-1", "web", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	line := "moved the local web port of prod and vm-1 out of a box's own ports (49380-49389), which a VM on this machine can hold. Run abox list to see the ports\n"
	if got := w.h.Err.String(); strings.Count(got, "moved the local web port") != 1 || !strings.Contains(got, line) {
		t.Fatalf("stderr %q", got)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"name": "prod",`+"\n"+`      "dest": "admin@box.example.com",`+"\n"+`      "web_port": 49390`) ||
		!strings.Contains(string(raw), `"name": "vm-1",`+"\n"+`      "dest": "tester@vm.example",`+"\n"+`      "web_port": 49391`) {
		t.Fatalf("saved:\n%s", raw)
	}
	w.h.Err.Reset()
	w.h.Out.Reset()
	if code := w.h.Run(w.reg, "-b", "vm-1", "web", "status"); code != 0 || strings.Contains(w.h.Err.String(), "moved") {
		t.Fatalf("a second run: exit %d, stderr %q", code, w.h.Err.String())
	}
}

var switchClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func get(t *testing.T, method, url string, edit func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	if edit != nil {
		edit(req)
	}
	res, err := switchClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	res.Body = io.NopCloser(strings.NewReader(string(body)))
	return res
}

func TestTheSwitchServiceOpensAnotherBoxsTunnelLogsInThereAndClosesItAtTheEnd(t *testing.T) {
	w := newWorld(t)
	w.addBox(t, "vm", "tester@vm.example")
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	isOp := func(op string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") && contains(c.Args, op) }
	}
	w.h.Runner.OnCmd(isOp("check")).Exits(255).Complains("Control socket connect: No such file or directory\n").Once() // vm has none open yet
	w.h.Runner.OnCmd(isOp("check")).Exits(0)
	w.h.Runner.OnCmd(isOp("exit")).Exits(0)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	stop := w.start(t, "prod")

	m := switchFragment.FindStringSubmatch(w.pageLink(t))
	if m == nil {
		t.Fatalf("the link names no switch service")
	}
	service, secret := "http://127.0.0.1:"+m[1], m[2]

	other := strings.Repeat("x", 43)
	for name, c := range map[string]struct {
		method, path string
		edit         func(*http.Request)
		status       int
	}{
		"another token":  {"GET", "/switch/" + other + "/vm", nil, 404},
		"no token":       {"GET", "/switch//vm", nil, 404},
		"an unknown box": {"GET", "/switch/" + secret + "/nope", nil, 404},
		"another verb":   {"GET", "/open/" + secret + "/vm", nil, 404},
		"another host":   {"GET", "/switch/" + secret + "/vm", func(r *http.Request) { r.Host = "localhost:" + m[1] }, 403},
		"a rebound name": {"GET", "/switch/" + secret + "/vm", func(r *http.Request) { r.Host = "evil.example:" + m[1] }, 403},
		"a script":       {"GET", "/switch/" + secret + "/vm", func(r *http.Request) { r.Header.Set("Sec-Fetch-Mode", "no-cors") }, 403},
		// a request without a fetch mode is not a link the person followed
		"no fetch mode":   {"GET", "/switch/" + secret + "/vm", func(r *http.Request) { r.Header.Del("Sec-Fetch-Mode") }, 403},
		"a start link":    {"GET", "/start/" + other, nil, 404},
		"a start's token": {"GET", "/start/" + secret, nil, 404},
		"a POST":          {"POST", "/switch/" + secret + "/vm", nil, 405},
	} {
		res := get(t, c.method, service+c.path, c.edit)
		if res.StatusCode != c.status || res.Header.Get("Location") != "" || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", name, res.StatusCode, res.Header)
		}
	}
	if len(w.tunnelCalls("-f")) != 0 || w.mints() != 1 {
		t.Fatalf("a refused request opened a tunnel or minted a link: %v", w.h.Runner.Calls())
	}

	res := get(t, "GET", service+"/switch/"+secret+"/vm", nil)
	want := "http://127.0.0.1:49391/#grant=" + token + "&box=vm&boxes=prod:49390,vm:49391&seen=1794312000&unsure=prod&switch=" + m[1] + "/" + secret
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != want || len(body) != 0 {
		t.Fatalf("%d %q %q", res.StatusCode, res.Header.Get("Location"), body)
	}
	if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Access-Control-Allow-Origin") != "" || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers %v", res.Header)
	}
	detached := w.tunnelCalls("-f")
	if len(detached) != 1 || !contains(detached[0].Args, "127.0.0.1:49391:127.0.0.1:49381") || lastArg(detached[0]) != "tester@vm.example" {
		t.Fatalf("one tunnel for vm: %v", detached)
	}
	if res := get(t, "GET", service+"/switch/"+secret+"/vm", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d", res.StatusCode)
	}
	res = get(t, "GET", service+"/fresh/"+secret+"/prod", nil)
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "http://127.0.0.1:49390/#grant="+token+"&box=prod&") {
		t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if len(w.tunnelCalls("-f")) != 1 || len(w.tunnelCalls("-N")) != 2 || w.mints() != 4 {
		t.Fatalf("one tunnel per box, a link per request: %v", w.h.Runner.Calls())
	}
	if strings.Contains(w.h.Out.String()+w.h.Err.String(), token) || strings.Contains(w.h.Out.String()+w.h.Err.String(), secret) {
		t.Fatal("a grant or the service's token was printed")
	}

	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if exits := len(w.tunnelCalls("exit")); exits != 1 || !strings.Contains(w.h.Err.String(), "tunnel to vm closed") {
		t.Fatalf("the tunnel it opened is closed when abox web ends: %d, stderr %q", exits, w.h.Err.String())
	}
	if _, err := switchClient.Get(service + "/fresh/" + secret + "/prod"); err == nil {
		t.Fatal("the switch service still answers after abox web ended")
	}
}

func TestTheSwitchServiceUsesAndKeepsATunnelLeftOpenAndSaysWhyALoginFailed(t *testing.T) {
	w := newWorld(t)
	w.addBox(t, "vm", "tester@vm.example")
	w.addBox(t, "lab", "tester@lab.example")
	off := `{"installed":true,"enabled_choice":false,"active":"inactive","enabled":"disabled","port":49381,"listening":false,"version":null}`
	w.h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(lastArg(c), "web status --json") && contains(c.Args, "tester@lab.example")
	}).Prints(off + "\n")
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") && contains(c.Args, "check") }).Exits(0) // `web --detach` left vm's open
	stop := w.start(t, "prod")
	m := switchFragment.FindStringSubmatch(w.pageLink(t))
	service, secret := "http://127.0.0.1:"+m[1], m[2]

	if res := get(t, "GET", service+"/switch/"+secret+"/vm", nil); res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "http://127.0.0.1:49391/#grant=") {
		t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res := get(t, "GET", service+"/switch/"+secret+"/lab", nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "turned off on lab") || res.Header.Get("Location") != "" {
		t.Fatalf("%d %q", res.StatusCode, body)
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if len(w.tunnelCalls("-f")) != 0 || len(w.tunnelCalls("exit")) != 0 {
		t.Fatalf("a tunnel it did not open is neither opened again nor closed: %v", w.h.Runner.Calls())
	}
	if !strings.Contains(w.h.Err.String(), "turned off on lab") {
		t.Fatalf("the terminal says why too: %q", w.h.Err.String())
	}
}

func (w *world) writeSession(t *testing.T, pid int, box string, port int) {
	t.Helper()
	w.writeSessionAt(t, pid, box, port, "2026-11-10T10:00:00Z")
}

// writeSessionAt is the session file a foreground abox web keeps (remote.WriteSession), started at started.
func (w *world) writeSessionAt(t *testing.T, pid int, box string, port int, started string) {
	t.Helper()
	dir, _ := remote.SocketPath(w.h.Env.Getenv, box)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"pid":%d,"box":%q,"port":%d,"started":%q}`, pid, box, port, started)
	if err := os.WriteFile(filepath.Join(dir, "web-"+box+".json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Your own live session on the port is reused; another box's is named, never offered to kill.
// A box's own session file that lsof does not back gets no login through its port: its pid may be another abox now.
func TestTheSwitchServiceSendsNoLoginThroughATunnelLsofDoesNotName(t *testing.T) {
	w := newWorld(t)
	w.addBox(t, "vm", "tester@vm.example")
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	w.h.Net.Held = map[int]error{49391: errors.New("address already in use")}
	w.writeSession(t, 5151, "vm", 49391)
	w.h.Runner.On("lsof").Exits(1)
	w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Prints("/usr/local/bin/abox\n")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") }).Exits(255) // no detached tunnel
	stop := w.start(t, "prod")
	m := switchFragment.FindStringSubmatch(w.pageLink(t))
	res := get(t, "GET", "http://127.0.0.1:"+m[1]+"/switch/"+m[2]+"/vm", nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusBadGateway || strings.Contains(w.h.Err.String(), "using the tunnel of your abox web to vm") {
		t.Fatalf("%d %q, stderr %q", res.StatusCode, body, w.h.Err.String())
	}
	if code := stop(); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if len(w.tunnelCalls("-f")) != 0 {
		t.Fatalf("a held port gets no tunnel of its own: %v", w.h.Runner.Calls())
	}
}

func TestTheSwitchServiceUsesYourOwnLiveSessionsTunnelAndNamesAnotherBoxs(t *testing.T) {
	for _, c := range []struct {
		name, sessionBox string
		reused           bool
	}{{"the same box", "vm", true}, {"another box", "lab", false}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.addBox(t, "vm", "tester@vm.example")
			w.boxAnswers(statusJSON, linkJSON)
			w.tunnelAndBrowser()
			w.h.Net.Held = map[int]error{49391: errors.New("address already in use")}
			w.writeSession(t, 5151, c.sessionBox, 49391)
			w.h.Runner.On("lsof").Prints("p5151\ncabox\n") // lsof names the session's abox: only then is a login sent through it
			w.h.Runner.On("ps", "-o", "comm=", "-p", "5151").Prints("/usr/local/bin/abox\n")
			w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") }).Exits(255) // no detached tunnel
			stop := w.start(t, "prod")
			own, _ := remote.SocketPath(w.h.Env.Getenv, "prod")
			if raw, err := os.ReadFile(filepath.Join(own, "web-prod.json")); err != nil || !strings.Contains(string(raw), fmt.Sprintf(`"pid":%d,"box":"prod","port":49390`, os.Getpid())) {
				t.Fatalf("this command's own session file: %q %v", raw, err)
			}
			m := switchFragment.FindStringSubmatch(w.pageLink(t))
			res := get(t, "GET", "http://127.0.0.1:"+m[1]+"/switch/"+m[2]+"/vm", nil)
			body, _ := io.ReadAll(res.Body)
			if c.reused {
				if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "http://127.0.0.1:49391/#grant="+token+"&box=vm&") ||
					!strings.Contains(w.h.Err.String(), "using the tunnel of your abox web to vm") {
					t.Fatalf("%d %q, stderr %q", res.StatusCode, res.Header.Get("Location"), w.h.Err.String())
				}
				// its page's box buttons ask this command, whoever has the tunnel
				if res := get(t, "GET", "http://127.0.0.1:"+m[1]+"/boxes/"+m[2]+"/vm", nil); res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "http://127.0.0.1:49391/#box=vm&") {
					t.Fatalf("%d %q", res.StatusCode, res.Header.Get("Location"))
				}
			} else {
				want := "127.0.0.1:49391, vm's local web port, is held by abox web to lab (pid 5151) in another terminal. Stop it there with Ctrl-C, or run abox -b lab web close"
				if res.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), want) || strings.Contains(string(body), "kill") || strings.Contains(string(body), "switch from it") {
					t.Fatalf("%d %q", res.StatusCode, body)
				}
			}
			if code := stop(); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
			}
			if len(w.tunnelCalls("-f")) != 0 || len(w.tunnelCalls("exit")) != 0 {
				t.Fatalf("a held tunnel is neither opened again nor closed: %v", w.h.Runner.Calls())
			}
			if _, err := os.Stat(filepath.Join(own, "web-prod.json")); !os.IsNotExist(err) {
				t.Fatalf("the session file outlived the command: %v", err)
			}
		})
	}
}

// A box moved off its local port has its --detach tunnel closed at the move: that tunnel still listens on the old
// port, and the login link goes to the new one. A box not moved keeps its tunnel.
func TestAMovedBoxsDetachedTunnelIsClosedAtTheMoveSaidOnce(t *testing.T) {
	onDest := func(op, dest string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool {
			return c.Name == "ssh" && contains(c.Args, "-O") && contains(c.Args, op) && contains(c.Args, dest)
		}
	}
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		older := `{"schema":1,"boxes":[{"name":"box-1","dest":"tester@vm.example","web_port":49384},{"name":"prod","dest":"admin@box.example.com","web_port":49390}]}`
		if err := os.WriteFile(filepath.Join(w.cfg, "abox", "boxes.json"), []byte(older), 0o600); err != nil {
			t.Fatal(err)
		}
		w.boxAnswers(statusJSON, linkJSON)
		w.h.Runner.OnCmd(onDest("check", "admin@box.example.com")).Exits(0) // prod, not moved, has one open too
		return w
	}
	exitsTo := func(w *world, dest string) int {
		n := 0
		for _, c := range w.tunnelCalls("exit") {
			if contains(c.Args, dest) {
				n++
			}
		}
		return n
	}
	line := "closed the tunnel to box-1 on its old port 127.0.0.1:49384. Run abox -b box-1 web to open it on the new one\n"

	w := setup(t)
	w.h.Runner.OnCmd(onDest("check", "tester@vm.example")).Exits(0)
	w.h.Runner.OnCmd(onDest("exit", "tester@vm.example")).Exits(0)
	if code := w.h.Run(w.reg, "-b", "box-1", "web", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if got := w.h.Err.String(); strings.Count(got, "closed the tunnel") != 1 || !strings.Contains(got, line) {
		t.Fatalf("stderr %q", got)
	}
	if exitsTo(w, "tester@vm.example") != 1 || exitsTo(w, "admin@box.example.com") != 0 {
		t.Fatalf("only the moved box's tunnel closes: %v", w.tunnelCalls("exit"))
	}

	// a moved box with no tunnel: nothing to close, nothing said
	w = setup(t)
	w.h.Runner.OnCmd(onDest("check", "tester@vm.example")).Exits(255).Complains("Control socket connect: No such file or directory\n")
	if code := w.h.Run(w.reg, "-b", "box-1", "web", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if len(w.tunnelCalls("exit")) != 0 || strings.Contains(w.h.Err.String(), "closed the tunnel") {
		t.Fatalf("exits %v, stderr %q", w.tunnelCalls("exit"), w.h.Err.String())
	}

	// a close that fails is a warning naming web close, and the command goes on
	w = setup(t)
	w.h.Runner.OnCmd(onDest("check", "tester@vm.example")).Exits(0)
	w.h.Runner.OnCmd(onDest("exit", "tester@vm.example")).Exits(255).Complains("Control socket connect: Connection refused\n")
	if code := w.h.Run(w.reg, "-b", "box-1", "web", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	if got := w.h.Err.String(); !strings.Contains(got, "abox: warning: the tunnel to box-1 on its old port 127.0.0.1:49384 is still open: ") ||
		!strings.Contains(got, ". Run abox -b box-1 web close to close it\n") || strings.Contains(got, "closed the tunnel") {
		t.Fatalf("stderr %q", got)
	}
}
