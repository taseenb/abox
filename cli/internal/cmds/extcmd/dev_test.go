package extcmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// devWorld: a client on a terminal whose box answers ext list with list, ext stage with consent, and the rest with
// nothing.
func devWorld(t *testing.T, list string, consent extflow.Consent, answers ...string) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	h, reg := clientWorldWith(t, func(sys.Cmd) sys.Result {
		answer, _ := json.Marshal(consent)
		return sys.Result{Stdout: answer}
	}, func(c sys.Cmd) sys.Result {
		if strings.Contains(c.Describe(), "ext list") && !isProbe(c) {
			return sys.Result{Stdout: []byte(list)}
		}
		return sys.Result{}
	})
	h.Env.InTTY, h.Env.ErrTTY = true, true
	h.Prompt.Answers = answers
	return h, reg
}

func devConsent(t *testing.T, dir string) extflow.Consent {
	t.Helper()
	digest := fixtureDigest(t, dir)
	return extflow.Consent{OK: true, ID: "outside-hello", Version: "1.0.0", Name: "Outside hello", Digest: digest,
		Staged: strings.TrimPrefix(digest, "sha256:"), Files: 5, Source: &extflow.ConsentSource{Kind: "dir", Location: "outside-hello"},
		AsRoot: &extflow.AsRoot{Hooks: []string{"up", "down"}}, Agents: &extflow.ConsentAgents{}}
}

const (
	noneInstalled  = `{"extensions":[{"id":"docker","installed":"1.0.0","origin":"abox"}]}`
	helloInstalled = `{"extensions":[{"id":"outside-hello","installed":"1.0.0","origin":"outside"}]}`
)

