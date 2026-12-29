package life

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// installLines is a command's steps without a terminal (flow.Progress's lines): a line per finished step, none for a
// wait, and the lines said with nothing to wait for.
type installLines struct{ w io.Writer }

func (p installLines) Start(string) func(bool, string) {
	return func(ok bool, said string) {
		switch {
		case said == "":
		case ok:
			fmt.Fprintf(p.w, "✓ %s\n", said)
		default:
			fmt.Fprintf(p.w, "✗ %s\n", said)
		}
	}
}

func (p installLines) Say(words string)  { fmt.Fprintf(p.w, "✓ %s\n", words) }
func (p installLines) Warn(words string) { fmt.Fprintf(p.w, "! %s\n", words) }

// quietInstall is a fresh install's run past its preflight (11 ok, 6 to do) in test mode: the install's own steps,
// each Do replaced by one that prints what the real one does (info lines, a sub-banner, a child's output and
// warnings); fail names a step that fails. Its output, standard error and log.
func quietInstall(t *testing.T, verbose bool, fail string) (out, errs string, log string, code int) {
	t.Helper()
	in, _, root := installWorld(t)
	var stdout, stderr bytes.Buffer
	in.S.Out, in.S.Err = &stdout, &stderr
	in.Progress, in.Opts.Verbose = installLines{&stdout}, verbose
	in.AptBusy = func() (sys.AptHolder, bool) { return sys.AptHolder{}, false }
	in.Src = filepath.Join(root, "src")
	writeTestFile(t, filepath.Join(in.Src, "VERSION"), "1.2.3\n", 0o644)
	in.output()
	steps := in.steps()
	for i := range steps {
		s := &steps[i]
		title := s.Title
		s.Do = func() error {
			in.info("did %s", title)
			fmt.Fprintf(sys.DetailsOf(in.out), "\n== %s's own part\n", title)
			fmt.Fprintf(in.session().Out, "a child of %s says this\n", title)
			switch title {
			case "service account":
				in.service = &ServiceAccount{Name: "abox", UID: "1001", Group: "abox", Home: "/home/abox"}
				in.agents, in.web = &ServiceAccount{Name: "abox-agent"}, &ServiceAccount{Name: "abox-web"}
			case "models":
				in.seedModel = "acme/fast"
			case "credential validation":
				fmt.Fprintf(in.details(), "%sextension forge: its credentials did not pass the test\n", warningMark)
				in.refused = append(in.refused, refusal{id: "forge", seal: "sudo abox auth set forge_token"})
				fmt.Fprintf(in.session().Err, "%sno key for the default model's provider\n", warningMark)
			case "final verification":
				fmt.Fprint(in.session().Err, "  [ok]   distribution — debian 12\n\ndoctor: 37 ok, 0 planned, 6 warning(s), 0 failure(s)\n")
				in.doctorWarn = doctorWarnings([]byte(`{"ok": 37, "warn": 6, "plan": 0, "fail": 0, "checks": []}`))
			}
			if title != "" && title == fail {
				fmt.Fprintf(in.session().Err, "E: Unable to locate package rsync\n")
				return errors.New("could not install: rsync")
			}
			return nil
		}
	}
	in.hs = &harnessState{id: "h", m: &ext.Manifest{ID: "h", Name: "H"}}
	if err := in.preflightSaid(in.Progress.Start("Preflight"), &Preflight{ok: 11, plan: 6}); err != nil {
		t.Fatal(err)
	}
	code = in.finish(in.install(steps))
	data, err := os.ReadFile(in.logFile)
	if err != nil {
		t.Fatal(err)
	}
	return stdout.String(), stderr.String(), string(data), code
}

// A fresh install, quiet: a line per step (its warnings "!"), a two-line summary and the log's path, at most 15 lines;
// no banner, table, timing or indented log line. The log has every line but the step lines (its banners say them).
func TestAQuietInstallPrintsItsStepsAndASummary(t *testing.T) {
	out, errs, log, code := quietInstall(t, false, "")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) > 15 {
		t.Errorf("%d lines, at most 15:\n%s", len(lines), out)
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "== ") || strings.Contains(l, "[ok]") || strings.Contains(l, "done in") || strings.HasPrefix(l, "   ") ||
			strings.Contains(l, "says this") {
			t.Errorf("a line of the details is visible: %q", l)
		}
	}
	for _, want := range []string{"✓ Preflight · 11 ok, 6 to do\n", "✓ Accounts · abox, abox-agent, abox-web\n",
		"✓ Tool tree · Node ", "✓ Models · acme/fast\n", "✓ Web UI · 127.0.0.1:",
		"! Credential check: forge's credentials did not pass. See why with sudo abox auth test forge. Replace them with sudo abox auth set forge_token\n",
		"! Final check: the doctor found 6 warnings. See them with sudo abox doctor\n",
		"abox 1.2.3 is installed in ", "The box is on standby until you add a repository. Run sudo abox repos add, then sudo abox standby off\n",
		"log: "} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing:\n%s", want, out)
		}
	}
	for _, hidden := range []string{"Instance manifest", "Directories", "Manifest\n"} {
		if strings.Contains(out, hidden) {
			t.Errorf("the wait %q left a line:\n%s", hidden, out)
		}
	}
	if errs != "abox: warning: no key for the default model's provider\n" {
		t.Errorf("standard error: a warning stays, the rest is the details: %q", errs)
	}
	for _, want := range []string{"\n== service account\n", "   did host packages\n", "== web UI's own part\n",
		"a child of runtime smoke says this\n", "abox install complete (abox 1.2.3).", "   done in ", "doctor: 37 ok",
		"abox: warning: extension forge: its credentials did not pass the test", "The box is on standby until", "log: "} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}

