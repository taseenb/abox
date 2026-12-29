package diag

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func declaredChecks(w *doctorWorld) []Check {
	w.newDoctor()
	return w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks
}

func (w *doctorWorld) recordDocker(status string) {
	w.writeManifest(`,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"",` +
		`"status":"` + status + `","digest":"sha256:0"}}`)
}

func TestTheDoctorChecksTheUnitsAnExtensionsPackagesBring(t *testing.T) {
	w := newDoctorWorld(t)
	if got := declaredChecks(w); len(got) != 0 {
		t.Errorf("no extension installed: %s", showChecks(got))
	}

	// Docker's packages bring docker.service (packages.units)
	w.recordDocker(ext.StatusInstalled)
	w.run.On("systemctl", "is-active", "docker.service").Prints("active\n").Once()
	wantChecks(t, declaredChecks(w), ok("extension docker", "docker.service is active"))

	w.run.On("systemctl", "is-active", "docker.service").Prints("failed\n").Exits(3).Once()
	wantChecks(t, declaredChecks(w),
		fail("extension docker", "docker.service is failed. Run sudo systemctl status docker.service to see why"))

	// a failed apply's checks wait for the apply that ends it (the doctor says the failure elsewhere)
	w.recordDocker(ext.StatusFailed)
	if got := declaredChecks(w); len(got) != 0 {
		t.Errorf("a failed apply: %s", showChecks(got))
	}
}

// The doctor checks every unit abox wrote for an installed extension; its socket units are its contracts' lines.
func TestTheDoctorChecksEveryUnitAboxWrote(t *testing.T) {
	w := newDoctorWorld(t)
	unit := func(n int, key string) string {
		return fmt.Sprintf(`{"n":%d,"kind":"unit","key":%q,"undo":"remove","gen":1}`, n, key)
	}
	w.writeManifest(`,"extensions":{"github":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"",` +
		`"status":"installed","digest":"sha256:0","journal":[` + unit(1, "abox-github-trigger-1.socket") + "," +
		unit(2, "abox-github-repo-host-1.socket") + "," + unit(3, "abox-github.service") + `]}}`)
	for _, u := range []string{"abox-github-trigger-1.socket", "abox-github-repo-host-1.socket"} {
		w.run.On("systemctl", "is-active", u).Prints("active\n").Once()
	}
	w.run.On("systemctl", "is-active", "abox-github.service").Prints("failed\n").Exits(3).Once()
	wantChecks(t, declaredChecks(w),
		fail("extension github", "abox-github.service is failed. Run sudo systemctl status abox-github.service to see why"),
		warn("extension github", "provides repo-host@1: abox-github-repo-host-1.socket listens. Run sudo abox doctor to check "+w.p.Root+
			"/run/abox-svc/repo-host-1/github.sock and its /health"),
		warn("extension github", "provides trigger@1: abox-github-trigger-1.socket listens. Run sudo abox doctor to check "+w.p.Root+
			"/run/abox-svc/trigger-1/github.sock and its /health"))
}

