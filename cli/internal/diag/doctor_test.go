package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// Oracles: the recorded worlds of cli/testdata/golden/diag/doctor.

// no cost: the catalog is unavailable in a test, so the price check warns
const doctorConfig = `{
  "schema_version": 4,
  "admin_user": "tester",
  "repos": [],
  "providers": {
    "deepseek": {
      "env": ["DEEPSEEK_API_KEY"],
      "settings": {"baseURL": "https://api.deepseek.com"},
      "models": {"flash": {"modelID": "deepseek-flash", "name": "DeepSeek Flash"}}
    }
  },
  "limits": {"max_fix_loops": 2, "max_cost_per_run_usd": 2, "max_cost_per_day_usd": 15},
  "extensions": {"docker": {}, "hindsight": {"ports": {"ui": 9999}},
    "opencode": {"models": {"default": "deepseek/deepseek-flash", "small": ""}}}
}`

// The zero value answers nothing, as the sandbox's OpenCode shim does.
type fakeCatalog struct {
	answer *box.HarnessCatalog
	ok     bool
}

func (f fakeCatalog) Ask(box.CatalogQuery) (*box.HarnessCatalog, bool) { return f.answer, f.ok }

type doctorWorld struct {
	t           *testing.T
	root        string
	p           box.Paths
	env         map[string]string
	run         *systest.FakeRunner
	sess        sys.Session
	d           *Doctor
	out         bytes.Buffer
	err         bytes.Buffer
	repo        string
	adminConfig string

	machine      string
	distro       string
	binarySays   string
	passwd       string
	agentsPasswd string // the agents' account's passwd line ("" when it does not exist)
	webPasswd    string // the web account's, likewise
	devPasswd    string // the person's account's, likewise
	passwdOK     bool
	// groupLines: the group database's lines getent answers, by name (none: no such group)
	groupLines  map[string]string
	groups      string
	groupsOK    bool
	serverProbe func(sys.Cmd) sys.Result
	checkRun    func(sys.Cmd) sys.Result // an extension's command check (its abox-check-* unit)
	// host: the repo host the cli binding names, served at the first dial of the box's path
	host *contracttest.RepoHostFake
	// hostSock: a short folder's socket (a temporary tree's is too long for a Unix socket on macOS)
	hostSock string
	hostID   string
}

// hostFolder: the providers' sockets of repo-host@1 (below the box's root).
const hostFolder = "/run/abox-svc/repo-host-1"

// tokenRows: a healthy token's checks, as the github extension says them.
func tokenRows() []contracttest.FakeCheck {
	return []contracttest.FakeCheck{
		{Name: "github credential", Level: "ok", Text: "sealed; token accepted (login abox-test-bot)"},
		{Name: "token reach", Level: "ok", Text: "the token can push only to configured repositories"},
	}
}

// bindHost serves w.host as github's repo-host@1 socket, or removes it (no provider).
func (w *doctorWorld) bindHost(bound bool) {
	w.t.Helper()
	folder := filepath.Join(w.root, filepath.FromSlash(hostFolder))
	_ = os.RemoveAll(folder)
	if !bound {
		return
	}
	dir := contracttest.ShortDir(w.t)
	id := w.hostID
	if id == "" {
		id = "github"
	}
	w.hostSock = filepath.Join(dir, id+".sock")
	contracttest.Serve(w.t, w.hostSock, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { w.host.ServeHTTP(rw, r) }))
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink(dir, folder); err != nil {
		w.t.Fatal(err)
	}
}

// asked: the repo host's requests, by path ("/checks"), with their queries.
func (w *doctorWorld) asked(path string) []string {
	var out []string
	for _, r := range w.host.Seen() {
		if target := strings.TrimPrefix(r, "GET "); strings.HasPrefix(target, path+"?") || target == path {
			out = append(out, target)
		}
	}
	return out
}

func newDoctorWorld(t *testing.T) *doctorWorld {
	t.Helper()
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	w := &doctorWorld{
		t:          t,
		root:       root,
		repo:       repo,
		machine:    "x86_64",
		distro:     "ID=debian\nVERSION_ID=\"12\"\n",
		binarySays: "abox 1.2.3-dev\n",
		passwdOK:   true,
		groupsOK:   true,
		host:       &contracttest.RepoHostFake{Checks: tokenRows()},
	}
	w.env = map[string]string{
		"ABOX_ROOT":       root,
		"ABOX_TEST":       "1",
		"ABOX_USER":       "abox",
		"ABOX_GROUP":      "abox",
		"ABOX_UID_NUM":    "1001",
		"ABOX_ADMIN_USER": "tester",
		"ABOX_SRC":        repo,
		"ABOX_OS_RELEASE": filepath.Join(root, "etc", "os-release"),
	}
	if _, err := box.PathsFromEnv(w.getenv, nil); err != nil {
		t.Fatal(err)
	}
	p, _ := box.PathsFromEnv(w.getenv, nil)
	w.p = p

	for _, dir := range []string{
		filepath.Dir(p.Instance),
		p.LogDir, p.StateDir, p.Credstore,
		filepath.Join(root, "home", "tester", ".abox"),
		filepath.Join(root, "usr", "local", "bin"),
		filepath.Join(root, "var", "lib", "hindsight", "postgres"),
		filepath.Join(root, "var", "lib", "hindsight", "hf-cache"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.write("etc/os-release", w.distro, 0o644)
	w.writeManifest()

	agents := box.AgentAccount{User: "abox-agent", Group: "abox-agent", UID: "1002", Home: w.agentsHome()}
	dev := box.DevAccount{User: "abox-dev", Group: "abox-dev", UID: "1003", Home: w.devHome()}
	for _, row := range slices.Concat(box.OwnedRows(p, true, "root"), box.AgentManifestRows(agents, true), box.DevManifestRows(dev)) {
		if err := os.MkdirAll(row.Path, row.Mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(row.Path, row.Mode); err != nil {
			t.Fatal(err)
		}
	}

	w.write("etc/abox/config.json", doctorConfig, 0o644)
	w.write("home/tester/.abox/config.json", doctorConfig, 0o600)
	for _, cred := range []string{"github_token", "opencode_server_password", "provider_deepseek"} {
		w.write(filepath.Join("etc", "credstore.encrypted", box.CredentialFile(cred)), "sealed\n", 0o600)
	}

	w.write("opt/abox/bin/abox", "binary\n", 0o755)
	w.write("opt/abox/VERSION", "1.2.3-dev\n", 0o644)
	w.write("opt/abox/opencode/bin/opencode", "opencode\n", 0o755)
	// the engine's record of the harness's pinned npm package (hostpkg.NpmMarker: name, version, integrity)
	w.write("opt/abox/opencode/.abox-npm", opencodeMarker("2.4.1"), 0o444)
	// and its client's pin (the extension's own, loaded by its path)
	w.write("opt/abox/opencode/client/.abox-npm", "@opencode/client 2.4.1 sha512-VKMsNqK8p8EplzwhS3rKBtnBR08Xiz76r6yJ/eZ/7hNF5CTdvWVEjVKZB6dTp5CJ/fyGJBaVPtSPiBaNmhWU+g==\npackage.json\n", 0o444)
	// the harness: the opencode extension's unit, its environment quoted as the engine renders it
	w.write("etc/systemd/system/abox-opencode.service", "[Service]\nEnvironment=\"DO_NOT_TRACK=1\"\nEnvironment=\"DISABLE_TELEMETRY=1\"\n"+
		"Environment=\"DISABLE_ERROR_REPORTING=1\"\nEnvironment=\"OTEL_SDK_DISABLED=true\"\nEnvironment=\"OPENCODE_DISABLE_AUTOUPDATE=1\"\n"+
		"Environment=\"OPENCODE_DISABLE_PROJECT_CONFIG=1\"\nEnvironment=\"NO_COLOR=1\"\n", 0o644)
	w.write("opt/abox/runner/node_modules/.bin/tsx", "tsx\n", 0o755)
	// the shipped extensions, linked (a copy per world doubled the package's time)
	if err := os.MkdirAll(filepath.Join(root, "opt", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "extensions"), filepath.Join(root, "opt", "abox", "extensions")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(p.Bin, "abox"), filepath.Join(p.LocalBin, "abox")); err != nil {
		t.Fatal(err)
	}

	w.renderHarness()

	w.run = &systest.FakeRunner{}
	w.run.RealRender()
	w.run.On("systemctl", "--version").Prints("systemd 259 (259.9-0ubuntu0.1)\n") // PrivatePIDs= in the drop-ins it compares
	w.run.On("uname", "-m").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(w.machine + "\n")} })
	w.run.On("getent", "passwd").Responds(func(c sys.Cmd) sys.Result {
		if len(c.Args) >= 2 && (c.Args[1] == "abox-agent" || c.Args[1] == "1002") && w.agentsPasswd != "" {
			return sys.Result{Stdout: []byte(w.agentsPasswd + "\n")}
		}
		if len(c.Args) >= 2 && (c.Args[1] == "abox-dev" || c.Args[1] == "1003") && w.devPasswd != "" {
			return sys.Result{Stdout: []byte(w.devPasswd + "\n")}
		}
		if len(c.Args) >= 2 && (c.Args[1] == "abox-web" || c.Args[1] == "999") && w.webPasswd != "" {
			return sys.Result{Stdout: []byte(w.webPasswd + "\n")}
		}
		if !w.passwdOK || len(c.Args) < 2 || c.Args[1] != "abox" && c.Args[1] != "1001" {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{Stdout: []byte(w.passwd + "\n")}
	})
	// no adm (ABOX_LOG_GROUP's fallback); the providers' groups a test names (groupLines)
	w.run.On("getent", "group").Responds(func(c sys.Cmd) sys.Result {
		if len(c.Args) >= 2 && w.groupLines[c.Args[1]] != "" {
			return sys.Result{Stdout: []byte(w.groupLines[c.Args[1]] + "\n")}
		}
		return sys.Result{ExitCode: 1}
	})
	w.run.On("id", "-nG").Responds(func(sys.Cmd) sys.Result {
		if !w.groupsOK {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{Stdout: []byte(w.groups + "\n")}
	})
	w.run.On(filepath.Join(p.Bin, "abox"), "version").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(w.binarySays)}
	})
	w.run.On(filepath.Join(p.Tree, "runner", "node_modules", ".bin", "tsx")).Responds(func(c sys.Cmd) sys.Result {
		if len(c.Args) > 0 && strings.HasSuffix(c.Args[0], "doctor.ts") {
			if w.serverProbe == nil {
				t.Errorf("an unexpected harness probe: %s", strings.Join(c.Args, " "))
				return sys.Result{ExitCode: 1}
			}
			return w.serverProbe(c)
		}
		return sys.Result{}
	})
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		joined := strings.Join(c.Args, " ")
		switch {
		case strings.Contains(joined, " --unit=abox-check-"):
			if w.checkRun == nil {
				t.Errorf("an unexpected command check: %s", joined)
				return sys.Result{ExitCode: 1}
			}
			return w.checkRun(c)
		default:
			// the GitHub credential is the repo host's: the doctor runs no probe of its own
			t.Errorf("an unexpected probe: %s", joined)
			return sys.Result{ExitCode: 1}
		}
	})
	w.sess = sys.Session{
		In:     strings.NewReader(""),
		Out:    &w.out,
		Err:    &w.err,
		Getenv: w.getenv,
		Now:    func() time.Time { return time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC) },
		FS:     sys.OSFS{NoSync: true},
		Runner: w.run,
		HTTP:   sys.StubViaRunner{},
	}
	w.passwd = "abox:x:1001:1001:abox-service-account:" + p.Home + ":/usr/sbin/nologin"
	w.agentsPasswd = "abox-agent:x:1002:1002:abox-agent-account:" + w.agentsHome() + ":/usr/sbin/nologin"
	w.webPasswd = "abox-web:x:999:999:abox-web-account:/nonexistent:/usr/sbin/nologin"
	w.devPasswd = "abox-dev:x:1003:1003:abox-dev-account:" + w.devHome() + ":/usr/sbin/nologin"
	w.adminConfig = filepath.Join(root, "home", "tester", ".abox", "config.json")
	w.bindHost(true)
	w.newDoctor()
	return w
}

