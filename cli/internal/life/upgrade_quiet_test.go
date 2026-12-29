package life

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// lineProgress is a command's steps without a terminal: a line per finished step, none for a wait.
type lineProgress struct{ w io.Writer }

func (p lineProgress) Start(string) func(bool, string) {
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

// installerSays is a quiet installer's standard output: its step lines, a warning to act on, its summary and log.
const installerSays = "✓ Preflight · 17 ok, 2 planned\n✓ Accounts\n✓ Tool tree\n! github: a credential was refused: sudo abox auth test github\n" +
	"abox 0.0.1-test is installed in /opt/abox; agentd is paused until a repository is added\nlog: /var/log/abox/install-x.log\n"

func quietUpgrade(t *testing.T, installExit int, verbose bool) (b *upgradeBox, shown, details *bytes.Buffer, err error) {
	t.Helper()
	b = newUpgradeBox(t)
	src, handed := upgradeRun(t, b, installExit)
	b.run.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, "--check") }).
		Prints("\n== preflight (read-only)\n  [ok]   privileges — root\n\npreflight: 17 ok, 2 planned, 0 warning(s), 0 failure(s)\n")
	b.run.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, "--non-interactive") }).Prints(installerSays).Exits(installExit)
	shown, details = &bytes.Buffer{}, &bytes.Buffer{}
	b.u.S.Out = sys.Detailed(shown, details)
	b.u.Progress, b.u.Verbose = lineProgress{shown}, verbose
	return b, shown, details, b.runUpgrade(src, false, handed)
}

// Quiet, an upgrade shows one line per phase, the installer's own step lines and warnings, and a summary; every other
// line is the details, and the log has it all.
func TestAQuietUpgradeShowsItsStepsAndASummary(t *testing.T) {
	b, shown, details, err := quietUpgrade(t, 0, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, b.err.String())
	}
	dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
	want := "✓ Preflight · 17 ok, 2 planned\n✓ Snapshot · " + dir + "\n✓ Accounts\n✓ Tool tree\n" +
		"! github: a credential was refused: sudo abox auth test github\n✓ Units started\n" +
		"abox 1.2.3-dev -> 0.0.1-test on this box. The snapshot is kept for a rollback.\nNext: sudo abox doctor\n"
	if shown.String() != want {
		t.Errorf("shown:\n%s\nwant:\n%s", shown.String(), want)
	}
	for _, line := range []string{"   upgrading abox 1.2.3-dev -> 0.0.1-test\n", "  [ok]   privileges — root\n",
		"abox 0.0.1-test is installed in /opt/abox; agentd is paused until a repository is added\n", "✓ Preflight · 17 ok, 2 planned\n"} {
		if !strings.Contains(details.String(), line) {
			t.Errorf("no %q in the details:\n%s", line, details.String())
		}
	}
	log := b.read(filepath.Join(b.p.LogDir, "upgrade-20261114T010203Z.log"))
	for _, line := range []string{"   upgrading abox", "✓ Snapshot · ", "✓ Accounts\n", "log: /var/log/abox/install-x.log\n", "✓ Units started\n",
		"Next: sudo abox doctor\n"} {
		if !strings.Contains(log, line) {
			t.Errorf("no %q in the log:\n%s", line, log)
		}
	}
	for _, c := range b.run.Recorded() {
		if slices.Contains(c.Cmd.Args, "--non-interactive") && slices.Contains(c.Cmd.Args, "--verbose") {
			t.Errorf("the installer is verbose without -v: %v", c.Cmd.Args)
		}
	}
}

