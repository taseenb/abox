package extcmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

func lsRemoteFake(tags ...string) func(h *clitest.Harness) {
	return func(h *clitest.Harness) {
		var out string
		for _, t := range tags {
			out += strings.Repeat("ab", 20) + "\trefs/tags/" + t + "\n"
		}
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "ls-remote") }).Prints(out)
	}
}

func TestUpdateOnAVersionTagFetchesTheNewestTag(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installedFromGit("v1.0.0")
	code, out, errOut := w.run(lsRemoteFake("v1.0.0", "v0.9.0"), "ext", "update", "outside-hello")
	if code != 0 || out != "nothing to update: outside-hello is at the newest tag v1.0.0\n" {
		t.Fatalf("exit %d: %q %s", code, out, errOut)
	}
	code, out, errOut = w.run(func(h *clitest.Harness) {
		gitFake(fixtureV2(t), strings.Repeat("cd", 20))(h)
		lsRemoteFake("v1.0.0", "v2.0.0", "v1.4.0")(h)
		h.Prompt.Answers = []string{"y"}
	}, "ext", "update", "outside-hello")
	if code != 0 || !strings.Contains(out, "Updating to the newest tag v2.0.0\n") ||
		!strings.Contains(out, "Source   git https://example.com/acme/outside-hello @ v2.0.0 (commit ") {
		t.Fatalf("exit %d:\n%s\n%s", code, out, errOut)
	}
}

func TestUpdateCheckNamesTheNewerTagAndTheListShowsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installedFromGit("v1.0.0")
	code, out, errOut := w.run(lsRemoteFake("v1.0.0", "v1.3.0"), "ext", "update", "--check")
	if code != 0 || out != "outside-hello 1.0.0: 1.3.0 available, run sudo abox ext update outside-hello\n" {
		t.Fatalf("exit %d: %q %s", code, out, errOut)
	}
	code, out, errOut = w.run(nil, "ext", "list")
	if code != 0 || !strings.Contains(out, "outside-hello  1.0.0    added, 1.3.0 available  outside ") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	code, out, _ = w.run(nil, "ext", "list", "--json")
	if code != 0 || !strings.Contains(out, `"latest":"1.3.0"`) {
		t.Errorf("--json:\n%s", out)
	}
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "git" {
			t.Errorf("the list ran git: %v", c.Cmd.Args)
		}
	}
	if code, _, errOut := w.run(nil, "ext", "update", "--check", "--ref", "v2.0.0"); code != 2 || !strings.Contains(errOut, "--check reads the newest tags") {
		t.Errorf("--check --ref: exit %d %s", code, errOut)
	}
}