// newDoctor starts a fresh run: call it after changing a port or location in w.env.
func (w *doctorWorld) newDoctor() { w.t.Helper(); w.newDoctorAs(false) }

// newDoctorAs starts a fresh run, root's (sudo abox doctor) or not.
func (w *doctorWorld) newDoctorAs(root bool) {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	w.p = p
	w.d = NewDoctor(context.Background(), w.sess, p, root, DoctorOptions{
		AdminUser:    "tester",
		AdminHome:    filepath.Join(w.root, "home", "tester"),
		ProbeProgram: filepath.Join(p.Bin, "abox"),
		Cat:          fakeCatalog{},
		CommandCheck: engine.CommandCheckOf,
	})
}

func (w *doctorWorld) getenv(key string) string { return w.env[key] }

func (w *doctorWorld) write(rel, body string, mode os.FileMode) {
	w.t.Helper()
	path := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	_ = os.Chmod(path, 0o644) // a rendered file is root's 0444: the test's write replaces it
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *doctorWorld) writeManifest(extra ...string) {
	w.t.Helper()
	body := `{"schema":"abox/instance@1","schema_version":1,` +
		`"install_id":"00000000-0000-4000-8000-000000000001",` +
		`"account":{"name":"abox","uid":1001,"group":"abox","home":"` + w.p.Home + `","marker":"abox-service-account"},` +
		`"agent_account":{"name":"abox-agent","uid":1002,"group":"abox-agent","home":"` + w.agentsHome() + `","marker":"abox-agent-account"},` +
		`"dev_account":{"name":"abox-dev","uid":1003,"group":"abox-dev","home":"` + w.devHome() + `","marker":"abox-dev-account"},` +
		`"web_account":{"name":"abox-web","uid":999,"group":"abox-web","home":"/nonexistent","marker":"abox-web-account"},` +
		`"secrets":{"key":"host"}` + strings.Join(extra, "") + `}`
	w.write("etc/abox/instance.json", body+"\n", 0o644)
	if w.d != nil {
		w.d.manifestRead = false // the doctor reads the manifest once
	}
}

func (w *doctorWorld) agentsHome() string { return w.root + "/home/abox-agent" }
func (w *doctorWorld) devHome() string    { return w.root + "/home/abox-dev" }

// renderHarness writes the harness's configuration as the apply renders it, cached per inputs.
func (w *doctorWorld) renderHarness() {
	w.t.Helper()
	files := func(dir string) map[string]string {
		out := map[string]string{}
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				data, _ := os.ReadFile(p)
				rel, _ := filepath.Rel(w.root, p)
				out[rel] = strings.ReplaceAll(string(data), w.root, "<ROOT>")
			}
			return nil
		})
		return out
	}
	var key strings.Builder
	for _, rel := range []string{"etc/abox/config.json", "etc/abox/instance.json"} {
		data, _ := os.ReadFile(filepath.Join(w.root, rel))
		key.WriteString(strings.ReplaceAll(string(data), w.root, "<ROOT>") + "\x00")
	}
	layer := files(filepath.Join(w.root, "etc", "abox", "opencode-admin"))
	for _, rel := range slices.Sorted(maps.Keys(layer)) {
		key.WriteString(rel + "\x00" + layer[rel] + "\x00")
	}
	if done, ok := rendered.Load(key.String()); ok {
		for rel, text := range done.(map[string]string) {
			mode := os.FileMode(0o444) // root's, the config folder's; a home file is the agents' 0600
			if !strings.HasPrefix(rel, "etc/") {
				mode = 0o600
			}
			w.write(rel, strings.ReplaceAll(text, "<ROOT>", w.root), mode)
		}
		return
	}
	home := w.agentsHome()
	before := files(home)
	run := &systest.FakeRunner{}
	run.RealRender()
	run.OnCmd(func(sys.Cmd) bool { return true }) // its check (the world's tsx) passes; no unit to restart
	var said strings.Builder
	b := apply.New(context.Background(), sys.Session{Out: io.Discard, Err: &said, Getenv: w.getenv, FS: sys.OSFS{NoSync: true}, Runner: run}, w.p, false)
	b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	if err := b.ConvergeHarnessFiles(w.p.ConfigDeployed); err != nil {
		w.t.Fatalf("the test's configuration does not render: %v %s", err, said.String())
	}
	done := files(filepath.Join(w.root, "etc", "abox", "opencode"))
	for rel, text := range files(home) {
		if before[rel] != text {
			done[rel] = text
		}
	}
	rendered.Store(key.String(), done)
}

var rendered sync.Map

func (w *doctorWorld) checkup(fn func(*Doctor)) Checkup {
	fn(w.d)
	return w.d.report
}

func wantChecks(t *testing.T, got []Check, want ...Check) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("checks:\n got %s\nwant %s", showChecks(got), showChecks(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("check %d:\n got %+v\nwant %+v\n(all: %s)", i, got[i], want[i], showChecks(got))
		}
	}
}

func showChecks(list []Check) string {
	var b strings.Builder
	for _, c := range list {
		fmt.Fprintf(&b, "\n  [%s] %s — %s", c.Status, c.Name, c.Detail)
	}
	return b.String()
}

func wantCall(t *testing.T, w *doctorWorld, substr string) {
	t.Helper()
	for _, call := range w.run.Calls() {
		if strings.Contains(call, substr) {
			return
		}
	}
	t.Errorf("no call containing %q in:\n%s", substr, strings.Join(w.run.Calls(), "\n"))
}

func ok(name, detail string) Check   { return Check{StatusOK, name, detail, ""} }
func warn(name, detail string) Check { return Check{StatusWarn, name, detail, ""} }
func fail(name, detail string) Check { return Check{StatusFail, name, detail, ""} }

// of: c, about harness h (Check.Harness).
func (c Check) of(h string) Check { c.Harness = h; return c }

// Human is the whole report as text, then the summary (Live and Summary together).
func (c Checkup) Human(w io.Writer) {
	notes := c.Notes
	next := 0
	for i, ch := range c.Checks {
		for next < len(notes) && notes[next].After <= i {
			_, _ = io.WriteString(w, notes[next].Text)
			next++
		}
		writeCheck(w, ch)
	}
	for ; next < len(notes); next++ {
		_, _ = io.WriteString(w, notes[next].Text)
	}
	c.Summary(w)
}

