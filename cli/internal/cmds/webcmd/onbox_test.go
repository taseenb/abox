package webcmd_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/webcmd"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// onBoxWorld: a box as the installer leaves it for the web UI; systemctl, hostname, id and HTTP are fake.
type onBoxWorld struct {
	h    *clitest.Harness
	reg  *cli.Registry
	root string
}

const manifest = `{
  "schema": "abox/instance@1",
  "schema_version": 1,
  "admin": {
    "name": "tester",
    "home": "/home/tester"
  },
  "web": {
    "enabled": true
  }
}
`

func newOnBox(t *testing.T) *onBoxWorld {
	t.Helper()
	root := t.TempDir()
	for path, body := range map[string]string{
		"etc/abox/instance.json":                 manifest,
		"etc/systemd/system/abox-web.service":    "[Service]\nEnvironment=ABOX_WEB_PORT=49381\nExecStart=/opt/abox/bin/web-wrapper\n",
		"opt/abox/web/index.html":                "<html></html>\n",
		"opt/abox/legacy/bin/abox":               "#!/usr/bin/env bash\n",
		"etc/abox/web/grants/.keep-out-of-tests": "",
	} {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(filepath.Join(root, "etc/abox/web/grants/.keep-out-of-tests"))
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	reg := cli.NewRegistry()
	webcmd.Register(reg, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	w := &onBoxWorld{h: h, reg: reg, root: root}
	return w
}

func (w *onBoxWorld) machine(active, enabled string, healthy bool) {
	r := w.h.Runner
	r.On("systemctl", "is-active", "--quiet").Exits(map[bool]int{true: 0, false: 3}[active == "active"])
	r.On("systemctl", "is-active").Prints(active + "\n")
	r.On("systemctl", "is-enabled").Prints(enabled + "\n")
	r.On("systemctl", "enable")
	r.On("systemctl", "start")
	r.On("systemctl", "disable", "--now")
	if healthy {
		r.On(sys.StubHTTPProgram).Prints("200\n" + `{"ok":true,"version":"0.5.1-dev"}`)
	} else {
		r.On(sys.StubHTTPProgram).Exits(7)
	}
	r.On("hostname", "-f").Prints("box.example\n")
	r.On("id", "-un").Prints("tester\n")
}

func (w *onBoxWorld) run(args ...string) (int, string, string) {
	w.h.Out.Reset()
	w.h.Err.Reset()
	code := w.h.Run(w.reg, args...)
	norm := func(s string) string {
		s = strings.ReplaceAll(s, w.root, "<ROOT>")
		s = strings.ReplaceAll(s, "box.example", "<HOST>")
		s = regexp.MustCompile(`#grant=[A-Za-z0-9_-]{43}`).ReplaceAllString(s, "#grant=<TOKEN>")
		return regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z`).ReplaceAllString(s, "<TIME>")
	}
	return code, norm(w.h.Out.String()), norm(w.h.Err.String())
}

// expect compares exit code and stdout byte for byte (stderr differs: see the deviations).
func (w *onBoxWorld) expect(t *testing.T, golden string, args ...string) {
	t.Helper()
	want := clitest.LoadBoxCase(t, golden)
	if want.Args != strings.Join(args, " ") {
		t.Fatalf("%s: the recording ran %q", golden, want.Args)
	}
	code, out, errOut := w.run(args...)
	if code != want.Exit || out != want.Stdout {
		t.Errorf("%s: exit %d\n%s(stderr %q)\nwant exit %d\n%s", golden, code, out, errOut, want.Exit, want.Stdout)
	}
}

func TestStatusOnTheBoxIsItsRecording(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	w.expect(t, "web/status", "web", "status")
	w.expect(t, "web/status-json", "web", "status", "--json")
}

func TestStatusWhenTurnedOff(t *testing.T) {
	w := newOnBox(t)
	w.machine("inactive", "disabled", true)
	if err := os.WriteFile(filepath.Join(w.root, "etc/abox/instance.json"), []byte(strings.Replace(manifest, `"enabled": true`, `"enabled": false`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	w.expect(t, "web/status-off", "web", "status")
	want := clitest.LoadBoxCase(t, "web/link-off")
	code, _, errOut := w.run("web")
	if code != want.Exit || errOut != want.Stderr {
		t.Fatalf("exit %d %q, want %d %q", code, errOut, want.Exit, want.Stderr)
	}
}

func TestStatusReportsTheUnitsPort(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	unit := filepath.Join(w.root, "etc/systemd/system/abox-web.service")
	if err := os.WriteFile(unit, []byte("[Unit]\nDescription=x\n[Service]\nEnvironment=HOME=/h \"ABOX_WEB_PORT=49500\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := w.run("web", "status", "--json")
	if !strings.Contains(out, `"port":49500`) {
		t.Fatalf("%s", out)
	}
	if err := os.MkdirAll(unit+".d", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"10-port.conf": "[Service]\nEnvironment=ABOX_WEB_PORT=49600\n", "20-other.conf": "[Service]\nEnvironment=FOO=1\n", "05-early.conf": "[Service]\nEnvironment=ABOX_WEB_PORT=1\n"} {
		if err := os.WriteFile(filepath.Join(unit+".d", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, out, _ = w.run("web", "status", "--json")
	if !strings.Contains(out, `"port":49600`) {
		t.Fatalf("%s", out)
	}
	var asked bool
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == sys.StubHTTPProgram && strings.Contains(strings.Join(c.Cmd.Args, " "), "http://127.0.0.1:49600/healthz") {
			asked = true
		}
	}
	if !asked {
		t.Fatal("healthz was not asked on the unit's port")
	}
}

func TestEnableAndDisableRecordTheChoiceAndSwitchTheUnit(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	w.expect(t, "web/disable-json", "web", "disable", "--json")
	got, err := os.ReadFile(filepath.Join(w.root, "etc/abox/instance.json"))
	if err != nil {
		t.Fatal(err)
	}
	if in, err := box.ReadInstance(got); err != nil || in.WebEnabled() || in.Admin.Name != "tester" {
		t.Fatalf("the choice is not recorded:\n%s", got)
	}
	w.expect(t, "web/enable-json", "web", "enable", "--json")
	w.expect(t, "web/disable", "web", "disable")
	w.expect(t, "web/enable", "web", "enable")
	var calls []string
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "systemctl" {
			calls = append(calls, strings.Join(c.Cmd.Args, " "))
		}
	}
	// off: the socket that holds the port goes first; on: the server's Also= and Requires= bring it
	off := "disable --now abox-web.socket abox-web.service"
	on := "enable abox-web.service|is-active --quiet abox-web.service|start abox-web.service"
	if want := off + "|" + on + "|" + off + "|" + on; strings.Join(calls, "|") != want {
		t.Fatalf("%s", strings.Join(calls, "|"))
	}
}

// `abox web enable` records what a stopped UI started with, so the next apply does not restart it.
func TestEnablingAStoppedWebRecordsWhatItStartedWith(t *testing.T) {
	for _, running := range []bool{false, true} {
		w := newOnBox(t)
		w.machine(map[bool]string{true: "active", false: "inactive"}[running], "enabled", true)
		if code, out, errOut := w.run("web", "enable"); code != 0 {
			t.Fatalf("%d %s %s", code, out, errOut)
		}
		data, _ := os.ReadFile(filepath.Join(w.root, "etc/abox/instance.json"))
		if recorded := strings.Contains(string(data), `"abox-web.service": {`); recorded == running {
			t.Errorf("running %v: recorded %v\n%s", running, recorded, data)
		}
	}
}

func TestTheLinkIsMinted(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	w.h.Env.Now = func() time.Time { return time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC) }
	grants := filepath.Join(w.root, "etc/abox/web/grants")
	// includes another mint's atomic temporary file (a dotfile, left alone)
	live := strings.Repeat("a", 64)
	inFlight := "." + strings.Repeat("d", 64) + ".tmp-12345"
	for name, body := range map[string]string{
		inFlight:                `{"exp":`,
		strings.Repeat("0", 64): `{"exp":1,"at":"x","by":"x"}`,
		live:                    `{"exp":` + strconv.FormatInt(time.Date(2026, 11, 11, 12, 1, 0, 0, time.UTC).Unix(), 10) + `,"at":"x","by":"x"}`,
		strings.Repeat("b", 64): `{"exp":"9999999999"}`,
		strings.Repeat("c", 64): `{"exp":12.5}`,
		"not-a-grant":           "junk",
	} {
		if err := os.WriteFile(filepath.Join(grants, name), []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(grants, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.expect(t, "web/link", "web")
	w.expect(t, "web/link-json", "web", "--json")

	_, out, _ := w.run("web", "--json")
	var link struct {
		Tunnel    string `json:"tunnel"`
		URL       string `json:"url"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(w.h.Out.String()), &link); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimPrefix(link.URL, "http://127.0.0.1:49381/#grant=")
	sum := sha256.Sum256([]byte(tok))
	body, err := os.ReadFile(filepath.Join(grants, hex.EncodeToString(sum[:])))
	if err != nil {
		t.Fatalf("no grant named by the token's hash: %v (%s)", err, out)
	}
	exp := time.Date(2026, 11, 11, 12, 5, 0, 0, time.UTC).Unix()
	if string(body) != `{"exp":`+strconv.FormatInt(exp, 10)+`,"at":"2026-11-11T12:00:00Z","by":"tester"}`+"\n" || link.ExpiresAt != "2026-11-11T12:05:00Z" {
		t.Fatalf("grant %q, expires %s", body, link.ExpiresAt)
	}
	if info, _ := os.Stat(filepath.Join(grants, hex.EncodeToString(sum[:]))); info.Mode().Perm() != 0o640 {
		t.Fatalf("grant mode %v", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(grants)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	kept := strings.Join(names, " ")
	for _, gone := range []string{strings.Repeat("0", 64), strings.Repeat("c", 64), "not-a-grant"} {
		if strings.Contains(kept, gone) {
			t.Errorf("%s was kept: %s", gone, kept)
		}
	}
	for _, stays := range []string{live, strings.Repeat("b", 64), "subdir", inFlight} {
		if !strings.Contains(kept, stays) {
			t.Errorf("%s was removed: %s", stays, kept)
		}
	}
	for _, c := range w.h.Runner.Recorded() {
		if strings.Contains(strings.Join(append(c.Cmd.Args, c.Cmd.Env...), " ")+c.Stdin.Text(), tok) {
			t.Fatalf("the token reached %s", c.Cmd.Name)
		}
	}
	// the JSON keeps the box's port on both sides (the client checks url against it); the human text uses the computer's
	// port above a box's own (web/link's golden)
	if link.Tunnel != "ssh -N -L 49381:127.0.0.1:49381 tester@box.example" || !strings.HasPrefix(link.URL, "http://127.0.0.1:49381/#grant=") {
		t.Fatalf("%s %s", link.Tunnel, link.URL)
	}
}

func TestOffABoxTheWebVerbsSayWhereTheyRun(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	for _, p := range []string{"etc/abox/instance.json", "opt/abox/legacy/bin/abox"} {
		if err := os.Remove(filepath.Join(w.root, p)); err != nil {
			t.Fatal(err)
		}
	}
	w.h.Env.Getenv = func(k string) string { return map[string]string{"ABOX_ROOT": w.root}[k] } // not root, not test mode
	for _, args := range [][]string{{"web", "enable"}, {"web", "disable"}} {
		name := strings.Join(args, " ")
		code, out, errOut := w.run(args...)
		if code != 1 || out != "" || !strings.Contains(errOut, `"`+name+`" runs on a box. Run abox -b BOX `+name) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	// status is also the client's, so it says what `abox web` says
	for _, args := range [][]string{{"web", "status"}} {
		name := strings.Join(args[:2], " ")
		if code, _, errOut := w.run(args...); code != 2 || !strings.Contains(errOut, name+" needs a box. Run abox -b BOX "+name) {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut)
		}
	}
	if calls := w.h.Runner.Recorded(); len(calls) != 0 {
		t.Fatalf("ran %s on a machine that is not a box", calls[0].Cmd.Name)
	}
}

func TestTheLinkSaysWhatIsMissing(t *testing.T) {
	w := newOnBox(t)
	w.machine("inactive", "enabled", true)
	code, _, errOut := w.run("web", "--json")
	if code != 0 || !strings.Contains(errOut, "abox-web.service is not running, so the link will not open yet") {
		t.Fatalf("%d %q", code, errOut)
	}
	_ = os.RemoveAll(filepath.Join(w.root, "etc/abox/web/grants"))
	if code, _, errOut := w.run("web"); code != 1 || !strings.Contains(errOut, "<ROOT>/etc/abox/web/grants is missing. Run sudo abox doctor --fix") {
		t.Fatalf("%d %q", code, errOut)
	}
	_ = os.Remove(filepath.Join(w.root, "etc/systemd/system/abox-web.service"))
	if code, _, errOut := w.run("web"); code != 1 || !strings.Contains(errOut, "abox-web.service is not installed. Run sudo abox doctor --fix") {
		t.Fatalf("%d %q", code, errOut)
	}
	w.h.Env.Getenv = func(k string) string { return map[string]string{"ABOX_ROOT": w.root}[k] }
	if code, _, errOut := w.run("web"); code != 1 || !strings.Contains(errOut, "this needs root") {
		t.Fatalf("%d %q", code, errOut)
	}
}

// tests/web.test.sh's contract: a usage error exits 2 and says how to use the command.
func TestUsageErrorsOnTheBox(t *testing.T) {
	w := newOnBox(t)
	w.machine("active", "enabled", true)
	for _, args := range [][]string{{"web", "frobnicate"}, {"web", "--bogus"}, {"web", "status", "--bogus"}, {"web", "enable", "--bogus"}, {"web", "--print"}, {"web", "--detach"}, {"web", "--no-login"}} {
		code, out, errOut := w.run(args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "usage:") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
}

// One contract, two places: the link's lifetime is the server's (runner/src/web/auth.ts).
func TestTheGrantLivesAsLongAsTheServerAllows(t *testing.T) {
	src, err := os.ReadFile("../../../../runner/src/web/auth.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^export const GRANT_TTL_SECONDS = (\d+);$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("runner/src/web/auth.ts no longer says GRANT_TTL_SECONDS")
	}
	if n, _ := strconv.Atoi(string(m[1])); time.Duration(n)*time.Second != webcmd.GrantTTL {
		t.Fatalf("auth.ts says %ss, the CLI %v", m[1], webcmd.GrantTTL)
	}
}
