package diag_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	diagcmd "github.com/taseenb/abox/cli/internal/cmds/diag"
	"github.com/taseenb/abox/cli/internal/diag"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(diagcmd.Commands()...)
	return reg
}

func TestStatusTakesNoArguments(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "status", "extra"); code != 2 || !strings.Contains(h.Err.String(), `status takes no arguments, got "extra"`) {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

// An invalid manifest is printed and exits 1: the report is the message.
func TestAnInvalidManifestExitsOne(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "etc", "abox", "instance.json")
	if err := os.WriteFile(manifest, []byte(`{"schema":"not-abox/instance@1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	h.Env.IsRoot = func() bool { return false }
	code := h.Run(registry(), "status")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (%q)", code, h.Err.String())
	}
	if want := "  Installed   INVALID manifest " + manifest + "\n"; !strings.Contains(h.Out.String(), want) {
		t.Errorf("missing %q in:\n%s", want, h.Out.String())
	}
	if strings.Contains(h.Out.String(), "Next:") {
		t.Errorf("an invalid manifest printed the next step:\n%s", h.Out.String())
	}
	if h.Err.String() != "" {
		t.Errorf("an invalid manifest said something on stderr: %q", h.Err.String())
	}
}

func TestStatusOnAMachineThatIsNotABox(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "status"); code != 1 || !strings.Contains(h.Err.String(), "runs on a box. Run abox -b BOX status") {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

// doctorHarness: an empty box: every tool check fails, enough to see log, header, trailer, exit status, --json.
func doctorHarness(t *testing.T) (*clitest.Harness, string) {
	t.Helper()
	root := t.TempDir()
	bash := filepath.Join(root, "opt", "abox", "bin", "abox")
	if err := os.MkdirAll(filepath.Dir(bash), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bash, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"})
	h.Env.IsRoot = func() bool { return false }
	h.Runner.On("").Exits(1)
	return h, root
}

// A human run writes its log (0640, latest-doctor.log) before the checks; a failed one names it last.
func TestTheDoctorWritesItsLogAndTheTrailer(t *testing.T) {
	h, root := doctorHarness(t)
	code := h.Run(registry(), "doctor")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (%s)", code, h.Err.String())
	}
	logDir := filepath.Join(root, "var", "log", "abox")
	path := filepath.Join(logDir, "doctor-"+clitest.Now.UTC().Format("20060102T150405Z")+".log")
	out := h.Out.String()
	if want := "  ["; !strings.HasPrefix(out, want) {
		t.Errorf("output starts %q, want %q", out[:min(len(out), 120)], want)
	}
	if want := "\nRun sudo abox doctor --fix to repair safe drift.\nThis check's log:         " + path + "\nInstall logs:             " + logDir + "\n"; !strings.HasSuffix(out, want) {
		t.Errorf("output ends %q", out[max(0, len(out)-160):])
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != out {
		t.Errorf("the log is not the output (%v):\n%s", err, data)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("log mode: %v %v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(logDir, "latest-doctor.log")); err != nil || target != path {
		t.Errorf("latest-doctor.log -> %q (%v)", target, err)
	}
	if !strings.Contains(out, "  [ok]   logs — "+logDir+" (2 file(s))\n") {
		t.Errorf("the logs check did not count the log and its link:\n%s", out)
	}
	if h.Err.String() != "" {
		t.Errorf("stderr %q (the human doctor's output is one stream)", h.Err.String())
	}
}

func TestTheDoctorJSONIsTheReportAlone(t *testing.T) {
	h, root := doctorHarness(t)
	code := h.Run(registry(), "doctor", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (%s)", code, h.Err.String())
	}
	if out := h.Out.String(); !strings.HasPrefix(out, "{\n  \"ok\": ") || !strings.Contains(out, "\n  \"checks\": [\n    {\n      \"status\": ") {
		t.Errorf("not jq's form:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "var", "log", "abox")); err == nil {
		t.Error("--json wrote a log")
	}
	if h.Err.String() != "" {
		t.Errorf("stderr %q", h.Err.String())
	}
}

// The install's last doctor (--after-install --json): the JSON alone on standard output, for its counts; the report a
// human run prints on standard error (the install's details), and in its log as a human run's.
func TestTheInstallsDoctorJSONKeepsItsReportAndLog(t *testing.T) {
	h, root := doctorHarness(t)
	code := h.Run(registry(), "doctor", "--after-install", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (%s)", code, h.Err.String())
	}
	var counts struct{ OK, Warn, Plan, Fail int }
	if err := json.Unmarshal(h.Out.Bytes(), &counts); err != nil || counts.OK == 0 || counts.Fail == 0 {
		t.Errorf("not the JSON alone (%v): %+v\n%s", err, counts, h.Out.String())
	}
	report := h.Err.String()
	if !strings.HasPrefix(report, "  [") || !strings.Contains(report, "\ndoctor: ") || !strings.Contains(report, "to repair safe drift") {
		t.Errorf("the report on standard error:\n%s", report)
	}
	path := filepath.Join(root, "var", "log", "abox", "doctor-"+clitest.Now.UTC().Format("20060102T150405Z")+".log")
	if data, err := os.ReadFile(path); err != nil || string(data) != report {
		t.Errorf("the log is not the report (%v):\n%s", err, data)
	}
}

func TestTheDoctorTakesOnlyItsOptions(t *testing.T) {
	for _, args := range [][]string{{"doctor", "extra"}, {"doctor", "--bogus"}} {
		h, _ := doctorHarness(t)
		if code := h.Run(registry(), args...); code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", args, code, h.Err.String())
		}
	}
}

func runHarness(t *testing.T, config string, exit int) (*clitest.Harness, string) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string, mode os.FileMode) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"install_id":"00000000-0000-4000-8000-000000000001",`+
		`"account":{"name":"abox","uid":1001,"group":"abox","home":"`+root+`/home/abox","marker":"abox-service-account"}}`+"\n", 0o644)
	write("etc/abox/config.json", config, 0o644)
	write("opt/abox/bin/agentd-wrapper", "#!/bin/sh\n", 0o755)
	write("opt/abox/opencode/opencode", "#!/bin/sh\n", 0o755)
	write("etc/credstore.encrypted/abox-opencode-server-password.cred", "sealed\n", 0o600)
	write("etc/credstore.encrypted/abox-provider-deepseek.cred", "sealed\n", 0o600)
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_USER": "abox", "ABOX_GROUP": "abox"})
	h.Env.IsRoot = func() bool { return false }
	h.Runner.On("systemd-run").Exits(exit)
	return h, root
}

func units(h *clitest.Harness) []string {
	var calls []string
	for _, c := range h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-run ") {
			calls = append(calls, c)
		}
	}
	return calls
}