func TestTheReportsLines(t *testing.T) {
	d := &Doctor{}
	d.ok("distribution", "debian 12")
	d.warn("model price", "a model has no price")
	d.note("    [fail] /a dir mode 700, expected 0755\n")
	d.fail("manifest", "drift detected")

	var human bytes.Buffer
	d.report.Human(&human)
	want := "  [ok]   distribution — debian 12\n" +
		"  [warn] model price — a model has no price\n" +
		"    [fail] /a dir mode 700, expected 0755\n" +
		"  [fail] manifest — drift detected\n" +
		"\ndoctor: 1 ok, 0 planned, 1 warning(s), 1 failure(s)\n"
	if human.String() != want {
		t.Errorf("human output:\n--- got\n%s\n--- want\n%s", human.String(), want)
	}
	if !d.report.Failed() {
		t.Error("a failed check did not fail the report")
	}
}

func TestTheFrameworkEscapesAndKeepsTheJSONShape(t *testing.T) {
	d := &Doctor{}
	d.ok("distribution", "debian 12")
	d.check(StatusWarn, "a\x1b]0;pwned\x07name", "detail\xc2\x9b2J")
	d.ok("model price", "providers.<id>.models.<m>")
	out := d.report.JSON()
	want := `{
  "ok": 2,
  "warn": 1,
  "plan": 0,
  "fail": 0,
  "checks": [
    {
      "status": "ok",
      "name": "distribution",
      "detail": "debian 12"
    },
    {
      "status": "warn",
      "name": "a?]0;pwned?name",
      "detail": "detail?2J"
    },
    {
      "status": "ok",
      "name": "model price",
      "detail": "providers.<id>.models.<m>"
    }
  ]
}
`
	if string(out) != want {
		t.Errorf("json:\n--- got\n%s\n--- want\n%s", out, want)
	}
	if !json.Valid(out) {
		t.Error("the doctor's JSON is not valid JSON")
	}
}

func TestTheFoundationChecksRunInOrder(t *testing.T) {
	w := newDoctorWorldWithoutPhase2(t)
	got := w.d.Run()
	var names []string
	for _, c := range got.Checks {
		names = append(names, c.Name)
	}
	want := []string{
		"distribution", "architecture", "instance manifest", "manifest drift", "service account", "agents account", "dev account",
		"web account", "manifest", "tool tree", "abox binary", "cli", "admin config", "deployed config",
		"telemetry", "github credential", "token reach", "provider deepseek", "model price",
		"server credential", "credential sealing", "code-host login",
		"OpenCode", "OpenCode", "OpenCode config", "skills store", "repositories", "people", "logs",
	}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Errorf("order:\n got %v\nwant %v\n%s", names, want, showChecks(got.Checks))
	}
}

func TestCheckPlatform(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkPlatform).Checks,
		ok("distribution", "debian 12"), ok("architecture", "x86_64"))
	wantCall(t, w, "uname -m")

	w = newDoctorWorld(t)
	w.write("etc/os-release", "ID=ubuntu\nVERSION_ID=\"22.04\"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkPlatform).Checks,
		warn("distribution", "ubuntu 22.04 is outside the supported set (Ubuntu 24.04/26.04, Debian 12/13)"),
		ok("architecture", "x86_64"))

	w = newDoctorWorld(t)
	w.env["ABOX_OS_RELEASE"] = filepath.Join(w.root, "no-os-release")
	w.machine = "riscv64"
	wantChecks(t, w.checkup((*Doctor).checkPlatform).Checks,
		warn("distribution", "cannot read "+w.env["ABOX_OS_RELEASE"]),
		fail("architecture", "riscv64 is not supported (x86_64 or aarch64)"))
}

func TestCheckInstance(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkInstance).Checks,
		ok("instance manifest", "00000000-0000-4000-8000-000000000001"))

	invalid := newDoctorWorld(t)
	invalid.write("etc/abox/instance.json", `{"schema":"not-abox/instance@1"}`+"\n", 0o644)
	wantChecks(t, invalid.checkup((*Doctor).checkInstance).Checks,
		fail("instance manifest", filepath.Join(invalid.p.Instance)+" is not valid abox/instance@1"))

	mistyped := newDoctorWorld(t)
	mistyped.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"units":"abox-agentd.service"}`+"\n", 0o644)
	wantChecks(t, mistyped.checkup((*Doctor).checkInstance).Checks,
		fail("instance manifest", mistyped.p.Instance+" is not valid abox/instance@1: units: not a list"))

	w2 := newDoctorWorldWithoutPhase2(t)
	_ = os.Remove(w2.p.Instance)
	wantChecks(t, w2.checkup((*Doctor).checkInstance).Checks,
		fail("instance manifest", "missing "+w2.p.Instance))

	// an empty, missing or null install_id is "?"
	empty := newDoctorWorld(t)
	empty.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"install_id":""}`+"\n", 0o644)
	wantChecks(t, empty.checkup((*Doctor).checkInstance).Checks, ok("instance manifest", "?"))
	none := newDoctorWorld(t)
	none.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"install_id":null}`+"\n", 0o644)
	wantChecks(t, none.checkup((*Doctor).checkInstance).Checks, ok("instance manifest", "?"))

	w3 := newDoctorWorldWithoutPhase2(t)
	_ = os.Remove(w3.p.Instance)
	w3.write("etc/systemd/system/abox-web.service", "[Unit]\n", 0o644)
	wantChecks(t, w3.checkup((*Doctor).checkInstance).Checks,
		warn("instance manifest", "no "+w3.p.Instance+" although abox's units are installed"))
}

func newDoctorWorldWithoutPhase2(t *testing.T) *doctorWorld {
	w := newDoctorWorld(t)
	for _, path := range box.Phase2Paths(w.p) {
		_ = os.Remove(path)
	}
	return w
}

func TestCheckInstanceDrift(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkInstanceDrift).Checks,
		ok("manifest drift", "every recorded object exists"))

	drift := newDoctorWorld(t)
	drift.writeManifest(`,"paths":[{"path":"` + drift.p.Home + `"},{"path":"` + filepath.Join(drift.root, "gone") + `"}],"units":["abox-web.service"]`)
	wantChecks(t, drift.checkup((*Doctor).checkInstanceDrift).Checks,
		fail("manifest drift", "missing: "+filepath.Join(drift.root, "gone")+" "+filepath.Join(drift.p.Systemd, "abox-web.service")))
}

// After a boot /run is empty: abox owns nothing there, so neither manifest check misses anything.
func TestNothingUnderRunIsMissedAfterABoot(t *testing.T) {
	w := newDoctorWorld(t)
	run := filepath.Join(w.root, "run")
	if err := os.RemoveAll(run); err != nil {
		t.Fatal(err)
	}
	for _, row := range box.OwnedRows(w.p, true, "root") {
		if strings.HasPrefix(row.Path, run+"/") {
			t.Errorf("an ownership row under /run: %s", row.Path)
		}
	}
	wantChecks(t, w.checkup((*Doctor).checkInstanceDrift).Checks, ok("manifest drift", "every recorded object exists"))
	wantChecks(t, newDoctorWorld(t).checkup((*Doctor).checkManifest).Checks, ok("manifest", "ownership and modes match"))
}

func TestCheckAccount(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		ok("service account", "abox (marker, nologin, no supplementary groups)"))
	wantCall(t, w, "getent passwd abox")

	w = newDoctorWorld(t)
	w.writeManifest()
	if err := os.Chmod(w.p.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		fail("service account", "abox marker is present but home/mode/shell/groups drift"))

	w = newDoctorWorld(t)
	w.passwd = "abox:x:1001:1001:no marker:" + w.p.Home + ":/usr/sbin/nologin"
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		fail("service account", "abox exists without the abox-service-account marker"))

	w = newDoctorWorld(t)
	w.passwdOK = false
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		fail("service account", "abox is recorded but does not exist"))

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groups = "abox extra"
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		fail("service account", "abox marker is present but home/mode/shell/groups drift"))

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groupsOK = false
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		ok("service account", "abox (marker, nologin, no supplementary groups)"))

	w = newDoctorWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"not-abox/instance@1"}`+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
		fail("service account", "instance manifest has no account"))

	// a home that is a symbolic link to a 0750 directory: the link's own mode (777) is read
	w = newDoctorWorld(t)
	linkRow(t, w.p.Home)
	if linkMode(t, w.p.Home) != "750" {
		wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
			fail("service account", "abox marker is present but home/mode/shell/groups drift"))
	}

	w = newDoctorWorld(t)
	if setMode(t, w.p.Home, 0o2750) {
		wantChecks(t, w.checkup((*Doctor).checkAccount).Checks,
			fail("service account", "abox marker is present but home/mode/shell/groups drift"))
	}
}

func linkRow(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir+".real", info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+".real", dir); err != nil {
		t.Fatal(err)
	}
}

func linkMode(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%o", unixMode(info.Mode()))
}

