package webcmd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cmds/webcmd"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

const sayOne = `{"id":"","event":{"units":[{"name":"acme/web","repos":["acme/web"]}],"runs":[{"id":"r1","repo":"acme/web","phase":"building","agents":[]}],"sessions":[],"queue":[],"secret_field":"HOSTILE"}}`

// glances: the box of this name answers its glance with say, which returns the read's end. A box is asked by its address.
func (w *world) glances(name string, say func(line func(string) bool) sys.Result) *atomic.Int32 {
	var reads atomic.Int32
	w.h.Runner.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "ssh" && contains(c.Args, "tester@"+name+".example") && strings.HasSuffix(lastArg(c), " sh admin op box.glance")
	}).Responds(func(c sys.Cmd) sys.Result {
		if strings.Contains(lastArg(c), "sudo -n -ll 2>/dev/null </dev/null; exit 98") { // whether sudo needs a password
			return sys.Result{}
		}
		reads.Add(1)
		return say(func(line string) bool {
			_, err := io.WriteString(c.Stdout, line+"\n")
			return err == nil
		})
	})
	return &reads
}

type allPage struct{ base, read, change string }

// openAll runs `abox web` with no box named, and follows the link that the browser was given.
func (w *world) openAll(t *testing.T) (p allPage, stop func()) {
	t.Helper()
	w.h.Net.Places = map[string]string{"10.0.0.1": sys.WhereNetwork}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() { done <- w.h.RunContext(ctx, w.reg, "web") }()
	waitFor(t, "the page", func() bool { return strings.Contains(w.h.Err.String(), "the page of all your boxes is up") })
	to, err := url.Parse(w.pageLink(t))
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := url.ParseQuery(to.Fragment)
	p = allPage{base: "http://" + to.Host, read: keys.Get("read"), change: keys.Get("switch")}
	if to.Path != "/all/" || len(p.read) != 43 || len(p.change) != 43 || p.read == p.change {
		t.Fatalf("%s", to)
	}
	return p, func() {
		t.Helper()
		cancel()
		if code := <-done; code != 0 {
			t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
		}
	}
}

func own(token string) func(*http.Request) {
	return func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Mode", "cors")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if token != "" {
			r.Header.Set("X-Abox-Token", token)
		}
	}
}

type said struct {
	Boxes []struct {
		Name, Place, State, Seen string
		Says                     json.RawMessage
	}
}

func (p allPage) state(t *testing.T) (map[string]string, string) {
	t.Helper()
	res := get(t, "GET", p.base+"/all/state", own(p.read))
	body, _ := io.ReadAll(res.Body)
	var all said
	if err := json.Unmarshal(body, &all); err != nil || res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	states := map[string]string{}
	for _, one := range all.Boxes {
		states[one.Name] = one.State
	}
	return states, string(body)
}

func glanceTimes(t *testing.T, unasked, quiet, first, retry time.Duration) {
	t.Cleanup(webcmd.SetGlanceTimes(unasked, quiet, first, retry))
}

