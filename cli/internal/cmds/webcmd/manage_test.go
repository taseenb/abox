package webcmd_test

import (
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

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Configuration › Boxes: a link says which boxes answer, and the page's service removes a box and deletes its data.

var nonceField = regexp.MustCompile(`name="nonce" value="([A-Za-z0-9_-]{43})"`)

// manageWorld: prod's page, with vm (it answers), gone (it does not) and jump (nobody can tell), and data for gone and
// for old, which is not registered.
func manageWorld(t *testing.T) (w *world, home string) {
	t.Helper()
	w = newWorld(t)
	home = t.TempDir()
	getenv := w.h.Env.Getenv
	w.h.Env.Getenv = func(k string) string {
		if k == "HOME" {
			return home
		}
		return getenv(k)
	}
	for _, name := range []string{"gone", "old"} {
		if err := os.MkdirAll(filepath.Join(home, ".abox", "state", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, says := range map[string]string{"vm": "hostname 10.0.0.1\nport 22\n", "gone": "hostname 10.0.0.2\nport 22\n", "jump": "hostname x\nport 22\nproxyjump y\n"} {
		w.addBox(t, name, "tester@"+name+".example")
		w.h.Runner.OnCmd(func(c sys.Cmd) bool {
			return c.Name == "ssh" && contains(c.Args, "-G") && lastArg(c) == "tester@"+name+".example"
		}).Prints(says)
	}
	w.h.Net.Hellos = map[string]string{"10.0.0.1:22": "SSH-2.0-OpenSSH_9.6"}
	w.boxAnswers(statusJSON, linkJSON)
	w.tunnelAndBrowser()
	return w, home
}

func (w *world) boxNames(t *testing.T) string {
	t.Helper()
	reg, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(w.cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range reg.Boxes() {
		names = append(names, b.Name)
	}
	return strings.Join(names, " ")
}

var statesPart = regexp.MustCompile(`&boxes=gone:\d+,jump:\d+,prod:49390,vm:\d+&seen=\d+&off=gone&unsure=jump&kept=[a-z,]+&switch=(\d+)/([A-Za-z0-9_-]{43})`)

func TestALinkSaysWhichBoxesAnswer(t *testing.T) {
	w, _ := manageWorld(t)
	stop := w.start(t, "prod")
	link := w.pageLink(t)
	if stop(); !statesPart.MatchString(link) {
		t.Errorf("%q", link)
	}
}

func TestThePageRemovesABoxAndItsDataOnlyThroughTheServicesOwnQuestion(t *testing.T) {
	w, home := manageWorld(t)
	var later atomic.Int64
	now := w.h.Env.Now
	w.h.Env.Now = func() time.Time { return now().Add(time.Duration(later.Load())) }
	stop := w.start(t, "prod")
	defer stop()
	m := statesPart.FindStringSubmatch(w.pageLink(t))
	if m == nil {
		t.Fatal("the link names no service")
	}
	service, secret := "http://127.0.0.1:"+m[1], m[2]
	const page = "http://127.0.0.1:49390/"
	ask := func(path string) (*http.Response, string, string) {
		t.Helper()
		res := get(t, "GET", service+path, nil)
		body, _ := io.ReadAll(res.Body)
		nonce := ""
		if n := nonceField.FindStringSubmatch(string(body)); n != nil {
			nonce = n[1]
		}
		return res, string(body), nonce
	}
	post := func(path string, form url.Values, edit func(*http.Request)) *http.Response {
		t.Helper()
		return get(t, "POST", service+path, func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", service)
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			if edit != nil {
				edit(r)
			}
		})
	}
	remove, purge := "/remove/"+secret+"/prod/", "/purge/"+secret+"/prod/"

	// a question changes nothing, and no other page may hold it in a frame
	res, body, nonce := ask(remove + "gone")
	if res.StatusCode != 200 || nonce == "" || !strings.Contains(body, "Remove gone from the list?") || !strings.Contains(body, `name="purge"`) {
		t.Fatalf("%d %q", res.StatusCode, body)
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "form-action 'self' "+page+";") || !strings.Contains(csp, "default-src 'none'") || res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("headers %v", res.Header)
	}
	if got := w.boxNames(t); got != "gone jump prod vm" {
		t.Fatalf("a question removed a box: %q", got)
	}

	form := url.Values{"nonce": {nonce}}
	for name, c := range map[string]struct {
		path   string
		form   url.Values
		edit   func(*http.Request)
		status int
	}{
		"a box's page":     {remove + "gone", form, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, 403},
		"another origin":   {remove + "gone", form, func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:49390") }, 403},
		"no origin":        {remove + "gone", form, func(r *http.Request) { r.Header.Del("Origin") }, 403},
		"a script":         {remove + "gone", form, func(r *http.Request) { r.Header.Set("Sec-Fetch-Mode", "cors") }, 403},
		"a large body":     {remove + "gone", url.Values{"nonce": {nonce}, "x": {strings.Repeat("x", 2000)}}, nil, 403},
		"no nonce":         {remove + "gone", url.Values{}, nil, 409},
		"another box":      {remove + "vm", form, nil, 409},
		"another question": {purge + "gone", form, nil, 409},
		"another token":    {"/remove/" + strings.Repeat("x", 43) + "/prod/gone", form, nil, 404},
		"no open page":     {"/remove/" + secret + "/vm/gone", form, nil, 404},
		"its own box":      {remove + "prod", form, nil, 409},
		"a check":          {"/boxes/" + secret + "/prod", form, nil, 405},
	} {
		if res := post(c.path, c.form, c.edit); res.StatusCode != c.status || res.Header.Get("Location") != "" {
			t.Errorf("%s: %d %v", name, res.StatusCode, res.Header)
		}
	}
	if got := w.boxNames(t); got != "gone jump prod vm" {
		t.Fatalf("a refused answer removed a box: %q", got)
	}

	// another terminal adds a box meanwhile: the removal keeps it
	w.addBox(t, "later", "tester@later.example")
	res = post(remove+"gone", form, nil)
	where := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(where, page+"#box=prod&boxes=jump:") || !strings.HasSuffix(where, "&to=%2Fconfig%2Fboxes") || strings.Contains(where, "grant=") || !strings.Contains(where, "&kept=gone,old&") {
		t.Fatalf("%d %q", res.StatusCode, where)
	}
	if got := w.boxNames(t); got != "jump later prod vm" {
		t.Fatalf("%q", got)
	}
	if res := post(remove+"gone", form, nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("a box that is gone already leads back: %d", res.StatusCode)
	}

	// its data can go later, and a question answers once
	_, body, nonce = ask(purge + "gone")
	if !strings.Contains(body, "Delete the data kept for gone?") || strings.Contains(body, `name="purge"`) {
		t.Fatalf("%q", body)
	}
	form = url.Values{"nonce": {nonce}}
	if res := post(purge+"gone", form, nil); res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "&kept=old&") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	if res := post(purge+"gone", form, nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("the same answer twice: %d", res.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(home, ".abox", "state", "old")); err != nil {
		t.Fatal(err)
	}
	// a question is open for a few minutes, and none is asked about the page's own box
	_, _, nonce = ask(remove + "vm")
	later.Store(int64(time.Hour))
	if res := post(remove+"vm", url.Values{"nonce": {nonce}}, nil); res.StatusCode != http.StatusConflict {
		t.Fatalf("an old question: %d", res.StatusCode)
	}
	later.Store(0)
	if res, _, nonce := ask(remove + "prod"); res.StatusCode != http.StatusConflict || nonce != "" {
		t.Fatalf("its own box: %d", res.StatusCode)
	}
	// nothing to ask: the page is shown how things are
	for _, path := range []string{purge + "gone", purge + "nope", remove + "nope", "/boxes/" + secret + "/prod"} {
		if res, _, _ := ask(path); res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), page+"#box=prod&") {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
	}
	if w.mints() != 1 {
		t.Fatalf("managing the list logs in nowhere: %v", w.h.Runner.Calls())
	}
	if out := w.h.Err.String(); strings.Contains(out, secret) || !strings.Contains(out, "removed gone from this machine's registry") {
		t.Fatalf("stderr %q", out)
	}
}

// Removing a box with its data in one answer closes the tunnel that this command opened to it.
func TestRemovingABoxClosesTheTunnelToIt(t *testing.T) {
	w, home := manageWorld(t)
	if err := os.MkdirAll(filepath.Join(home, ".abox", "state", "vm"), 0o700); err != nil {
		t.Fatal(err)
	}
	isOp := func(op string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-O") && contains(c.Args, op) }
	}
	w.h.Runner.OnCmd(isOp("check")).Exits(255).Once()
	w.h.Runner.OnCmd(isOp("check")).Exits(0)
	w.h.Runner.OnCmd(isOp("exit")).Exits(0)
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && contains(c.Args, "-f") })
	stop := w.start(t, "prod")
	m := statesPart.FindStringSubmatch(w.pageLink(t))
	service, secret := "http://127.0.0.1:"+m[1], m[2]
	if res := get(t, "GET", service+"/switch/"+secret+"/vm", nil); res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "&seen=") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	res := get(t, "GET", service+"/remove/"+secret+"/prod/vm", nil)
	body, _ := io.ReadAll(res.Body)
	form := url.Values{"nonce": {nonceField.FindStringSubmatch(string(body))[1]}, "purge": {"yes"}}
	res = get(t, "POST", service+"/remove/"+secret+"/prod/vm", func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", service)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	})
	if res.StatusCode != http.StatusSeeOther || w.boxNames(t) != "gone jump prod" {
		t.Fatalf("%d %q", res.StatusCode, w.boxNames(t))
	}
	if _, err := os.Stat(filepath.Join(home, ".abox", "state", "vm")); err == nil {
		t.Fatal("its data is still here")
	}
	if len(w.tunnelCalls("exit")) != 1 || !strings.Contains(w.h.Err.String(), "tunnel to vm closed") {
		t.Fatalf("stderr %q", w.h.Err.String())
	}
	if stop(); len(w.tunnelCalls("exit")) != 1 {
		t.Fatal("the tunnel was closed twice")
	}
}