// setMode says whether the system kept the special bits.
func setMode(t *testing.T, path string, mode os.FileMode) bool {
	t.Helper()
	perm := mode.Perm()
	if mode&0o2000 != 0 {
		perm |= os.ModeSetgid
	}
	if mode&0o4000 != 0 {
		perm |= os.ModeSetuid
	}
	if mode&0o1000 != 0 {
		perm |= os.ModeSticky
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if unixMode(info.Mode()) != uint32(mode) {
		t.Logf("%s: the system did not keep mode %o (%o); skipped", path, mode, unixMode(info.Mode()))
		return false
	}
	return true
}

func TestCheckManifest(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkManifest).Checks,
		ok("manifest", "ownership and modes match"))

	w = newDoctorWorld(t)
	if err := os.Chmod(w.p.Bin, 0o700); err != nil {
		t.Fatal(err)
	}
	got := w.checkup((*Doctor).checkManifest)
	wantChecks(t, got.Checks, fail("manifest", "drift detected. Run sudo abox doctor --fix"))
	if len(got.Notes) != 1 {
		t.Fatalf("drift lines: %v", got.Notes)
	}
	if want := "      [fail] " + w.p.Bin + " mode 700, expected 0755\n"; got.Notes[0].Text != want {
		t.Errorf("drift line:\n got %q\nwant %q", got.Notes[0].Text, want)
	}

	w = newDoctorWorld(t)
	if setMode(t, w.p.Bin, 0o2755) {
		got = w.checkup((*Doctor).checkManifest)
		wantChecks(t, got.Checks, fail("manifest", "drift detected. Run sudo abox doctor --fix"))
		if len(got.Notes) != 1 || got.Notes[0].Text != "      [fail] "+w.p.Bin+" mode 2755, expected 0755\n" {
			t.Errorf("setgid drift lines: %+v", got.Notes)
		}
	}

	w = newDoctorWorld(t)
	linkRow(t, w.p.LogDir)
	got = w.checkup((*Doctor).checkManifest)
	wantChecks(t, got.Checks, fail("manifest", "drift detected. Run sudo abox doctor --fix"))
	if want := "      [fail] " + w.p.LogDir + " mode " + linkMode(t, w.p.LogDir) + ", expected 0750\n"; len(got.Notes) != 1 || got.Notes[0].Text != want {
		t.Errorf("linked row's drift lines: %+v, want %q", got.Notes, want)
	}

	// outside the test sandbox the owner is checked: an id with no name is GNU stat's UNKNOWN
	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	// whoever runs the test: 1001, a usual id for a person, is the service account's in this world
	w.passwdOK, w.agentsPasswd, w.devPasswd, w.webPasswd = false, "", "", ""
	got = w.checkup((*Doctor).checkManifest)
	if len(got.Notes) == 0 || got.Notes[0].Text != "      [fail] "+w.p.Tree+" owner UNKNOWN:UNKNOWN, expected root:root\n" {
		t.Errorf("owner drift line: %+v", got.Notes)
	}
}

// The harness's reserved_home folders are covered by the ownership check when they exist: a link is drift; a missing
// one is the harness's to make.
func TestTheManifestCoversTheHarnesssReservedHome(t *testing.T) {
	w := newDoctorWorld(t)
	cfg := filepath.Join(w.agentsHome(), ".config", "opencode")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", cfg); err != nil {
		t.Fatal(err)
	}
	got := w.checkup((*Doctor).checkManifest)
	wantChecks(t, got.Checks, fail("manifest", "drift detected. Run sudo abox doctor --fix"))
	if want := "      [fail] " + cfg + " is a link (the harness's reserved home is the agents' own folder)\n"; len(got.Notes) != 1 || got.Notes[0].Text != want {
		t.Errorf("drift lines: %+v, want %q", got.Notes, want)
	}
}

func TestCheckTree(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkTree).Checks,
		ok("tool tree", w.p.Tree),
		ok("abox binary", "abox 1.2.3-dev"),
		ok("cli", filepath.Join(w.p.LocalBin, "abox")))
	wantCall(t, w, filepath.Join(w.p.Bin, "abox")+" version")

	w = newDoctorWorld(t)
	if err := os.Remove(filepath.Join(w.p.Bin, "abox")); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkTree).Checks,
		fail("tool tree", "missing: "+filepath.Join(w.p.Bin, "abox")),
		fail("abox binary", filepath.Join(w.p.Bin, "abox")+" is missing or not executable. Reinstall this release"),
		ok("cli", filepath.Join(w.p.LocalBin, "abox")))

	w = newDoctorWorld(t)
	w.binarySays = "abox 9.9.9\n"
	wantChecks(t, w.checkup((*Doctor).checkTree).Checks,
		ok("tool tree", w.p.Tree),
		fail("abox binary", w.p.Bin+"/abox reports 'abox 9.9.9', but the release tree is abox 1.2.3-dev. Reinstall this release"),
		ok("cli", filepath.Join(w.p.LocalBin, "abox")))

	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.p.LocalBin, "abox"))
	w.write("usr/local/bin/abox", "not a link\n", 0o755)
	got := w.checkup((*Doctor).checkTree)
	if want := warn("cli", filepath.Join(w.p.LocalBin, "abox")+" is not a symlink"); len(got.Checks) != 3 || got.Checks[2] != want {
		t.Errorf("cli:\n got %+v\nwant %+v", got.Checks, want)
	}
}

func TestCheckConfig(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		ok("admin config", w.adminConfig),
		ok("deployed config", w.p.ConfigDeployed))

	w = newDoctorWorld(t)
	_ = os.Remove(w.adminConfig)
	_ = os.Remove(w.p.ConfigDeployed)
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		warn("admin config", "missing "+w.adminConfig),
		fail("deployed config", "missing "+w.p.ConfigDeployed))

	w = newDoctorWorld(t)
	w.write("home/tester/.abox/config.json", `{"schema_version":1}`, 0o600)
	wantChecks(t, w.checkup((*Doctor).checkConfig).Checks,
		fail("admin config", w.adminConfig+" fails schema 4 validation: schema_version: must be 4 (and 3 more)"),
		ok("deployed config", w.p.ConfigDeployed),
		warn("config drift", "the admin source differs from the deployed configuration. Run sudo abox config sync"))
}

func TestCheckTelemetry(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkTelemetry).Checks,
		ok("telemetry", "telemetry is disabled; abox-opencode.service holds its manifest's settings"))

	w = newDoctorWorld(t)
	w.write("etc/systemd/system/abox-agentd.service", "[Unit]\nEnvironment=DO_NOT_TRACK=1\n", 0o644)
	got := w.checkup((*Doctor).checkTelemetry)
	if len(got.Checks) != 1 || !strings.Contains(got.Checks[0].Detail, "abox-agentd.service lacks DISABLE_TELEMETRY=1") {
		t.Errorf("unit: %s", showChecks(got.Checks))
	}

	// the harness's configuration file is its smoke's (checkHarnessFiles), not this check's
	w = newDoctorWorld(t)
	w.write("etc/abox/opencode/opencode.jsonc", "{}\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkTelemetry).Checks,
		ok("telemetry", "telemetry is disabled; abox-opencode.service holds its manifest's settings"))

	// a harness unit whose deployed config file is missing fails (its settings would go unchecked)
	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.root, "etc/abox/opencode/opencode.jsonc"))
	wantChecks(t, w.checkup((*Doctor).checkTelemetry).Checks,
		fail("telemetry", "abox-opencode.service's config "+filepath.Join(w.p.Etc, "opencode", "opencode.jsonc")+" is missing, so its settings are not checked. Run sudo abox config sync"))

	w = newDoctorWorld(t)
	unitEnv := "Environment=DO_NOT_TRACK=1\nEnvironment=DISABLE_TELEMETRY=1\nEnvironment=DISABLE_ERROR_REPORTING=1\n" +
		"Environment=OTEL_SDK_DISABLED=true\n"
	w.write("etc/systemd/system/abox-agentd.service", "[Service]\n"+unitEnv, 0o644)
	w.write("etc/systemd/system/abox-web.service", "[Service]\n"+strings.Replace(unitEnv, "Environment=DO_NOT_TRACK=1\n", "", 1), 0o644)
	w.write("etc/systemd/system/abox-opencode.service", "[Service]\n"+unitEnv+"Environment=OPENCODE_DISABLE_AUTOUPDATE=1\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkTelemetry).Checks,
		fail("telemetry", "abox-opencode.service lacks NO_COLOR=1; abox-opencode.service lacks OPENCODE_DISABLE_PROJECT_CONFIG=1; abox-web.service lacks DO_NOT_TRACK=1"))
}

// The GitHub rows are the repo host's (checks_github_test.go); the others are the chassis's own credentials.
func TestCheckCredentials(t *testing.T) {
	price := warn("model price", "no price for deepseek/deepseek-flash: its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one")
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkCredentials).Checks,
		ok("github credential", "sealed; token accepted (login abox-test-bot)"),
		ok("token reach", "the token can push only to configured repositories"),
		ok("provider deepseek", "key sealed (provider_deepseek)"),
		price,
		ok("server credential", "opencode_server_password sealed"),
		ok("credential sealing", "key mode host. The key is the file /var/lib/systemd/credential.secret, so the credentials are as safe as that disk"))

	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.p.Credstore, box.CredentialFile("provider_deepseek")))
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, "provider deepseek"),
		warn("provider deepseek", "no key sealed. Run sudo abox provider login deepseek"))

	w = newDoctorWorld(t)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"default": "deepseek/deepseek-flash"`, `"default": ""`, 1), 0o644)
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, "model", "model price", "provider deepseek"),
		warn("model", "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>").of("opencode"))

	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.p.Credstore, box.CredentialFile("opencode_server_password")))
	if got := only(w.checkup((*Doctor).checkCredentials).Checks, "server credential"); len(got) != 1 || got[0].Status != StatusFail {
		t.Errorf("server: %s", showChecks(got))
	}

	w = newDoctorWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"install_id":"x","account":{"name":"abox","uid":1001,"group":"abox","home":"`+w.p.Home+`"}}`+"\n", 0o644)
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, "credential sealing"),
		warn("credential sealing", "the key mode is not recorded. Seal a credential again with sudo abox auth set, or reinstall"))
}