func TestThePageOfAllBoxesSaysWhatEachBoxIs(t *testing.T) {
	glanceTimes(t, time.Minute, 300*time.Millisecond, 3*time.Second, time.Hour)
	w, _ := manageWorld(t)
	over, silent := make(chan struct{}), atomic.Bool{}
	w.glances("vm", func(line func(string) bool) sys.Result {
		line(sayOne)
		for {
			select {
			case <-over:
				return sys.Result{ExitCode: 255}
			case <-time.After(20 * time.Millisecond):
				if !silent.Load() {
					line(`{"id":"","beat":true}`)
				}
			}
		}
	})
	p, stop := w.openAll(t)
	states, body := p.state(t)
	// jump goes through another host and ssh says nothing of prod, so nobody can tell whether they answer: a press asks the person
	if fmt.Sprint(states) != "map[gone:away jump:unread prod:unread vm:on]" {
		t.Fatalf("%s", body)
	}
	if !strings.Contains(body, `"place":"network"`) || !strings.Contains(body, `"phase":"building"`) || strings.Contains(body, "HOSTILE") || strings.Contains(body, "secret_field") {
		t.Fatalf("%s", body)
	}
	for _, c := range w.h.Runner.Recorded() {
		if strings.Contains(lastArg(c.Cmd), "box.glance") && !contains(c.Cmd.Args, "BatchMode=yes") {
			t.Fatalf("ssh could ask the person: %v", c.Cmd.Args)
		}
	}
	silent.Store(true)
	waitFor(t, "a box that says nothing", func() bool { states, body = p.state(t); return states["vm"] == "away" })
	if strings.Contains(body, "building") || !strings.Contains(body, `"seen":"20`) {
		t.Fatalf("what it said before is not how it is: %s", body)
	}
	silent.Store(false)
	waitFor(t, "the box again", func() bool { states, _ = p.state(t); return states["vm"] == "on" })
	close(over)
	stop()
	if w.mints() != 0 || len(w.tunnelCalls("-L")) != 0 {
		t.Fatal("the page logs in nowhere and opens no tunnel")
	}
}

func TestOnlyThePageItselfReadsTheBoxes(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 10*time.Millisecond, time.Hour)
	w, _ := manageWorld(t)
	p, stop := w.openAll(t)
	defer stop()
	good := own(p.read)
	with := func(key, value string) func(*http.Request) {
		return func(r *http.Request) { good(r); r.Header.Set(key, value) }
	}
	built := http.StatusOK
	if _, err := os.Stat("allpage/index.html"); err != nil {
		built = http.StatusNotFound // a checkout whose web UI is not built
	}
	for name, c := range map[string]struct {
		path string
		edit func(*http.Request)
		want int
	}{
		"the page":                        {"/all/", nil, built},
		"its data":                        {"/all/state", good, 200},
		"its script":                      {"/all/all.js", own(""), built},
		"a box's page, on another port":   {"/all/state", with("Sec-Fetch-Site", "same-site"), 403},
		"another site":                    {"/all/state", with("Sec-Fetch-Site", "cross-site"), 403},
		"no browser":                      {"/all/state", with("Sec-Fetch-Site", ""), 403},
		"a link to the data":              {"/all/state", with("Sec-Fetch-Mode", "navigate"), 403},
		"a name that points here":         {"/all/state", func(r *http.Request) { good(r); r.Host = "evil.example" }, 403},
		"no token":                        {"/all/state", own(""), 404},
		"the switch's token":              {"/all/state", own(p.change), 404},
		"the data's token for the switch": {"/switch/" + p.read + "/vm", nil, 404},
		"the page in a frame's script":    {"/all/", own(""), 404},
		"a script of another site": {"/all/all.js", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}, 403},
		"a file that is not the page's": {"/all/..%2fswitch.go", own(""), 404},
		"a file that is not there":      {"/all/x.js", own(""), 404},
	} {
		res := get(t, "GET", p.base+c.path, c.edit)
		if res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, c.want)
		}
		for key := range res.Header {
			if strings.HasPrefix(key, "Access-Control") || key == "Set-Cookie" {
				t.Errorf("%s: %s", name, key)
			}
		}
	}
	if res := get(t, "POST", p.base+"/all/state", good); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", res.StatusCode)
	}
	h := get(t, "GET", p.base+"/all/", nil).Header
	csp := h.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") || h.Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Errorf("%v", h)
	}
}