// -v: every line of the log on the output too, beside the step lines.
func TestAVerboseInstallPrintsItsLogToo(t *testing.T) {
	out, errs, log, code := quietInstall(t, true, "")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	for _, want := range []string{"\n== service account\n", "   did host packages\n", "a child of runtime smoke says this\n",
		"abox install complete (abox 1.2.3).", "✓ Host packages\n", "log: "} {
		if !strings.Contains(out, want) {
			t.Errorf("-v: %q is missing from the output", want)
		}
	}
	if errs != "" || !strings.Contains(out, "abox: warning: no key for the default model's provider") {
		t.Errorf("-v: the warning is in the output, once: %q", errs)
	}
	if !strings.Contains(log, "   did host packages\n") {
		t.Error("-v: the log lost its details")
	}
}

// A failing step: its line fails, its details are printed under Details: (the steps before it are not), then the
// error, the log's path and what to run next; the log has them too.
func TestAFailingInstallStepPrintsItsDetailsAndTheLog(t *testing.T) {
	out, errs, log, code := quietInstall(t, false, "host packages")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasSuffix(out, "✓ Accounts · abox, abox-agent, abox-web\n✗ Host packages\n") {
		t.Errorf("the output:\n%s", out)
	}
	want := "abox: could not install: rsync\nDetails:\n   did host packages\n\n== host packages's own part\n" +
		"a child of host packages says this\nE: Unable to locate package rsync\n"
	if !strings.HasPrefix(errs, want) || !strings.Contains(errs, "abox: the install failed (exit 1). Log: ") ||
		!strings.Contains(errs, "sudo abox doctor --fix") || strings.Contains(errs, "service account") {
		t.Errorf("standard error:\n%s\nwant it to start with:\n%s", errs, want)
	}
	if !strings.Contains(log, "abox: the install failed (exit 1)") || !strings.Contains(log, "E: Unable to locate package rsync") {
		t.Errorf("the log:\n%s", log)
	}
	if _, verbose, _, _ := quietInstall(t, true, "host packages"); strings.Contains(verbose, "Details:") {
		t.Errorf("-v showed the details already: %q", verbose)
	}
}

// A failing preflight: each warning a line, the step fails, and the error names each failure.
func TestAFailingPreflightNamesItsFailures(t *testing.T) {
	in, _, _ := installWorld(t)
	var out bytes.Buffer
	in.S.Out, in.Progress = &out, installLines{&out}
	in.output()
	pf := &Preflight{Out: io.Discard}
	pf.line("ok", "privileges", "root")
	pf.line("fail", "distribution", "ubuntu 20.04 is not supported (Ubuntu 24.04/26.04, Debian 12/13)")
	pf.line("warn", "disk space", "3 GB free")
	pf.line("fail", "apt", "apt-based hosts only")
	err := in.preflightSaid(in.Progress.Start("Preflight"), pf)
	if want := "preflight failed: distribution: ubuntu 20.04 is not supported (Ubuntu 24.04/26.04, Debian 12/13); apt: apt-based hosts only"; err == nil || err.Error() != want {
		t.Errorf("%v", err)
	}
	if out.String() != "! disk space: 3 GB free\n✗ Preflight · 2 failed\n" {
		t.Errorf("%q", out.String())
	}
}

// The preflight's line says what it has to do only when there is something (C-M7's smoke): "19 ok", never "0 to do".
func TestThePreflightsLineSaysNothingToDoByNotSayingIt(t *testing.T) {
	for plan, want := range map[int]string{0: "Preflight · 19 ok", 2: "Preflight · 19 ok, 2 to do"} {
		var said string
		in := &Install{}
		if err := in.preflightSaid(func(_ bool, words string) { said = words }, &Preflight{ok: 19, plan: plan}); err != nil || said != want {
			t.Errorf("%d to do: %q %v, want %q", plan, said, err, want)
		}
	}
}