func TestCheckCredentialsReadsTheAdminsConfig(t *testing.T) {
	w := newDoctorWorld(t)
	_ = os.Remove(w.p.ConfigDeployed)
	got := w.checkup((*Doctor).checkCredentials)
	wantChecks(t, only(got.Checks, "provider deepseek"), ok("provider deepseek", "key sealed (provider_deepseek)"))
}

func TestCheckModelPricesListsEachModelOnce(t *testing.T) {
	w := newDoctorWorld(t)
	cfg := strings.Replace(doctorConfig, `"models": {"flash": {"modelID": "deepseek-flash", "name": "DeepSeek Flash"}}`,
		`"models": {"pro": {"modelID": "deepseek-pro"}, "flash": {"modelID": "deepseek-flash", "name": "DeepSeek Flash"}}`, 1)
	cfg = strings.Replace(cfg, `"small": ""`, `"small": "", "roles": {"reviewer": "deepseek/deepseek-pro", "lead": "deepseek/deepseek-flash"}`, 1)
	w.write("etc/abox/config.json", cfg, 0o644)
	var prices []Check
	for _, c := range w.checkup((*Doctor).checkCredentials).Checks {
		if c.Name == "model price" {
			prices = append(prices, c)
		}
	}
	wantChecks(t, prices,
		warn("model price", "no price for deepseek/deepseek-flash: its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one"),
		warn("model price", "no price for deepseek/deepseek-pro: its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one"))
}

func TestCheckHostPolicy(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		ok("code-host login", "no code-host login in the service account's home"))

	w = newDoctorWorld(t)
	w.write("home/abox/.config/gh/hosts.yml", "github.com:\n    user: tester\n    oauth_token: fake-token\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.config/gh/hosts.yml contains an OAuth token: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: sudo -u abox -H gh auth logout --hostname github.com"))

	w = newDoctorWorld(t)
	w.write("home/abox/.config/gh/hosts.yml", "github.com:\n    user: tester\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		ok("code-host login", w.p.Home+"/.config/gh/hosts.yml has no OAuth token"))

	// root refuses a link the account planted, even one that stays in its home
	w = newDoctorWorld(t)
	w.write("home/abox/.config/gh/real.yml", "github.com:\n    oauth_token: fake-token\n", 0o600)
	if err := os.Symlink(filepath.Join(w.p.Home, ".config", "gh", "real.yml"), filepath.Join(w.p.Home, ".config", "gh", "hosts.yml")); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.config/gh/hosts.yml cannot be checked (it is a symbolic link); a code-host credential there would be plain text beside the sealed one, so install and upgrade are refused until it is removed"))

	// a link above the file, out of the home, hides what is there: never "no code-host login"
	w = newDoctorWorld(t)
	w.write("outside/hosts.yml", "github.com:\n    oauth_token: fake-token\n", 0o600)
	if err := os.MkdirAll(filepath.Join(w.p.Home, ".config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.root, "outside"), filepath.Join(w.p.Home, ".config", "gh")); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.config/gh/hosts.yml cannot be checked ("+w.p.Home+"/.config/gh is a symbolic link); a code-host credential there would be plain text beside the sealed one, so install and upgrade are refused until it is removed"))

	// the agents' home is checked too: a token there is one the agents hold
	agents := "home/abox-agent/.config/gh/hosts.yml"
	w = newDoctorWorld(t)
	w.write(agents, "github.com:\n    user: tester\n    oauth_token: fake-token\n", 0o600)
	w.write("home/abox/.config/gh/hosts.yml", "github.com:\n    user: tester\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", filepath.Join(w.root, agents)+" contains an OAuth token: the agents would hold a code-host credential, so install and upgrade are refused until it is removed: sudo -u abox-agent -H gh auth logout --hostname github.com"))

	w = newDoctorWorld(t)
	w.write("home/abox-agent/.config/gh/real.yml", "github.com:\n    oauth_token: fake-token\n", 0o600)
	if err := os.Symlink(filepath.Join(w.root, "home/abox-agent/.config/gh/real.yml"), filepath.Join(w.root, agents)); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", filepath.Join(w.root, agents)+" cannot be checked (it is a symbolic link); the agents would hold a code-host credential through it, so install and upgrade are refused until it is removed"))

	w = newDoctorWorld(t)
	w.write(agents, "github.com:\n    oauth_token: fake-token\n", 0o600)
	w.write("home/abox/.config/gh/hosts.yml", "github.com:\n    oauth_token: fake-token\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.config/gh/hosts.yml contains an OAuth token: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: sudo -u abox -H gh auth logout --hostname github.com"))

	w = newDoctorWorld(t)
	w.write(agents, "github.com:\n    user: tester\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		ok("code-host login", "no code-host login in the service account's home"))
}

// Every code-host CLI's login and git's plain credential files are a login in the home, not gh's only.
func TestCheckHostPolicyNamesEveryCodeHostLogin(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("home/abox/.config/glab-cli/config.yml", "hosts:\n    gitlab.com:\n        token: fake-token\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.config/glab-cli/config.yml contains a token: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: sudo -u abox -H glab auth logout"))

	w = newDoctorWorld(t)
	w.write("home/abox-agent/.netrc", "machine codeberg.org login me password fake-token\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", filepath.Join(w.root, "home/abox-agent/.netrc")+" contains a password: the agents would hold a code-host credential, so install and upgrade are refused until it is removed: rm "+filepath.Join(w.root, "home/abox-agent/.netrc")))

	w = newDoctorWorld(t)
	w.write("home/abox/.git-credentials", "https://me:fake-token@gitea.example\n", 0o600)
	w.write("home/abox/.config/tea/config.yml", "logins:\n  - name: x\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkHostPolicy).Checks,
		fail("code-host login", w.p.Home+"/.git-credentials contains a credential: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: rm "+w.p.Home+"/.git-credentials"))
}

func TestCheckHarnessFiles(t *testing.T) {
	pinned := ok("OpenCode", "2.4.1 pinned in "+filepath.Join("<ROOT>", "opt/abox/opencode"))
	client := ok("OpenCode", "2.4.1 pinned in "+filepath.Join("<ROOT>", "opt/abox/opencode/client"))
	configOK := ok("OpenCode config", "<ETC>/opencode (its checks pass)")
	w := newDoctorWorld(t)
	at := func(c Check) Check {
		c.Detail = strings.NewReplacer("<ROOT>", w.root, "<ETC>", w.p.Etc).Replace(c.Detail)
		return c
	}
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks, at(pinned), at(client), at(configOK))
	wantCall(t, w, "export smoke")

	// the package's pin is the engine's record of it (its marker), never the binary's own word
	w = newDoctorWorld(t)
	w.write("opt/abox/opencode/.abox-npm", opencodeMarker("2.4.2"), 0o444)
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks,
		fail("OpenCode", filepath.Join(w.root, "opt/abox/opencode")+" holds 2.4.2, not the pinned 2.4.1. Run sudo abox config sync"))

	w = newDoctorWorld(t)
	w.write("opt/abox/opencode/.abox-npm", strings.Replace(opencodeMarker("2.4.1"), "sha512-", "sha512-X", 1), 0o444)
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks,
		fail("OpenCode", filepath.Join(w.root, "opt/abox/opencode")+" holds 2.4.1 of another build, not the pinned one. Run sudo abox config sync"))

	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.root, "opt/abox/opencode/.abox-npm"))
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks,
		fail("OpenCode", filepath.Join(w.root, "opt/abox/opencode")+" holds no pinned 2.4.1. Run sudo abox config sync"))

	// a configured harness whose unit is missing is a failure, also in the install's own check; none installed and
	// none configured is a box not extended yet, a warning that names the catalog's harnesses
	w = newDoctorWorld(t)
	_ = os.Remove(filepath.Join(w.p.Systemd, "abox-opencode.service"))
	w.write("etc/systemd/system/abox-agentd.service", "[Unit]\n", 0o644) // a wired box (box.Phase2Paths)
	missing := fail("harness", "the opencode unit is missing. Run sudo abox config sync to write it")
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks, missing)
	w.d.opt.AfterInstall, w.d.report = true, Checkup{}
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks, missing)
	w.write("etc/abox/config.json", bareConfig, 0o644)
	for _, after := range []bool{false, true} {
		w.d.opt.AfterInstall, w.d.report = after, Checkup{}
		wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks, warn("harness", noHarnessRow))
	}

	w = newDoctorWorld(t)
	w.write("etc/abox/opencode/opencode.jsonc", "{}\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks,
		ok("OpenCode", "2.4.1 pinned in "+filepath.Join(w.root, "opt/abox/opencode")),
		ok("OpenCode", "2.4.1 pinned in "+filepath.Join(w.root, "opt/abox/opencode/client")),
		fail("OpenCode config", w.p.Etc+"/opencode fails its checks. Run sudo abox config sync"),
		warn("OpenCode drift", "the managed config differs from the deployed config. Run sudo abox config sync"))

	const docsAgent, reviewCommand = "---\ndescription: writes docs\nmode: subagent\n---\nWrite docs.\n", "---\ndescription: reviews\n---\nReview $ARGUMENTS\n"
	merged := func() *doctorWorld {
		w := newDoctorWorld(t)
		w.write("etc/abox/opencode-admin/agents/docs.md", docsAgent, 0o644)
		w.write("etc/abox/opencode-admin/commands/review.md", reviewCommand, 0o644)
		w.renderHarness() // the apply's render merges them
		return w
	}
	w = merged()
	wantChecks(t, w.checkup((*Doctor).checkHarnessFiles).Checks,
		ok("OpenCode", "2.4.1 pinned in "+filepath.Join(w.root, "opt/abox/opencode")),
		ok("OpenCode", "2.4.1 pinned in "+filepath.Join(w.root, "opt/abox/opencode/client")),
		ok("OpenCode config", w.p.Etc+"/opencode (its checks pass)"),
		ok("admin files", "2 files in "+w.p.Etc+"/opencode-admin"))

	// a hand edit of the rendered folder is the render's drift
	w = merged()
	w.write("etc/abox/opencode/agents/docs.md", "edited by hand\n", 0o644)
	_ = os.Remove(filepath.Join(w.root, "etc/abox/opencode/commands/review.md"))
	checks := w.checkup((*Doctor).checkHarnessFiles).Checks
	if !slices.ContainsFunc(checks, func(c Check) bool { return c.Name == "OpenCode drift" && c.Status == StatusWarn }) {
		t.Errorf("no drift: %+v", checks)
	}

	// a deployed copy with problems: the harness's check names the first
	w = newDoctorWorld(t)
	w.write("etc/abox/opencode-admin/agents/docs.md", "---\ndescription: writes docs\ntools: {}\n---\nWrite docs.\n", 0o444)
	checks = w.checkup((*Doctor).checkHarnessFiles).Checks
	last := checks[len(checks)-1]
	if last.Status != StatusWarn || last.Name != "admin files" ||
		!strings.HasPrefix(last.Detail, w.p.Etc+"/opencode-admin has problems, so the harness's configuration does not render. The first one is: "+w.p.Etc+"/opencode-admin/agents/docs.md: line 3: tools is refused") {
		t.Errorf("got %+v", last)
	}
}