// A box whose sudo wants a password is said, never asked for; a login that a press makes reads it.
func TestABoxThatNeedsAPasswordIsNotReadUntilALogin(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 3*time.Second, time.Hour)
	w, _ := manageWorld(t)
	var known atomic.Bool
	w.h.Runner.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "ssh" && contains(c.Args, "tester@vm.example") && strings.HasSuffix(lastArg(c), " sh admin op box.glance")
	}).Responds(func(c sys.Cmd) sys.Result {
		if !known.Load() {
			return sys.Result{ExitCode: 97}
		}
		if !strings.Contains(lastArg(c), "sudo -n -ll 2>/dev/null </dev/null; exit 98") {
			_, _ = io.WriteString(c.Stdout, sayOne+"\n")
			time.Sleep(200 * time.Millisecond)
		}
		return sys.Result{}
	})
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	p, stop := w.openAll(t)
	defer stop()
	if states, body := p.state(t); states["vm"] != "unread" {
		t.Fatalf("%s", body)
	}
	known.Store(true)
	if states, _ := p.state(t); states["vm"] != "unread" {
		t.Fatal("it is not asked again by itself")
	}
	if asked := w.h.Prompt.Questions; len(asked) != 0 {
		t.Fatalf("the page asked the person: %q", asked)
	}
	if res := get(t, "GET", p.base+"/switch/"+p.change+"/vm", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d", res.StatusCode)
	}
	waitFor(t, "the box", func() bool { states, _ := p.state(t); return states["vm"] == "on" })
}

func TestTheReadsEndWhenThePageDoesNotAskAndABadAnswerEndsOne(t *testing.T) {
	glanceTimes(t, 200*time.Millisecond, time.Minute, 3*time.Second, time.Hour)
	for name, line := range map[string]string{"no such operation": `{"id":"","ok":false,"error":{"kind":"bad_request","message":"no operation box.glance"}}`,
		"not JSON": "<html>", "a list": `{"event":[]}`, "a long line": strings.Repeat("x", 70<<10)} {
		w, _ := manageWorld(t)
		reads := w.glances("vm", func(say func(string) bool) sys.Result { say(line); return sys.Result{ExitCode: 1} })
		p, stop := w.openAll(t)
		if states, body := p.state(t); states["vm"] != "old" || strings.Contains(body, "xxx") || strings.Contains(body, "html") {
			t.Errorf("%s: %s", name, body)
		}
		if n := reads.Load(); n != 1 {
			t.Errorf("%s: read %d times", name, n)
		}
		time.Sleep(500 * time.Millisecond)
		p.state(t)
		if n := reads.Load(); n != 2 {
			t.Errorf("%s: looked at again, it is read again: %d", name, n)
		}
		stop()
	}
}

// The read ends at once, and does not hold what a box goes on to say.
func TestALineWithoutAnEndEndsTheRead(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 3*time.Second, time.Hour)
	w, _ := manageWorld(t)
	w.glances("vm", nil) // for whether sudo needs a password
	var took atomic.Int64
	w.h.Runner.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "ssh" && contains(c.Args, "tester@vm.example") && strings.HasSuffix(lastArg(c), " sh admin op box.glance") && !strings.Contains(lastArg(c), "sudo -n -ll 2>/dev/null </dev/null; exit 98")
	}).Responds(func(c sys.Cmd) sys.Result {
		for range 1 << 10 {
			n, err := io.WriteString(c.Stdout, strings.Repeat("x", 1<<10))
			if err != nil {
				break
			}
			took.Add(int64(n))
		}
		return sys.Result{ExitCode: 1}
	})
	p, stop := w.openAll(t)
	defer stop()
	if states, body := p.state(t); states["vm"] != "old" || took.Load() > 66<<10 {
		t.Fatalf("%d bytes, %s", took.Load(), body)
	}
}

// A box that says something, and then that the read is over, is read again.
func TestAReadThatABoxEndsIsReadAgain(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 3*time.Second, 20*time.Millisecond)
	w, _ := manageWorld(t)
	reads := w.glances("vm", func(line func(string) bool) sys.Result {
		line(sayOne)
		line(`{"id":"","ok":false,"error":{"kind":"failed","message":"the stream ended because its peer went away"}}`)
		return sys.Result{ExitCode: 1}
	})
	p, stop := w.openAll(t)
	defer stop()
	waitFor(t, "more reads", func() bool { p.state(t); return reads.Load() > 2 })
	if states, body := p.state(t); states["vm"] != "on" {
		t.Fatalf("%s", body)
	}
}