func TestACommandCheckRunsAsTheExtensionsHooksRun(t *testing.T) {
	w := newDoctorWorld(t)
	cat, problems := ext.Load(sys.OSFS{}, filepath.Join(w.repo, "cli", "internal", "ext", "testdata"), ext.OriginAbox)
	m := cat["ext-test"]
	if m == nil {
		t.Fatalf("no ext-test: %v", problems)
	}
	now := w.sess.Now()
	w.sess.Now = func() time.Time { return now }
	var ran []sys.Cmd
	answer, took := sys.Result{}, time.Second
	w.checkRun = func(c sys.Cmd) sys.Result { ran = append(ran, c); now = now.Add(took); return answer }
	run := func(root bool) string {
		w.newDoctorAs(root)
		status, detail := w.d.commandCheck(cat, m, 0, map[string]any{"greeting": "$HOME"})
		return status + " " + detail
	}
	same := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}

	// a transient unit is root's
	same(run(false), "warn {{ext.dir}}/hooks/check: not checked. Run sudo abox doctor to check it")
	if len(ran) != 0 {
		t.Fatalf("an unprivileged doctor ran it: %v", ran)
	}

	same(run(true), "ok {{ext.dir}}/hooks/check exits 0")
	var props, env, exec []string
	unit := ""
	for _, a := range ran[0].Args {
		switch k, v, _ := strings.Cut(a, "="); k {
		case "--unit":
			unit = v
		case "--property":
			props = append(props, v)
		case "--setenv":
			env = append(env, v)
		case "--wait", "--pipe", "--collect", "--quiet":
		default:
			exec = append(exec, a)
		}
	}
	if want := fmt.Sprintf("abox-check-ext-test_0-%d", os.Getpid()); unit != want || ran[0].Timeout != 10*time.Second {
		t.Errorf("unit %q (want %q), Go-side timeout %s", unit, want, ran[0].Timeout)
	}
	// the hooks' sandbox (no network for ext-test's hooks), its data folders read-only, bound to the check's timeout
	for _, p := range []string{"ProtectSystem=strict", "PrivateNetwork=yes", "UMask=0077", "RuntimeMaxSec=5"} {
		if !slices.Contains(props, p) {
			t.Errorf("no %s in %q", p, props)
		}
	}
	// /var/lib is an empty tmpfs: its data folder is bound back in read-only (Memory's check stats its database), never
	// read-write, with the package database
	data := "-" + w.p.Root + "/var/lib/ext-test"
	var readOnly, binds string
	for _, p := range props {
		if v, ok := strings.CutPrefix(p, "BindReadOnlyPaths="); ok {
			readOnly = v
		}
		if v, ok := strings.CutPrefix(p, "BindPaths="); ok {
			binds = v
		}
	}
	if !strings.HasSuffix(readOnly, " -"+w.p.Root+"/var/lib/dpkg "+data) || strings.Contains(binds, "/var/lib/ext-test") ||
		slices.ContainsFunc(props, func(p string) bool { return strings.HasPrefix(p, "ReadWritePaths=") }) {
		t.Errorf("a check's data folders: %q", props)
	}
	if want := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "ABOX_EXT_ID=ext-test", "ABOX_EXT_DIR=" + m.Dir,
		`ABOX_EXT_OPTIONS={"greeting":"$HOME"}`, "ABOX_HOOK=check", "ABOX_AGENTS_USER=abox-agent", "ABOX_AGENTS_UID=1002",
		"ABOX_AGENTS_HOME=" + w.agentsHome(), "ABOX_ARCH=" + runtime.GOARCH,
		// ext-test provides trigger@1: its endpoint, as its hooks get it
		"ABOX_PROVIDE_TRIGGER_1=" + w.p.Root + "/run/ext-test/contracts/trigger-1.sock"}; !slices.Equal(env, want) {
		t.Errorf("environment %q\nwant %q", env, want)
	}
	// filled as a service's; $ reaches the program as it is (systemd's $$)
	if want := []string{filepath.Join(m.Dir, "hooks/check"), "$$HOME", w.agentsHome()}; !slices.Equal(exec, want) {
		t.Errorf("program %q, want %q", exec, want)
	}

	// a failure shows the last 2 KiB of the output, each line cleaned for the terminal
	answer = sys.Result{ExitCode: 3, Stdout: []byte("first\n" + strings.Repeat("x", 3000) + "\n"),
		Stderr: []byte("no\x1b[31m database\tthere\n")}
	got := run(true)
	same(got, "fail {{ext.dir}}/hooks/check exits 3: …"+strings.Repeat("x", 2020)+" | no?[31m database there")
	if _, shown, _ := strings.Cut(got, "exits 3: "); len(shown) != 2048 {
		t.Errorf("%d bytes of output shown", len(shown))
	}

	// RuntimeMaxSec= stopped it: systemd-run exits 1
	answer, took = sys.Result{ExitCode: 1, Stdout: []byte("waiting\n")}, 5*time.Second
	same(run(true), "fail {{ext.dir}}/hooks/check did not finish in 5 s and was stopped: waiting")
}

// A {{node}} check's line names its script inside the extension's folder (as {{node}} hooks/check.ts).
func TestACommandCheckNamesItsScript(t *testing.T) {
	for words, want := range map[string]string{
		"{{node}} {{ext.dir}}/hooks/check.ts --x": "{{node}} hooks/check.ts",
		"{{ext.dir}}/hooks/check a":               "{{ext.dir}}/hooks/check",
		"/usr/bin/x {{ext.dir}}/y":                "/usr/bin/x",
	} {
		if got := checkProgram(ext.Probe{Command: strings.Fields(words)}); got != want {
			t.Errorf("%s: got %q, want %q", words, got, want)
		}
	}
}