// With -v the installer is asked its whole output, which the details (then shown) carry.
func TestAVerboseUpgradeAsksTheInstallersWholeOutput(t *testing.T) {
	b, _, details, err := quietUpgrade(t, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	verbose := false
	for _, c := range b.run.Recorded() {
		if slices.Contains(c.Cmd.Args, "--non-interactive") {
			verbose = slices.Contains(c.Cmd.Args, "--verbose")
		}
	}
	if !verbose || !strings.Contains(details.String(), "log: /var/log/abox/install-x.log\n") {
		t.Errorf("verbose %v, details:\n%s", verbose, details.String())
	}
}

// A failed upgrade says the rollback, then what it left visibly: the snapshot, the failed phase's own details (no other
// phase's: the preflight's report, the snapshot's notes stay in the log), the log and the next command.
func TestAFailedQuietUpgradeSaysItsRollbackVisibly(t *testing.T) {
	b, shown, details, err := quietUpgrade(t, 1, false)
	if err != ErrReported {
		t.Fatalf("%v", err)
	}
	dir := filepath.Join(b.u.SnapshotRoot(), "20261114T010203Z")
	if got := shown.String(); !strings.HasSuffix(got, "✗ Installing abox 0.0.1-test failed\n✓ Rolled back to abox 1.2.3-dev\n") ||
		strings.Contains("\n"+got, "\n   ") {
		t.Errorf("shown:\n%s", got)
	}
	log := b.p.LogDir + "/upgrade-20261114T010203Z.log"
	want := "The upgrade failed. abox 1.2.3-dev is back as it was. Snapshot: " + dir + "\n" +
		"Details:\n   installing abox 0.0.1-test from " + filepath.Join(b.root, "src") + "\n✓ Preflight · 17 ok, 2 planned\n" +
		"abox 0.0.1-test is installed in /opt/abox; agentd is paused until a repository is added\nlog: /var/log/abox/install-x.log\n" +
		"Full log: sudo abox logs (" + log + ")\nNext: sudo abox doctor\n"
	if !strings.HasSuffix(b.err.String(), want) {
		t.Errorf("stderr:\n%s\nwant the end:\n%s", b.err.String(), want)
	}
	if !strings.Contains(details.String(), "   the upgrade failed. abox is rolling back to the snapshot\n") {
		t.Errorf("details:\n%s", details.String())
	}
	if target, err := os.Readlink(filepath.Join(b.p.LogDir, "latest.log")); err != nil || target != log {
		t.Errorf("latest.log -> %q (%v): sudo abox logs would not show the upgrade's", target, err)
	}
}

// A failed phase with many details shows its last ten lines and says how many there were; with -v (shown as they came)
// none, the log line only.
func TestAFailedUpgradeShowsTheLastLinesOfItsFailedPhase(t *testing.T) {
	var says strings.Builder
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&says, "installer line %d\n", i)
	}
	for _, verbose := range []bool{false, true} {
		b := newUpgradeBox(t)
		src, handed := upgradeRun(t, b, 1)
		b.run.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, "--non-interactive") }).Prints(says.String()).Exits(1)
		var shown, details bytes.Buffer
		b.u.S.Out = sys.Detailed(&shown, &details)
		b.u.Progress, b.u.Verbose = lineProgress{&shown}, verbose
		if err := b.runUpgrade(src, false, handed); err != ErrReported {
			t.Fatalf("%v", err)
		}
		errs := b.err.String()
		tail := "Details (the last 10 of 15 lines):\ninstaller line 5\n"
		if got := strings.Contains(errs, tail) && strings.Contains(errs, "installer line 14\nFull log: sudo abox logs (") &&
			!strings.Contains(errs, "installer line 4\n"); got == verbose {
			t.Errorf("-v %v: the last lines %v:\n%s", verbose, got, errs)
		}
		if !strings.Contains(errs, "Full log: sudo abox logs (") || !strings.HasSuffix(errs, "Next: sudo abox doctor\n") {
			t.Errorf("-v %v: %s", verbose, errs)
		}
	}
}

// A hand-over passes the options before the verb on.
func TestAHandOverPassesTheGlobals(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
	b.u.Globals = []string{"-v", "--client-term"}
	if err := b.runUpgrade(src, false, handed); err != nil {
		t.Fatal(err)
	}
	if len(*handed) != 1 || !strings.Contains(strings.Join((*handed)[0].Args, " "), "/bin/abox -v --client-term upgrade --source ") {
		t.Errorf("%+v", *handed)
	}
}