// A dev run from a client reads the box's record as the person, stages the tree, draws add's consent here and asks once:
// declined, nothing is installed and no journal follows; accepted, the staged tree is installed, then the journal.
func TestADevRunFromAClientAddsWithTheOneConsentThenFollowsTheJournal(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	c := devConsent(t, dir)
	h, reg := devWorld(t, noneInstalled, c, "")
	if code := h.Run(reg, "-b", "prod", "ext", "dev", dir); code != 0 {
		t.Fatalf("declined: exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	clitest.Golden(t, "dev-declined.txt", strings.ReplaceAll(h.Out.String(), c.Digest, "<DIGEST>"))
	if q := h.Prompt.Questions; !slices.Equal(q, []string{"Install outside-hello? [y/N] "}) {
		t.Errorf("questions %q", q)
	}
	list := sshCalls(h, "ext list")
	if len(list) != 1 || strings.Contains(list[0].Cmd.Describe(), "sudo") || len(sshCalls(h, "ext stage")) != 1 {
		t.Fatalf("the record's read and the stage: %q", h.Runner.Calls())
	}
	if len(sshCalls(h, "ext add")) != 0 || len(sshCalls(h, "journal")) != 0 {
		t.Fatalf("declined, yet: %q", h.Runner.Calls())
	}

	h, reg = devWorld(t, noneInstalled, c, "y")
	if code := h.Run(reg, "-b", "prod", "ext", "dev", dir, "--set", "x=1"); code != 0 {
		t.Fatalf("accepted: exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	stage, add, follow := sshCalls(h, "ext stage"), sshCalls(h, "ext add"), sshCalls(h, "journal")
	if len(stage) != 1 || strings.Contains(stage[0].Cmd.Describe(), "--for") || !strings.Contains(stage[0].Cmd.Describe(), "--set x=1") {
		t.Fatalf("the stage: %+v", stage)
	}
	if len(add) != 1 || !strings.Contains(add[0].Cmd.Describe(), "ext add outside-hello --staged "+c.Staged+" --yes --set x=1") ||
		strings.Contains(add[0].Cmd.Describe(), allowRootFlag) {
		t.Fatalf("the add: %q", h.Runner.Calls())
	}
	if len(follow) != 1 || !strings.Contains(follow[0].Cmd.Describe(), "sudo abox journal --ext outside-hello -f") {
		t.Fatalf("the follow: %q", h.Runner.Calls())
	}
	calls := h.Runner.Calls()
	if i, j := slices.IndexFunc(calls, func(s string) bool {
		return strings.Contains(s, "ext add") && !strings.Contains(s, "--abox-sudo-listing--")
	}),
		slices.IndexFunc(calls, func(s string) bool {
			return strings.Contains(s, "journal") && !strings.Contains(s, "--abox-sudo-listing--")
		}); i > j {
		t.Errorf("the journal followed before the add: %q", calls)
	}
}

// An installed id is updated: the stage is for it, the consent is update's, and an unchanged tree still follows.
func TestADevRunFromAClientUpdatesAnInstalledExtension(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	c := devConsent(t, dir)
	c.Version, c.Diff = "1.0.0", &extflow.ConsentDiff{FromVersion: "0.9.0"}
	h, reg := devWorld(t, helloInstalled, c, "y")
	if code := h.Run(reg, "-b", "prod", "ext", "dev", dir); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if q := h.Prompt.Questions; !slices.Equal(q, []string{"Update outside-hello? [y/N] "}) {
		t.Errorf("questions %q", q)
	}
	stage, update := sshCalls(h, "ext stage"), sshCalls(h, "ext update")
	if len(stage) != 1 || !strings.Contains(stage[0].Cmd.Describe(), "--for outside-hello") || len(sshCalls(h, "ext add")) != 0 {
		t.Fatalf("the stage: %q", h.Runner.Calls())
	}
	if len(update) != 1 || !strings.Contains(update[0].Cmd.Describe(), "ext update outside-hello --staged "+c.Staged+" --yes") ||
		len(sshCalls(h, "journal --ext outside-hello -f")) != 1 {
		t.Fatalf("the update and the follow: %q", h.Runner.Calls())
	}

	c.Unchanged, c.Diff = true, nil
	h, reg = devWorld(t, helloInstalled, c)
	if code := h.Run(reg, "-b", "prod", "ext", "dev", dir); code != 0 {
		t.Fatalf("unchanged: exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if !strings.Contains(h.Out.String(), "nothing to update: outside-hello 1.0.0 is already at "+c.Digest) || len(h.Prompt.Questions) != 0 ||
		len(sshCalls(h, "ext update")) != 0 || len(sshCalls(h, "journal --ext outside-hello -f")) != 1 {
		t.Fatalf("unchanged: %q %s", h.Runner.Calls(), h.Out.String())
	}
}

// On the box itself the add is ext add --from's, and a root-equivalent tree needs its id typed: anything else installs
// nothing and follows nothing; the id adds it, then the journal takes the process's place.
func TestADevRunOnTheBoxAsksForARootEquivalentTreesID(t *testing.T) {
	t.Parallel()
	dir := rootEquivalent(t, fixture(t))
	for _, c := range []struct {
		answer string
		added  bool
		says   string
	}{
		{"y", false, "that is not the extension's id, so nothing was added"},
		{"outside-hello", true, "added outside-hello"},
	} {
		w := newWorld(t)
		code, out, errOut := w.run(onTerminal("", c.answer), "ext", "dev", dir)
		added := strings.Contains(w.extensions(), `"outside-hello":{}`)
		if code != 0 || added != c.added || !strings.Contains(out+errOut, c.says) {
			t.Fatalf("%s: exit %d, added %v: %s %s", c.answer, code, added, out, errOut)
		}
		if q := w.h.Prompt.Questions; !slices.Equal(q, []string{"Type the extension's id (outside-hello) to add it: "}) ||
			!strings.Contains(out, "\nRisk     root-equivalent\n") {
			t.Errorf("%s: questions %q:\n%s", c.answer, q, out)
		}
		follow := w.h.Exec.Calls()
		if want := [][]string{{"abox", "journal", "--ext", "outside-hello", "-f"}}; c.added && !slices.EqualFunc(follow, want, slices.Equal) ||
			!c.added && len(follow) != 0 {
			t.Errorf("%s: the follow %q", c.answer, follow)
		}
	}
}

// No flag skips the question, and a dev run needs a terminal: each refusal sends nothing to the box.
func TestADevRunSkipsNoConsent(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	for _, c := range []struct {
		args     []string
		terminal bool
		says     string
	}{
		{[]string{"--yes"}, true, "unknown option: --yes"},
		{[]string{"--digest", "sha256:x"}, true, "unknown option: --digest"},
		{[]string{"--allow-root-equivalent"}, true, "unknown option: --allow-root-equivalent"},
		{[]string{"--json"}, true, "unknown option: --json"},
		{nil, false, "ext dev asks its question on a terminal, and there is none here. For a script, run abox ext add --from DIR " +
			"or abox ext update ID --from DIR, with --yes --digest DIGEST"},
	} {
		h, reg := devWorld(t, noneInstalled, devConsent(t, dir), "y")
		h.Env.InTTY = c.terminal
		if code := h.Run(reg, append([]string{"-b", "prod", "ext", "dev", dir}, c.args...)...); code != 2 || !strings.Contains(h.Err.String(), c.says) {
			t.Errorf("%q: exit %d: %s", c.args, code, h.Err.String())
		}
		if len(sshCalls(h, "")) != 0 || len(h.Prompt.Questions) != 0 {
			t.Errorf("%q: %q", c.args, h.Runner.Calls())
		}
	}
}