// opencodeMarker: hostpkg's marker of the opencode extension's npm pin at version (its linux-x64 build's integrity).
func opencodeMarker(version string) string {
	return "@opencode/cli-linux-x64 " + version + " sha512-FYQAnneVlLmqy862674vvRVkj8yHuZAFHJGV3UCGQxo8aKG58IHPKrspbxruVajnIEpb0t8PeO63H/oW4vJG5A==\nbin/opencode\n"
}

func TestCheckRepos(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkRepos).Checks,
		ok("repositories", "none are configured, so the daemon stays paused"))

	w = newDoctorWorld(t)
	w.write("etc/abox/config.json", reposConfig(`[
      {"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":["npm test"],"timeout_min":30,"enabled":true},
      {"slug":"o/off","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false}]`), 0o644)
	wantChecks(t, w.checkup((*Doctor).checkRepos).Checks,
		ok("repo o/r", "cloned at its first run"),
		ok("repo o/t", "cloned at its first run"),
		warn("tests o/r", "no test command is configured, so every PR shows \"No tests configured\" and nothing gates the change. Set repos[].test in the config"),
		ok("tests o/t", "1 test command"))

	if err := os.MkdirAll(filepath.Join(w.p.Home, "workspace", "o__r", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.d.report = Checkup{}
	if got := w.checkup((*Doctor).checkRepos); got.Checks[0] != ok("repo o/r", "cloned at its first run") {
		t.Errorf("a working tree taken for agentd's repository: %+v", got.Checks[0])
	}
	w.write("home/abox/repos/o__r.git/HEAD", "ref: refs/heads/main\n", 0o644)
	w.d.report = Checkup{}
	got := w.checkup((*Doctor).checkRepos)
	if got.Checks[0] != ok("repo o/r", "cloned") {
		t.Errorf("cloned repo: %+v", got.Checks[0])
	}
}

func TestCheckReposSkipsAnEmptySlug(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", reposConfig(`[
      {"slug":"","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":["npm test","npm run lint"],"timeout_min":30,"enabled":true}]`), 0o644)
	wantChecks(t, w.checkup((*Doctor).checkRepos).Checks,
		ok("repo o/t", "cloned at its first run"),
		ok("tests o/t", "2 test commands"))
}

func TestCheckProjects(t *testing.T) {
	w := newDoctorWorld(t)
	if got := w.checkup((*Doctor).checkProjects).Checks; len(got) != 0 {
		t.Errorf("no project shows a line: %+v", got)
	}

	w = newDoctorWorld(t)
	w.write("etc/abox/config.json", projectsConfig(t, `[
      {"slug":"o/a","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/b","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"O/Off","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false},
      {"slug":"o/c","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`,
		`[{"name":"shop","repos":["o/a","o/b"]},{"name":"tools","repos":["o/off"]}]`), 0o644)
	wantChecks(t, w.checkup((*Doctor).checkProjects).Checks,
		ok("projects", "2 projects: shop (2 repositories), tools (1 repository)"),
		warn("project tools", "O/Off is disabled, so the box does not work on it. "+
			"Run sudo abox repos set O/Off --enabled true to enable it, or sudo abox project set tools --remove O/Off"))

	w = newDoctorWorld(t)
	w.write("etc/abox/config.json", projectsConfig(t, `[
      {"slug":"o/a","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`,
		`[{"name":"shop","repos":["o/a"]}]`), 0o644)
	wantChecks(t, w.checkup((*Doctor).checkProjects).Checks, ok("projects", "1 project: shop (1 repository)"))
}

// A person of the repo host's whose entry names no account gets a warning with the command that fixes it.
func TestCheckPeopleNamesTheEntriesByLoginOnly(t *testing.T) {
	w := newDoctorWorld(t)
	contracttest.BindRepoHost(t, w.root, &contracttest.RepoHostFake{})
	cfg := projectsConfig(t, `[{"slug":"o/a","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`,
		`[{"name":"shop","repos":["o/a"],"people":[{"name":"Al B","ids":["forge:al"]}]}]`)
	w.write("etc/abox/config.json", strings.Replace(cfg, `"repos": `, `"people": [{"name":"Alice","ids":["forge:alice","slack:U1","forge:al#2"]},{"name":"Bob","ids":["forge:bob#1"]}],
  "repos": `, 1), 0o644)
	wantChecks(t, w.checkup((*Doctor).checkPeople).Checks,
		warn("people", "Alice is on the people list by login only (forge:alice), so another account that takes the login could start runs. "+
			"Run sudo abox people add Alice forge:alice to fix it to the account"),
		warn("people", "Al B is on the people list by login only (forge:al), so another account that takes the login could start runs. "+
			"Run sudo abox people add 'Al B' forge:al --project shop to fix it to the account"))
}

// The people check: a warning when nobody is listed, on the box's list or a project's; no line otherwise.
func TestCheckPeople(t *testing.T) {
	const nobody = "the people list is empty, so nobody can start a run. Run sudo abox people add NAME github:LOGIN to add someone"
	repos := `[{"slug":"o/a","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`
	for _, c := range []struct {
		what, people, projects string
		warns                  bool
	}{
		{"no people key", "", "[]", true},
		{"an empty list", `[]`, "[]", true},
		{"an empty list, a project's empty too", `[]`, `[{"name":"shop","repos":["o/a"],"people":[]}]`, true},
		{"someone on the box's list", `[{"name":"Alice","ids":["github:alice#1"]}]`, "[]", false},
		{"someone on a project's list only", `[]`, `[{"name":"shop","repos":["o/a"],"people":[{"name":"Bob","ids":["github:bob#2"]}]}]`, false},
	} {
		w := newDoctorWorld(t)
		cfg := projectsConfig(t, repos, c.projects)
		if c.people != "" {
			cfg = strings.Replace(cfg, `"repos": `, `"people": `+c.people+`,
  "repos": `, 1)
		}
		if errs := box.Validate(mustDoc(t, cfg)); len(errs) != 0 {
			t.Fatalf("%s: the test's configuration is invalid: %v", c.what, errs)
		}
		w.write("etc/abox/config.json", cfg, 0o644)
		got := w.checkup((*Doctor).checkPeople).Checks
		if c.warns {
			wantChecks(t, got, warn("people", nobody))
		} else if len(got) != 0 {
			t.Errorf("%s: no line, got %+v", c.what, got)
		}
	}
}

// projectsConfig: doctorConfig with repos and projects, valid for Validate.
func projectsConfig(t *testing.T, repos, projects string) string {
	t.Helper()
	s := strings.Replace(reposConfig(repos), `"repos": `, `"projects": `+projects+`,
  "repos": `, 1)
	if errs := box.Validate(mustDoc(t, s)); len(errs) != 0 {
		t.Fatalf("the test's configuration is invalid: %v", errs)
	}
	return s
}

func reposConfig(repos string) string {
	return strings.Replace(doctorConfig, `"repos": []`, `"repos": `+repos, 1)
}

