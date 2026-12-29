package logs_test

import (
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/logs"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	logs.Register(reg)
	return reg
}

// harness: a box whose deployed configuration names OpenCode, as the installer seeds it.
func harness(t *testing.T, root string) *clitest.Harness {
	return harnessNaming(t, root, `{"opencode": {}}`)
}

// harnessNaming: a box whose deployed configuration's extensions are exts.
func harnessNaming(t *testing.T, root, exts string) *clitest.Harness {
	t.Helper()
	root = clitest.MakeBox(t, root)
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(`{"extensions": `+exts+`}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return clitest.New(map[string]string{"ABOX_ROOT": root})
}

// No harness is a state: the journal of a box whose configuration names none reads agentd and the web only.
func TestTheJournalOfABoxWithNoHarnessReadsNone(t *testing.T) {
	h := harnessNaming(t, t.TempDir(), `{}`)
	if code := h.Run(registry(), "journal", "-n", "7"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if calls := h.Exec.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != "journalctl -u abox-agentd.service -u abox-web.service -n 7 --no-pager" {
		t.Errorf("exec %q", calls)
	}
}

// A box with two harnesses: harness reads both units, the default's first; a harness's id or alias reads its own.
func TestTheJournalOfABoxWithTwoHarnesses(t *testing.T) {
	for args, want := range map[string]string{
		"journal -n 7":                         "journalctl -u abox-opencode.service -u abox-claude-code.service -u abox-agentd.service -u abox-web.service -n 7 --no-pager",
		"journal -n 7 --unit claude":           "journalctl -u abox-claude-code.service -n 7 --no-pager",
		"journal -n 7 --unit web,claude-code":  "journalctl -u abox-claude-code.service -u abox-web.service -n 7 --no-pager",
		"journal -n 7 --unit opencode,harness": "journalctl -u abox-opencode.service -u abox-claude-code.service -n 7 --no-pager",
	} {
		root := clitest.MakeBox(t, t.TempDir())
		clitest.TwoHarnesses(t, root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
		h := clitest.New(map[string]string{"ABOX_ROOT": root})
		if code := h.Run(registry(), strings.Fields(args)...); code != 0 {
			t.Fatalf("%s: %s", args, h.Err.String())
		}
		if calls := h.Exec.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != want {
			t.Errorf("%s: exec %q, want %s", args, calls, want)
		}
	}
}

func writeLog(t *testing.T, dir, name string, at time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLogsTailsTheLatestThenTheNewest(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "var", "log", "abox")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	h := harness(t, root)
	if code := h.Run(registry(), "logs"); code != 1 || !strings.Contains(h.Err.String(), "no logs in "+dir) {
		t.Fatalf("empty: %d %q", code, h.Err.String())
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeLog(t, dir, "install-1.log", base)
	newest := writeLog(t, dir, "doctor-2.log", base.Add(time.Hour))
	writeLog(t, dir, ".hidden.log", base.Add(2*time.Hour)) // a glob never matches a dotfile
	writeLog(t, dir, "notes.txt", base.Add(3*time.Hour))
	if err := os.Mkdir(filepath.Join(dir, "z.log"), 0o755); err != nil { // a directory is not a log
		t.Fatal(err)
	}
	h = harness(t, root)
	if code := h.Run(registry(), "logs", "-n", "2"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got, want := h.Exec.Calls(), [][]string{{"tail", "-n", "2", newest}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exec %q, want %q", got, want)
	}
	latest := writeLog(t, dir, "latest.log", base)
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"logs"}, []string{"tail", "-n", "200", latest}},
		{[]string{"logs", "-f"}, []string{"tail", "-n", "200", "-f", latest}},
		{[]string{"logs", "--follow", "-n", "5"}, []string{"tail", "-n", "5", "-f", latest}},
	} {
		h := harness(t, root)
		if code := h.Run(registry(), c.args...); code != 0 {
			t.Fatalf("%v: %s", c.args, h.Err.String())
		}
		if got := h.Exec.Calls(); len(got) != 1 || !reflect.DeepEqual(got[0], c.want) {
			t.Errorf("%v: exec %q, want %q", c.args, got, c.want)
		}
	}
}

// latest.log links to the last install's or upgrade's log and latest-doctor.log to the last doctor's: the newer log shows.
func TestLogsTailsTheNewerOfTheTwoLatestLogs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "var", "log", "abox")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	upgrade := writeLog(t, dir, "upgrade-1.log", base)
	doctor := writeLog(t, dir, "doctor-1.log", base.Add(time.Hour))
	for link, target := range map[string]string{"latest.log": upgrade, "latest-doctor.log": doctor} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		upgraded time.Time
		want     string
	}{{base, "latest-doctor.log"}, {base.Add(2 * time.Hour), "latest.log"}} {
		if err := os.Chtimes(upgrade, c.upgraded, c.upgraded); err != nil {
			t.Fatal(err)
		}
		h := harness(t, root)
		if code := h.Run(registry(), "logs"); code != 0 {
			t.Fatal(h.Err.String())
		}
		if got, want := h.Exec.Calls(), [][]string{{"tail", "-n", "200", filepath.Join(dir, c.want)}}; !reflect.DeepEqual(got, want) {
			t.Errorf("exec %q, want %q", got, want)
		}
	}
}

func TestJournalRunsJournalctl(t *testing.T) {
	for _, c := range []struct {
		args   []string
		golden string
	}{
		{[]string{"journal", "-n", "7"}, "journal-argv.txt"},
		{[]string{"journal"}, "journal-default-argv.txt"},
	} {
		recorded, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "logs", c.golden))
		if err != nil {
			t.Fatal(err)
		}
		h := harness(t, t.TempDir())
		if code := h.Run(registry(), c.args...); code != 0 {
			t.Fatal(h.Err.String())
		}
		calls := h.Exec.Calls()
		if len(calls) != 1 || strings.Join(calls[0], " ")+"\n" != string(recorded) {
			t.Errorf("%v: exec %q, recorded %q", c.args, calls, recorded)
		}
	}
	h := harness(t, t.TempDir())
	h.Run(registry(), "journal", "-f", "-n", "3")
	if got := strings.Join(h.Exec.Calls()[0], " "); got != "journalctl -u abox-opencode.service -u abox-agentd.service -u abox-web.service -n 3 -f --no-pager" {
		t.Fatalf("%s", got)
	}
}

func TestWrongOptionsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"logs", "--bogus"}, {"journal", "--bogus"}, {"logs", "-n", "many"}, {"journal", "-n", "-1"}, {"logs", "--json"}, {"logs", "extra"}} {
		h := harness(t, t.TempDir())
		if code := h.Run(registry(), args...); code != 2 || len(h.Exec.Calls()) != 0 {
			t.Errorf("%v: exit %d, exec %q, stderr %q", args, code, h.Exec.Calls(), h.Err.String())
		}
	}
}

func TestTheClientRunsThemWithSudoButTheBoxDoesNotDemandRoot(t *testing.T) {
	for _, c := range registry().All() {
		if !c.SudoOnBox || c.Needs&cli.NeedRoot != 0 || !c.NoJSON || c.Remote != cli.RemotePassthrough {
			t.Errorf("%s: %+v", c.Name(), c.Spec)
		}
	}
}

const (
	jsonHead = "journalctl -o json --no-pager --all " +
		"--output-fields=MESSAGE,PRIORITY,_PID,_COMM,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,UNIT,OBJECT_SYSTEMD_UNIT"
	allUnits = " -u abox-opencode.service -u abox-agentd.service -u abox-web.service"
)

func journalGolden(name string) string {
	return filepath.Join("..", "..", "..", "testdata", "golden", "journal", name)
}

// {"entry":{…}} or {"gap":true} per line, shared with the helper's journal operations.
func TestJournalJSONGolden(t *testing.T) {
	fixture, err := clitest.ReadGolden(t, journalGolden("journalctl.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	h := harness(t, t.TempDir())
	h.Runner.On("journalctl").Prints(string(fixture))
	if code := h.Run(registry(), "journal", "--json", "-n", "4"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got, want := h.Runner.Calls(), []string{jsonHead + allUnits + " -n 4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
	if len(h.Exec.Calls()) != 0 {
		t.Errorf("--json replaced the process: %q", h.Exec.Calls())
	}
	golden := journalGolden("journal-json.jsonl")
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(golden, []byte(h.Out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := clitest.ReadGolden(t, golden)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Out.String(); got != string(want) {
		t.Errorf("journal --json differs from %s:\n%s", golden, got)
	}
}

func TestJournalJSONFollows(t *testing.T) {
	fixture, err := clitest.ReadGolden(t, journalGolden("journalctl.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(fixture), "\n")
	h := harness(t, t.TempDir())
	h.Runner.On("journalctl").Prints(lines[0])
	if code := h.Run(registry(), "journal", "--json", "-f", "-n", "2", "--unit", "web,agentd"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got := h.Runner.Calls(); len(got) != 1 || got[0] != jsonHead+" -u abox-agentd.service -u abox-web.service -f -n 2" {
		t.Errorf("calls %q", got)
	}
	if out := h.Out.String(); !strings.HasPrefix(out, `{"entry":{"cursor":"s=`) || strings.Count(out, "\n") != 1 {
		t.Errorf("out %q", out)
	}
	// a catch-up larger than a view leaves a gap; the gap and the last 1999 fill a view of 2000
	after := "s=632d28cecf54408c843f9b7e92642589;i=1"
	var many strings.Builder
	for i := 0; i < 2001; i++ {
		many.WriteString(lines[1])
	}
	h = harness(t, t.TempDir())
	h.Runner.On("journalctl").Once().Prints(many.String())
	h.Runner.On("journalctl").Once().Prints(lines[1] + lines[2])
	h.Runner.On("journalctl").Once().Prints(lines[3])
	if code := h.Run(registry(), "journal", "--json", "--follow", "--after-cursor", after); code != 0 {
		t.Fatal(h.Err.String())
	}
	calls := h.Runner.Calls()
	if len(calls) != 3 || calls[0] != jsonHead+allUnits+" --after-cursor="+after+" -n 2001" || calls[1] != jsonHead+allUnits+" -n 1999" ||
		!strings.HasPrefix(calls[2], jsonHead+allUnits+" --after-cursor=s=632d28cecf54408c843f9b7e92642589;i=78143;") {
		t.Errorf("calls %q", calls)
	}
	out := strings.Split(strings.TrimSuffix(h.Out.String(), "\n"), "\n")
	if len(out) != 4 || out[0] != `{"gap":true}` || !strings.Contains(out[3], `"unit":"harness"`) {
		t.Errorf("out %q", out)
	}
	h = harness(t, t.TempDir())
	h.Runner.On("journalctl").Exits(1).Complains("Failed to seek to cursor: Invalid argument\n")
	if code := h.Run(registry(), "journal", "--json", "-f", "--after-cursor", "s=00"); code != 1 || !strings.Contains(h.Err.String(), "bad cursor") {
		t.Errorf("exit %d, stderr %q", code, h.Err.String())
	}
}

func TestJournalUnits(t *testing.T) {
	h := harness(t, t.TempDir())
	if code := h.Run(registry(), "journal", "--unit", "web"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got := strings.Join(h.Exec.Calls()[0], " "); got != "journalctl -u abox-web.service -n 100 --no-pager" {
		t.Errorf("%s", got)
	}
	// the helper's instances match by pattern, as root sees them
	h = harness(t, t.TempDir())
	if code := h.Run(registry(), "journal", "--unit", "helper,secrets-proxy"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got := strings.Join(h.Exec.Calls()[0], " "); got != "journalctl -u abox-secrets-proxy.* -u abox-admin@*.service -n 100 --no-pager" {
		t.Errorf("%s", got)
	}
	// the gateway's service and socket, and the person's session server
	h = harness(t, t.TempDir())
	if code := h.Run(registry(), "journal", "--unit", "session,gateway"); code != 0 {
		t.Fatal(h.Err.String())
	}
	if got := strings.Join(h.Exec.Calls()[0], " "); got != "journalctl -u abox-gateway.* -u abox-dev-* -n 100 --no-pager" {
		t.Errorf("%s", got)
	}
	// the patterns are the box's units: the gateway's two, the person's server and a session's TUI
	for _, c := range []struct{ pattern, unit string }{{"abox-gateway.*", box.GatewayUnit}, {"abox-gateway.*", box.GatewaySocketUnit},
		{"abox-dev-*", box.DevServerUnit("opencode")}, {"abox-dev-*", box.DevUnitPrefix + "session-x.service"}} {
		if ok, _ := path.Match(c.pattern, c.unit); !ok {
			t.Errorf("%s does not match %s", c.pattern, c.unit)
		}
	}
	// an unknown unit is refused with the list, the new units in it
	h = harness(t, t.TempDir())
	if code := h.Run(registry(), "journal", "--unit", "sshd"); code != 2 || len(h.Exec.Calls()) != 0 ||
		!strings.Contains(h.Err.String(), "helper, gateway, session") {
		t.Errorf("exit %d, exec %q, stderr %q", code, h.Exec.Calls(), h.Err.String())
	}
}

func TestJournalJSONUsage(t *testing.T) {
	c := "s=632d28cecf54408c843f9b7e92642589;i=1"
	for _, args := range [][]string{
		{"journal", "--after-cursor", c},
		{"journal", "--after-cursor", c, "-f"},
		{"journal", "--json", "--after-cursor", c},
		{"journal", "--json", "-f", "--after-cursor", c, "-n", "5"},
		{"journal", "--json", "-f", "--after-cursor", "zz"},
		{"journal", "--json", "-f", "--after-cursor", ""},
		{"journal", "--unit", "nginx"},
		{"journal", "--json", "--unit", ""},
		{"journal", "--json", "-n", "-1"},
		{"journal", "--json", "extra"},
	} {
		h := harness(t, t.TempDir())
		if code := h.Run(registry(), args...); code != 2 || len(h.Exec.Calls()) != 0 || len(h.Runner.Calls()) != 0 {
			t.Errorf("%q: exit %d, exec %q, calls %q, stderr %q", args, code, h.Exec.Calls(), h.Runner.Calls(), h.Err.String())
		}
	}
}

// journal --ext ID reads an installed extension's lines; one not installed is refused, naming those that are.
func TestJournalReadsAnExtensionsLines(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	instance := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"hello":{"v":3,"origin":"x","version":"1.0.0","options_hash":"","status":"installed","digest":""}}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "instance.json"), []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	if code := h.Run(registry(), "journal", "--ext", "hello"); code != 1 || !strings.Contains(h.Err.String(), "needs root") {
		t.Fatalf("--ext without root: %d %q", code, h.Err.String())
	}
	h = clitest.New(map[string]string{"ABOX_ROOT": root})
	h.Env.IsRoot = func() bool { return true }
	if code := h.Run(registry(), "journal", "--ext", "hello", "-n", "5"); code != 0 {
		t.Fatal(h.Err.String())
	}
	want := "journalctl -u abox-hello.service -u abox-hello@*.service -u abox-hook-hello_* -u abox-op-hello_* -u abox-exports-hello_* -u abox-check-hello_* -n 5 --no-pager"
	if got := strings.Join(h.Exec.Calls()[0], " "); got != want {
		t.Errorf("%s", got)
	}
	for _, args := range [][]string{{"journal", "--ext", "nope"}, {"journal", "--ext", "hello", "--unit", "web"}} {
		h = clitest.New(map[string]string{"ABOX_ROOT": root})
		h.Env.IsRoot = func() bool { return true }
		if code := h.Run(registry(), args...); code != 2 || len(h.Exec.Calls()) != 0 {
			t.Errorf("%v: %d %q", args, code, h.Err.String())
		}
		if args[2] == "nope" && !strings.Contains(h.Err.String(), "Installed extensions: hello") {
			t.Errorf("the refusal names no installed extension: %q", h.Err.String())
		}
	}
}

// journal --ext git reads git's units and its transient units after "git_": none of git-hub's.
func TestJournalOfAnExtensionIsNotAnotherWhoseIDExtendsIt(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	git := `{"id":"git","version":"1.0.0","name":"Git","description":"G.","services":{"git":{"run":["/bin/true"]},"web":{"run":["/bin/true"]}}}`
	rec := func(m string) string {
		return `{"v":3,"origin":"x","version":"1.0.0","options_hash":"","status":"installed","digest":"","manifest":` + m + `}`
	}
	instance := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"git":` + rec(git) + `,"git-hub":` +
		rec(`{"id":"git-hub","version":"1.0.0","name":"H","description":"H."}`) + `}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "instance.json"), []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	h.Env.IsRoot = func() bool { return true }
	if code := h.Run(registry(), "journal", "--ext", "git"); code != 0 {
		t.Fatal(h.Err.String())
	}
	args := h.Exec.Calls()[0]
	var patterns []string
	for i, a := range args {
		if a == "-u" {
			patterns = append(patterns, args[i+1])
		}
	}
	if !slices.Contains(patterns, "abox-git-web.service") || !slices.Contains(patterns, "abox-git.service") {
		t.Errorf("git's own units: %q", patterns)
	}
	for _, other := range []string{"abox-git-hub.service", "abox-git-hub-web.service", "abox-git-hub@1.service",
		"abox-hook-git-hub_backup-1-1.service", "abox-op-git-hub_auth.status-0a0b0c0d.service", "abox-exports-git-hub_1-1.service",
		"abox-check-git-hub_0-1.service"} {
		for _, p := range patterns {
			if ok, _ := path.Match(p, other); ok {
				t.Errorf("%s matches git-hub's %s", p, other)
			}
		}
	}
	for _, own := range []string{"abox-hook-git_backup-1-1.service", "abox-op-git_auth.status-0a0b0c0d.service",
		"abox-exports-git_1-1.service", "abox-check-git_0-1.service"} {
		if !slices.ContainsFunc(patterns, func(p string) bool { ok, _ := path.Match(p, own); return ok }) {
			t.Errorf("no pattern matches git's %s", own)
		}
	}
}