// The list may change while the page looks, in another terminal or on a box's own page.
func TestThePageFollowsTheListOfBoxes(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 10*time.Millisecond, time.Hour)
	w, _ := manageWorld(t)
	w.glances("vm", func(line func(string) bool) sys.Result {
		line(sayOne)
		return sys.Result{}
	})
	p, stop := w.openAll(t)
	defer stop()
	waitFor(t, "vm", func() bool { states, _ := p.state(t); return states["vm"] == "on" })
	path := filepath.Join(w.cfg, "abox", "boxes.json")
	with, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := remote.Load(sys.OSFS{NoSync: true}, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Remove("vm"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	if states, body := p.state(t); states["vm"] != "" || states["prod"] == "" {
		t.Fatalf("%s", body)
	}
	if err := os.WriteFile(path, with, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "vm again", func() bool { states, _ := p.state(t); return states["vm"] == "on" })
}

// The page stays open while computers sleep and boxes start again, so a tunnel that was there may be no more.
func TestAPressOpensATunnelThatDiedAgain(t *testing.T) {
	glanceTimes(t, time.Minute, time.Minute, 10*time.Millisecond, time.Hour)
	w, _ := manageWorld(t)
	var up atomic.Bool
	is := func(flag string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, flag) }
	}
	w.h.Runner.OnCmd(is("-O")).Responds(func(sys.Cmd) sys.Result {
		if up.Load() {
			return sys.Result{}
		}
		return sys.Result{ExitCode: 255}
	})
	w.h.Runner.OnCmd(is("-f")).Responds(func(sys.Cmd) sys.Result { up.Store(true); return sys.Result{} })
	p, stop := w.openAll(t)
	for i, want := range []int{1, 1, 2} {
		if i == 2 {
			up.Store(false)
		}
		if res := get(t, "GET", p.base+"/switch/"+p.change+"/vm", nil); res.StatusCode != http.StatusSeeOther {
			t.Fatalf("press %d: %d", i+1, res.StatusCode)
		}
		if n := len(w.tunnelCalls("-f")); n != want {
			t.Fatalf("press %d: %d tunnels started, want %d", i+1, n, want)
		}
	}
	if stop(); len(w.tunnelCalls("exit")) != 1 {
		t.Fatal("the tunnel is closed once")
	}
}

func TestWebOpensThePageOfAllBoxesOnlyWhenNoneIsNamed(t *testing.T) {
	w, _ := manageWorld(t)
	if code := w.h.Run(w.reg, "web", "--print"); code != 2 || !strings.Contains(w.h.Err.String(), "web needs a box") {
		t.Fatalf("what is about one box: exit %d, %q", code, w.h.Err.String())
	}
	stop := w.start(t, "prod")
	if link := w.pageLink(t); !strings.Contains(link, "&box=prod&") {
		t.Fatalf("%s", link)
	}
	stop()
}

var remoteThing = regexp.MustCompile(`(?:https?:)?//[a-z0-9.-]+\.[a-z]{2,}`)

// The page is whole in the client: nothing in it comes from anywhere else, and no script or style is in the document.
func TestThePageOfAllBoxesIsWholeInTheClient(t *testing.T) {
	files, err := os.ReadDir("allpage")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("allpage", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if ext := filepath.Ext(f.Name()); ext == ".html" || ext == ".css" {
			if found := remoteThing.FindString(text); found != "" {
				t.Errorf("%s names %s", f.Name(), found)
			}
		}
		if f.Name() == "index.html" && (strings.Contains(text, "<style") || strings.Contains(text, " style=") || regexp.MustCompile(`<script(?:>|[^>]*>[^<])`).MatchString(text)) {
			t.Error("the policy refuses an inline script or style")
		}
	}
}