// Every harness the configuration holds is rendered, so its checks run, the default or not; a recorded harness the
// configuration does not hold renders nothing: its checks are skipped, one line.
func TestAHarnesssChecksRunWhileTheConfigurationHoldsIt(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) +
		`,"claude-code":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))) + `}`)
	// Claude's check rows (its units' and its contract's lines are others')
	checks := func(config string) []Check {
		if err := os.WriteFile(w.p.ConfigDeployed, []byte(config+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.newDoctorAs(false)
		return slices.DeleteFunc(w.checkup(func(d *Doctor) { d.checkDeclared() }).Checks, func(c Check) bool {
			return c.Name != "extension claude-code" || !strings.HasPrefix(c.Detail, "checks")
		})
	}
	wantChecks(t, checks(`{"harness":"opencode","extensions":{"opencode":{}}}`),
		ok("extension claude-code", "checks: skipped (not in the configuration)").of("claude-code"))
	for _, config := range []string{`{"harness":"claude-code","extensions":{"claude-code":{}}}`,
		`{"harness":"opencode","extensions":{"opencode":{},"claude-code":{}}}`} {
		wantChecks(t, checks(config), warn("extension claude-code", "checks.policy: not checked. Run sudo abox doctor to check it").of("claude-code"),
			warn("extension claude-code", "checks.binary: not checked. Run sudo abox doctor to check it").of("claude-code"),
			warn("extension claude-code", "checks.settings: not checked. Run sudo abox doctor to check it").of("claude-code"))
	}
}

// A check that reads files of the agents' home gets root's copies bound read-only at their paths (a missing one left
// out, a link refused), the copies gone once it ran; an export check's exit 3, through abox's runner, is its warning.
func TestACheckReadsCopiesOfTheAgentsFilesAndMayWarn(t *testing.T) {
	w := newDoctorWorld(t)
	cat, problems := ext.Load(sys.OSFS{}, filepath.Join(w.repo, "cli", "internal", "ext", "testdata"), ext.OriginAbox)
	if cat["ext-test"] == nil {
		t.Fatalf("no ext-test: %v", problems)
	}
	m := *cat["ext-test"]
	m.Entry = "main.ts"
	m.Checks = []ext.Probe{{Name: "settings", Reads: []string{"~/.claude/settings.json", "~/.claude/none.json"}}}
	settings := filepath.Join(w.agentsHome(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"apiKeyHelper":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var binds []string
	seen := map[string]string{}
	answer := sys.Result{ExitCode: 3, Stderr: []byte("the settings set apiKeyHelper\n")}
	w.checkRun = func(c sys.Cmd) sys.Result {
		for _, a := range c.Args {
			if v, ok := strings.CutPrefix(a, "--property=BindReadOnlyPaths="); ok {
				for _, b := range strings.Fields(v) {
					if src, dst, ok := strings.Cut(b, ":"); ok && strings.HasPrefix(dst, w.agentsHome()) {
						binds = append(binds, src)
						data, _ := os.ReadFile(src)
						seen[dst] = string(data)
					}
				}
			}
		}
		return answer
	}
	w.newDoctorAs(true)
	status, detail := w.d.commandCheck(cat, &m, 0, nil)
	if status != StatusWarn || detail != "checks.settings: the settings set apiKeyHelper" {
		t.Errorf("an export check's exit 3: %s %q", status, detail)
	}
	if len(seen) != 1 || seen[settings] != `{"apiKeyHelper":"x"}` {
		t.Errorf("the copies bound: %q", seen)
	}
	for _, src := range binds {
		if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy %s is left after the check", src)
		}
	}
	answer = sys.Result{ExitCode: 1, Stderr: []byte("the disk is full\n")}
	if status, _ := w.d.commandCheck(cat, &m, 0, nil); status != StatusFail {
		t.Errorf("an export check's exit 1: %s", status)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", settings); err != nil {
		t.Fatal(err)
	}
	if status, detail := w.d.commandCheck(cat, &m, 0, nil); status != StatusFail || !strings.Contains(detail, "symbolic link") {
		t.Errorf("a link read: %s %q", status, detail)
	}
}