func TestModelPricesWarnOncePerModel(t *testing.T) {
	w := newDoctorWorld(t)
	cfg := `{"providers": {"deepseek": {"models": {"flash": {"modelID": "deepseek-flash", "cost": {"input": 0.15, "output": 0.6}}}},` +
		`"groq": {"models": {"allam": {"modelID": "allam-2-7b"}}}},` +
		`"extensions": {"opencode": {"models": {"default": "groq/allam-2-7b", "small": "deepseek/deepseek-flash", "roles": {"builder": "groq/allam-2-7b"}}}}}`
	w.d.checkModelPrices(box.ConfigFrom(mustDoc(t, cfg)), w.d.cat, "")
	wantChecks(t, w.d.report.Checks,
		warn("model price", "no price for groq/allam-2-7b: its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one"))

	w = newDoctorWorld(t)
	w.d.checkModelPrices(box.ConfigFrom(mustDoc(t, `{"providers": {"deepseek": {"models": {"flash": {"modelID": "deepseek-flash", "cost": {"input": 0.15, "output": 0.6}}}}}, "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`)), w.d.cat, "")
	if len(w.d.report.Checks) != 0 {
		t.Errorf("a priced model is a finding: %s", showChecks(w.d.report.Checks))
	}

	w = newDoctorWorld(t)
	w.d.checkModelPrices(box.ConfigFrom(mustDoc(t, `{"providers": {"groq": {"models": {"allam": {"modelID": "allam-2-7b"}}}}, "extensions": {"opencode": {"models": {"default": "groq/allam#high"}}}}`)), w.d.cat, "")
	wantChecks(t, w.d.report.Checks,
		warn("model price", "no price for groq/allam#high: its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one"))
}

func mustDoc(t *testing.T, text string) any {
	t.Helper()
	doc, err := box.ParseDoc([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestCheckTelemetryOverTheRepositorysFiles(t *testing.T) {
	type source struct{ repo, box string }
	agentd := source{"systemd/abox-agentd.service", "etc/systemd/system/abox-agentd.service"}
	// the harness's unit: the opencode extension's, its environment quoted as the engine renders it
	server := source{"extensions/opencode/extension.json", "etc/systemd/system/abox-opencode.service"}
	web := source{"systemd/abox-web.service", "etc/systemd/system/abox-web.service"}
	opencode := source{"extensions/opencode/config/managed.json", "etc/abox/opencode/opencode.jsonc"}
	world := func(t *testing.T, edit source, change func(string) string) *doctorWorld {
		t.Helper()
		w := newDoctorWorld(t)
		for _, f := range []source{agentd, server, web, opencode} {
			data, err := os.ReadFile(filepath.Join(w.repo, f.repo))
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			if f == server {
				var m struct {
					Services map[string]struct{ Env map[string]string } `json:"services"`
				}
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				text = "[Service]\n"
				for _, k := range slices.Sorted(maps.Keys(m.Services["opencode"].Env)) {
					text += `Environment="` + k + "=" + m.Services["opencode"].Env[k] + "\"\n"
				}
			}
			if f == edit {
				text = change(text)
			}
			w.write(f.box, text, 0o644)
		}
		return w
	}
	status := func(w *doctorWorld) string {
		got := w.checkup((*Doctor).checkTelemetry).Checks
		if len(got) != 1 {
			t.Fatalf("checks: %s", showChecks(got))
		}
		return got[0].Status
	}
	drop := func(line string) func(string) string {
		return func(text string) string {
			var kept []string
			for _, l := range strings.Split(text, "\n") {
				if l != line {
					kept = append(kept, l)
				}
			}
			if out := strings.Join(kept, "\n"); out != text {
				return out
			}
			t.Fatalf("the repository's file has no line %q", line)
			return ""
		}
	}
	if got := status(world(t, source{}, nil)); got != StatusOK {
		t.Fatalf("the repository's files do not pass: %s", got)
	}
	type drift struct {
		label  string
		file   source
		change func(string) string
	}
	var cases []drift
	for _, line := range []string{"Environment=DO_NOT_TRACK=1", "Environment=DISABLE_TELEMETRY=1", "Environment=DISABLE_ERROR_REPORTING=1",
		"Environment=OTEL_SDK_DISABLED=true"} {
		cases = append(cases, drift{"abox-agentd.service loses " + line, agentd, drop(line)})
		cases = append(cases, drift{"abox-web.service loses " + line, web, drop(line)})
	}
	for _, kv := range []string{"OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_PROJECT_CONFIG=1"} {
		cases = append(cases, drift{"the server loses " + kv, server, drop(`Environment="` + kv + `"`)})
	}
	for _, c := range cases {
		if got := status(world(t, c.file, c.change)); got != StatusFail {
			t.Errorf("%s: %s, want a failure", c.label, got)
		}
	}
}

func TestCheckAgentsAccount(t *testing.T) {
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		ok("agents account", "abox-agent (marker, nologin, no supplementary groups, its own home)"))
	wantCall(t, w, "getent passwd abox-agent")

	w = newDoctorWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.p.Home+`","marker":"abox-service-account"}}`+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		fail("agents account", "the instance manifest has no agents' account. Run the installer again with sudo abox upgrade"))

	w = newDoctorWorld(t)
	w.agentsPasswd = ""
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks, fail("agents account", "abox-agent is recorded but does not exist"))

	for _, gecos := range []string{"no marker", "abox-service-account"} {
		w = newDoctorWorld(t)
		w.agentsPasswd = "abox-agent:x:1002:1002:" + gecos + ":" + w.agentsHome() + ":/usr/sbin/nologin"
		wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
			fail("agents account", "abox-agent exists without the abox-agent-account marker"))
	}

	w = newDoctorWorld(t)
	if err := os.Chmod(w.agentsHome(), 0o755); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		fail("agents account", "abox-agent marker is present but home/mode/shell/groups drift"))

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groups = "abox-agent abox"
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		fail("agents account", "abox-agent marker is present but home/mode/shell/groups drift"))

	// the docker group is root on the box (the root engine's socket): said as it is
	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.groups = "abox-agent docker"
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		fail("agents account", "abox-agent is in the docker group, which is root on this box through the root engine's socket. Run sudo gpasswd -d abox-agent docker to remove it"))

	w = newDoctorWorld(t)
	if err := os.RemoveAll(w.agentsHome() + "/workspace"); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks, fail("agents account", w.agentsHome()+"/workspace is missing"))
	w = newDoctorWorld(t)
	w.write("etc/systemd/system/abox-agentd.service", "[Unit]\n", 0o644) // a wired box (box.Phase2Paths)
	if err := os.Chmod(w.agentsHome()+"/.local/share/abox", 0o755); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAgentsAccount).Checks,
		fail("agents account", w.agentsHome()+"/.local/share/abox mode 755, expected 0700"))
}

func TestCheckWebAccount(t *testing.T) {
	const okDetail = "abox-web (marker, nologin, its own uid and group, no supplementary groups)"
	w := newDoctorWorld(t)
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks, ok("web account", okDetail))
	wantCall(t, w, "getent passwd abox-web")

	w = newDoctorWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.p.Home+`","marker":"abox-service-account"}}`+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		fail("web account", "the instance manifest has no web account. Run the installer again with sudo abox upgrade"))

	w = newDoctorWorld(t)
	w.webPasswd = ""
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		fail("web account", "abox-web is recorded but does not exist. Run the installer again with sudo abox upgrade"))

	for _, gecos := range []string{"no marker", "abox-agent-account"} {
		w = newDoctorWorld(t)
		w.webPasswd = "abox-web:x:999:999:" + gecos + ":/nonexistent:/usr/sbin/nologin"
		wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks, fail("web account", "abox-web exists without the abox-web-account marker"))
	}

	for row, other := range map[string]string{
		"abox-web:x:1001:999:abox-web-account:/nonexistent:/usr/sbin/nologin": "abox",
		"abox-web:x:999:1002:abox-web-account:/nonexistent:/usr/sbin/nologin": "abox-agent",
	} {
		w = newDoctorWorld(t)
		w.webPasswd = row
		wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
			fail("web account", "abox-web shares a uid or a group with "+other+". Run the installer again with sudo abox upgrade"))
	}

	w = newDoctorWorld(t)
	w.env["ABOX_TEST"] = ""
	w.webPasswd = "abox-web:x:999:999:abox-web-account:/nonexistent:/bin/bash"
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		fail("web account", "abox-web has the login shell /bin/bash. Run the installer again with sudo abox upgrade"))

	// the service account's group in /etc/group would hand it to anything running as the web account
	for _, group := range []string{"abox", "docker"} {
		w = newDoctorWorld(t)
		w.env["ABOX_TEST"] = ""
		w.groups = "abox-web " + group
		wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
			fail("web account", "abox-web is in the group "+group+", but only the web unit may give it the service account's group. Run sudo gpasswd -d abox-web "+group+" to remove it"))
	}

	// agentd's status, ledger and trails, 0640; state.json and anything else of agentd's are not the web's to read
	rel := filepath.Join("home", "abox", ".local", "state", "abox")
	for _, file := range []string{"status.json", "runs.jsonl", "trails/20260101000000000-0a1b2c3d.jsonl"} {
		w = newDoctorWorld(t)
		w.write(filepath.Join(rel, "state.json"), "{}\n", 0o600)
		w.write(filepath.Join(rel, "trails", "notes.txt"), "\n", 0o600)
		for _, f := range []string{"status.json", "runs.jsonl", "trails/20260101000000000-0a1b2c3d.jsonl"} {
			mode := os.FileMode(0o640)
			if f == file {
				mode = 0o600
			}
			w.write(filepath.Join(rel, f), "{}\n", mode)
		}
		wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
			fail("web account", filepath.Join(w.root, rel, file)+" is not readable by abox-web, because its group cannot read it. Run sudo abox doctor --fix to repair it"))
	}
	w = newDoctorWorld(t)
	w.write(filepath.Join(rel, "status.json"), "{}\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks, ok("web account", okDetail))
	w = newDoctorWorld(t)
	w.write(filepath.Join(rel, "trails", "20260101000000000-0a1b2c3d.diff"), "diff\n", 0o600)
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		fail("web account", filepath.Join(w.root, rel, "trails", "20260101000000000-0a1b2c3d.diff")+" is not readable by abox-web, because its group cannot read it. Run sudo abox doctor --fix to repair it"))

	// --fix takes their group and other access away
	w = newDoctorWorld(t)
	home := filepath.Join("home", "abox")
	for _, f := range []string{".bashrc", ".profile", ".config/agentic/settings", "workspace/old__repo/README",
		"workspace/old__repo/src/main.go", ".local/state/abox/agentd.lock"} {
		w.write(filepath.Join(home, f), "x\n", 0o644)
	}
	if err := os.Chmod(filepath.Join(w.root, home), 0o750); err != nil {
		t.Fatal(err)
	}
	h := w.p.Home
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		warn("web account", "abox-web can read 9 paths of "+h+" that agentd does not share ("+h+"/.bashrc, "+h+"/.profile, "+h+
			"/.config/agentic, "+h+"/workspace/old__repo, "+h+"/.config/agentic/settings, and 4 more). Run sudo abox doctor --fix to remove their group and other access. Nothing is deleted"))
	if n, cut, err := w.d.quietBox().WebTighten(); n != 9 || cut || err != nil {
		t.Fatalf("tighten: %d %v %v", n, cut, err)
	}
	if info, _ := os.Stat(filepath.Join(h, ".local/state/abox/agentd.lock")); info == nil || info.Mode().Perm() != 0o600 {
		t.Errorf("agentd.lock: %v", info)
	}
	w.d.report = Checkup{}
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks, ok("web account", okDetail))
	// a walk cut at its bound with nothing found yet is no ok
	defer func(limit int) { apply.WebWalkLimit = limit }(apply.WebWalkLimit)
	apply.WebWalkLimit = 3
	w.d.report = Checkup{}
	wantChecks(t, w.checkup((*Doctor).checkWebAccount).Checks,
		warn("web account", "the walk of "+h+" stopped at 3 entries. What lies past them was not checked for what abox-web can read"))
}

