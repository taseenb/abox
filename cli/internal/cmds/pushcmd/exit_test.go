package pushcmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ops"
)

// A draft that was not opened is shown, even when the host printed its own link, and it fails the command.
func TestAFailedDraftIsShownAndFails(t *testing.T) {
	p := &Pushed{SessionPushed: ops.SessionPushed{Unit: "web", Members: []ops.MemberPushed{
		{Repo: "acme/web", Branch: "abox/fix", Result: ops.PushedResult, Link: "https://host.test/acme/web/pull/new/abox/fix",
			Lines: []string{"remote: https://host.test/acme/web/pull/new/abox/fix", ops.DraftNotOpened + "the gateway answered 502"}},
	}}}
	var b bytes.Buffer
	p.Human(&b, nil)
	if !strings.Contains(b.String(), "acme/web: the draft was not opened: the gateway answered 502") {
		t.Fatalf("the failed draft is hidden:\n%s", b.String())
	}
	if p.ExitCode() != 1 {
		t.Fatalf("a failed draft exits %d", p.ExitCode())
	}
}

// The exit code is 1 when any member's push was refused (one of several, or every one), else 0.
func TestARefusedMemberExitsOne(t *testing.T) {
	ok := ops.MemberPushed{Repo: "acme/web", Branch: "abox/fix", Result: ops.PushedResult, Link: "https://host.test/acme/web/pull/7"}
	nothing := ops.MemberPushed{Repo: "acme/api", Branch: "main", Result: ops.NothingToPush}
	refused := ops.MemberPushed{Repo: "other/web", Branch: "topic", Result: ops.RefusedResult, Lines: []string{"! [remote rejected] topic -> topic (refused)"}}
	for name, c := range map[string]struct {
		members []ops.MemberPushed
		want    int
	}{
		"every one refused":  {[]ops.MemberPushed{refused, refused}, 1},
		"one refused of two": {[]ops.MemberPushed{ok, refused}, 1},
		"pushed and nothing": {[]ops.MemberPushed{ok, nothing}, 0},
	} {
		p := &Pushed{SessionPushed: ops.SessionPushed{Unit: "u", Members: c.members}}
		if got := p.ExitCode(); got != c.want {
			t.Errorf("%s: exit %d, want %d", name, got, c.want)
		}
	}
	if pushed().ExitCode() != 1 {
		t.Fatal("the table with a refused row exits 0")
	}
}

// The help says where work on the default branch goes, what no OWNER/REPO or PROJECT does and the exit code; --title is -m's second name.
func TestPushHelpAndTitle(t *testing.T) {
	code, out := run(t, "", "push", "-h")
	for _, want := range []string{"pushes each repository", "abox/fix-the-login-page", "the default branch goes back to the remote's",
		"With no argument, abox pushes the one whose folder you are in, or the only one, or asks.", "If a repository fails the access check, none is", "exits 1", "--title", "for each pushed repository"} {
		if code != 0 || !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("help has no %q: %d\n%s", want, code, out)
		}
	}
	if strings.Contains(out, "member") {
		t.Errorf("help says member:\n%s", out)
	}
	two := `{"schema_version": 4, "repos": [{"slug": "acme/web"}, {"slug": "acme/api"}]}` + "\n"
	if code, out := run(t, two, "push", "--title", "Fix it"); code != 2 || !strings.Contains(out, "abox push needs a repository or a project, because the box has several: acme/web, acme/api. Run abox push NAME.") {
		t.Fatalf("--title: %d %q", code, out)
	}
}