func TestRunIsOneCycleWithItsExitStatus(t *testing.T) {
	h, _ := runHarness(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`, 4)
	if code := h.Run(registry(), "run", "--repo", "o/r"); code != 4 {
		t.Fatalf("exit %d, want the cycle's 4 (%s)", code, h.Err.String())
	}
	if h.Out.String() != "   starting one agentd cycle as abox\n" || h.Err.String() != "" {
		t.Errorf("stdout %q stderr %q", h.Out.String(), h.Err.String())
	}
	if calls := units(h); len(calls) != 1 || !strings.HasSuffix(calls[0], "/opt/abox/bin/agentd-wrapper --repo o/r --once") {
		t.Errorf("calls %q", calls)
	}

	// a harness with no model (with no harness there is no place for one, and nothing to warn of)
	h, _ = runHarness(t, `{"extensions": {"opencode": {}}}`, 0)
	if code := h.Run(registry(), "run", "--dry-run"); code != 0 {
		t.Fatalf("exit %d (%s)", code, h.Err.String())
	}
	if want := "abox: warning: no model is configured, so nothing will start work."; !strings.HasPrefix(h.Err.String(), want) {
		t.Errorf("stderr %q, want the no-model warning", h.Err.String())
	}
}

func TestRunNeedsAnInstalledBox(t *testing.T) {
	h, root := runHarness(t, `{"extensions": {"opencode": {}}}`, 0)
	if err := os.Remove(filepath.Join(root, "etc", "abox", "instance.json")); err != nil {
		t.Fatal(err)
	}
	bash := filepath.Join(root, "opt", "abox", "bin", "abox")
	if err := os.MkdirAll(filepath.Dir(bash), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bash, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code := h.Run(registry(), "run")
	want := "abox: warning: no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>\n" +
		"abox: abox is not installed (no valid " + filepath.Join(root, "etc", "abox", "instance.json") + ")\n"
	if code != 1 || h.Err.String() != want || len(units(h)) != 0 {
		t.Fatalf("exit %d, stderr %q (want %q), calls %q", code, h.Err.String(), want, units(h))
	}
}

// a dry run on a paused box would wait until resumed: refused (exit 1) with how to dry-run anyway.
func TestRunRefusesADryRunOnAPausedBox(t *testing.T) {
	h, root := runHarness(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`, 0)
	pause := filepath.Join(root, "etc", "abox", "STANDBY")
	if err := os.WriteFile(pause, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code := h.Run(registry(), "run", "--dry-run")
	want := "abox: the box is on standby (" + pause + "), so a dry run would wait until it ends: add --ignore-pause\n"
	if code != 1 || h.Err.String() != want || h.Out.String() != "" || len(units(h)) != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q (want %q), calls %q", code, h.Out.String(), h.Err.String(), want, units(h))
	}
}