func TestCheckWorkspaceHelper(t *testing.T) {
	w := newPhase2World(t)
	wantChecks(t, w.checkup((*Doctor).checkWorkspaceHelper).Checks, ok("workspace helper", "test mode"))
	w = newPhase2World(t)
	_ = os.Remove(filepath.Join(w.p.Systemd, "abox-workspace@.service"))
	wantChecks(t, w.checkup((*Doctor).checkWorkspaceHelper).Checks,
		fail("workspace helper", "missing abox-workspace@.service. Run sudo abox doctor --fix"))
	w = newPhase2World(t)
	w.inactive["abox-workspace.socket"] = true
	w.d.checkUnits()
	w.d.report = Checkup{}
	wantChecks(t, w.checkup((*Doctor).checkWorkspaceHelper).Checks, fail("workspace helper", "abox-workspace.socket is not active"))
	w = newPhase2World(t)
	w.enabled["abox-workspace.socket"] = "disabled"
	wantChecks(t, w.checkup((*Doctor).checkWorkspaceHelper).Checks, fail("workspace helper", "abox-workspace.socket is not enabled"))
}

func TestCheckAdminHelper(t *testing.T) {
	w := newPhase2World(t)
	wantChecks(t, w.checkup((*Doctor).checkAdminHelper).Checks, ok("admin helper", "test mode"))
	for _, unit := range []string{"abox-admin.socket", "abox-admin@.service"} {
		w = newPhase2World(t)
		_ = os.Remove(filepath.Join(w.p.Systemd, unit))
		wantChecks(t, w.checkup((*Doctor).checkAdminHelper).Checks, fail("admin helper", "missing "+unit+". Run sudo abox doctor --fix"))
	}
	w = newPhase2World(t)
	w.inactive["abox-admin.socket"] = true
	w.d.checkUnits()
	w.d.report = Checkup{}
	wantChecks(t, w.checkup((*Doctor).checkAdminHelper).Checks, fail("admin helper", "abox-admin.socket is not active"))
	w = newPhase2World(t)
	w.enabled["abox-admin.socket"] = "disabled"
	wantChecks(t, w.checkup((*Doctor).checkAdminHelper).Checks, fail("admin helper", "abox-admin.socket is not enabled"))
	// its memory bound: apt and git run in its cgroup for ext.add and repos.add
	for _, unit := range []string{"[Service]\n", "[Service]\nMemoryMax=infinity\n", "[Service]\n# MemoryMax=640M\n"} {
		w = newPhase2World(t)
		w.write("etc/systemd/system/abox-admin@.service", unit, 0o644)
		wantChecks(t, w.checkup((*Doctor).checkAdminHelper).Checks,
			fail("admin helper", "abox-admin@.service has no memory bound (MemoryMax=640M). Run sudo abox doctor --fix"))
	}
}

// the doctor asks systemd once for the five core units (a static one is not enabled, a failed one not active)
func TestCheckUnitsAsksSystemdOnce(t *testing.T) {
	w := newPhase2World(t)
	w.enabled["abox-web.service"] = "static"
	w.inactive["abox-agentd.service"] = true
	w.mark = len(w.run.Calls())
	w.d.checkUnits()
	var systemctl []string
	for _, c := range w.run.Calls()[w.mark:] {
		if strings.HasPrefix(c, "systemctl ") {
			systemctl = append(systemctl, c)
		}
	}
	if want := "systemctl show -p ActiveState -p UnitFileState abox-opencode.service abox-agentd.service abox-web.service abox-workspace.socket abox-admin.socket"; len(systemctl) != 1 || systemctl[0] != want {
		t.Errorf("systemctl calls %q", systemctl)
	}
	wantChecks(t, w.d.report.Checks, ok("unit files", "installed (server, daemon, web)"),
		fail("units enabled", "not enabled: abox-web.service"), fail("units active", "not active: abox-agentd.service"))
}

// A box that works is not on standby: an ok row, no warning.
func TestABoxNotOnStandbyIsOK(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Remove(w.p.Paused)
	checks := w.checkup((*Doctor).checkLogs).Checks
	if got := checks[len(checks)-1]; got.Name != "standby" || got.Status != StatusOK || got.Detail != "the box is not on standby" {
		t.Errorf("%+v", got)
	}
}

func TestCheckUnitsWantsTheAdminSocket(t *testing.T) {
	for _, web := range []string{"", `,"web":{"enabled":false}`} {
		w := newPhase2World(t)
		w.writeManifest(memoryInstalled, web)
		_ = os.Remove(filepath.Join(w.p.Systemd, "abox-admin.socket"))
		wantChecks(t, w.checkup((*Doctor).checkUnits).Checks, fail("unit files", "missing: abox-admin.socket"),
			ok("units enabled", "survive reboot"), ok("units active", "running"))
	}
	w := newPhase2World(t)
	w.inactive["abox-admin.socket"] = true
	w.enabled["abox-admin.socket"] = "disabled"
	w.d.checkUnits()
	w.d.checkAdminHelper()
	checks := w.d.report.Checks
	if len(checks) != 4 || checks[1].Detail != "not enabled: abox-admin.socket" || checks[2].Detail != "not active: abox-admin.socket" {
		t.Errorf("%+v", checks)
	}
	asked := 0
	for _, call := range w.run.Calls() {
		if strings.HasSuffix(call, " abox-admin.socket") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("systemd was asked %d times of the socket: %q", asked, w.run.Calls())
	}
}

// The OpenCode server's password is not asked when claude-code is the harness.
func TestServerCredentialIsOpenCodesOnly(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`, 0o644)
	_ = os.Remove(filepath.Join(w.p.Credstore, box.CredentialFile("opencode_server_password")))
	if got := only(w.checkup((*Doctor).checkCredentials).Checks, "server credential"); len(got) != 0 {
		t.Errorf("claude-code: %s", showChecks(got))
	}
}

// The extension's command check runs in its sandbox, where ~/.claude/skills can never be seen: the doctor checks the
// link itself, as root, and names the repair.
func TestTheDoctorChecksClaudesSkillsLink(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"claude-code":{}}}`, 0o644)
	w.write("etc/systemd/system/abox-claude-code.service", "[Service]\n", 0o644)
	link := filepath.Join(w.agentsHome(), ".claude", "skills")
	got := only(w.checkup((*Doctor).checkHarnessFiles).Checks, "skills link")
	wantChecks(t, got, fail("skills link", link+" is missing, so claude-code does not see the box's skills. Run sudo abox doctor --fix to repair it"))
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.agentsHome(), ".agents", "skills"), link); err != nil {
		t.Fatal(err)
	}
	again := only(w.checkup((*Doctor).checkHarnessFiles).Checks, "skills link")
	wantChecks(t, again[len(again)-1:], ok("skills link", link+" -> "+filepath.Join(w.agentsHome(), ".agents", "skills")))
}