func TestRunTakesOnlyItsOptions(t *testing.T) {
	for _, args := range [][]string{{"run", "extra"}, {"run", "--bogus"}, {"run", "--repo"}} {
		h, _ := runHarness(t, `{}`, 0)
		if code := h.Run(registry(), args...); code != 2 || len(units(h)) != 0 {
			t.Errorf("%v: exit %d, want 2 (%s)", args, code, h.Err.String())
		}
	}
	h, _ := runHarness(t, `{}`, 0)
	if code := h.Run(registry(), "run", "extra"); !strings.Contains(h.Err.String(), "abox: run takes no arguments, got \"extra\"\n") {
		t.Errorf("%d %q", code, h.Err.String())
	}
	h, _ = runHarness(t, `{}`, 0)
	base := h.Env.Getenv
	h.Env.Getenv = func(k string) string {
		if k == "ABOX_TEST" {
			return ""
		}
		return base(k)
	}
	if code := h.Run(registry(), "run", "--help"); code != 0 || !strings.Contains(h.Out.String(), "--ignore-pause") {
		t.Errorf("help: %d %q %q", code, h.Out.String(), h.Err.String())
	}
}

func TestRunRefusesADeployedConfigThatIsNotJSON(t *testing.T) {
	h, root := runHarness(t, "{not json\n", 0)
	code := h.Run(registry(), "run", "--dry-run")
	want := "abox: the deployed configuration " + filepath.Join(root, "etc", "abox", "config.json") + " is not JSON. Run sudo abox config sync\n"
	if code != 1 || h.Err.String() != want || len(units(h)) != 0 || h.Out.Len() != 0 {
		t.Fatalf("exit %d, stderr %q (want %q), stdout %q, calls %q", code, h.Err.String(), want, h.Out.String(), units(h))
	}
}

// A non-JSON deployed config is named in the warning (not "no model is configured"); status still reports.
func TestStatusNamesADeployedConfigThatIsNotJSON(t *testing.T) {
	h, root := runHarness(t, "{not json\n", 0)
	code := h.Run(registry(), "status")
	want := "abox: warning: the deployed configuration " + filepath.Join(root, "etc", "abox", "config.json") +
		" is not valid JSON, so no work starts. Run sudo abox config sync\n"
	if code != 0 || h.Err.String() != want {
		t.Fatalf("exit %d, stderr %q, want %q", code, h.Err.String(), want)
	}
	if !strings.HasPrefix(h.Out.String(), "BOX  ") || !strings.Contains(h.Out.String(), "\nNext: sudo abox doctor\n") {
		t.Errorf("the report was not printed after the warning:\n%s", h.Out.String())
	}
}

func TestRunHasNoJSON(t *testing.T) {
	h, _ := runHarness(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`, 0)
	if code := h.Run(registry(), "run", "--json"); code != 2 || len(units(h)) != 0 {
		t.Errorf("--json: exit %d (%s)", code, h.Err.String())
	}
}

func TestStatusJSON(t *testing.T) {
	h, root := runHarness(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`, 0)
	if code := h.Run(registry(), "status", "--json"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	var got diag.StatusData
	if err := json.Unmarshal(h.Out.Bytes(), &got); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, h.Out.String())
	}
	if got.Manifest.State != "ok" || got.Account == nil || got.Account.Name != "abox" || got.Model == nil || got.Model.Ref != "deepseek/deepseek-flash" ||
		got.Tools != filepath.Join(root, "opt", "abox") {
		t.Errorf("status --json: %+v", got)
	}
	if strings.Contains(h.Out.String(), "Next:") {
		t.Errorf("the text was printed with the JSON:\n%s", h.Out.String())
	}

	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "instance.json"), []byte(`{"schema":"not-abox/instance@1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.Out.Reset()
	if code := h.Run(registry(), "status", "--json"); code != 1 {
		t.Fatalf("an invalid manifest: exit %d", code)
	}
	got = diag.StatusData{}
	if err := json.Unmarshal(h.Out.Bytes(), &got); err != nil || got.Manifest.State != "invalid" {
		t.Errorf("an invalid manifest's JSON: %v %q", err, h.Out.String())
	}
}

// The core is host-neutral: run's help names the repository host, not GitHub.
func TestRunsHelpNamesTheRepositoryHost(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "run", "--help"); code != 0 || !strings.Contains(h.Out.String(), "writes nothing to the repository host") ||
		strings.Contains(h.Out.String(), "GitHub") {
		t.Errorf("exit %d: %s", code, h.Out.String())
	}
}
