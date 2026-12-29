package pushcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
)

// On the box, abox push is root's and the person's account's; every other account (the agents' too) is refused with one
// sentence that names who may run it. The account is the process's uid: $USER set to the person's name by another
// account is refused too.
func TestPushRefusesEveryOtherAccount(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	prev := uidOf
	t.Cleanup(func() { uidOf = prev })
	run := func(user string, uid int) (int, string) {
		uidOf = func() int { return uid }
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "USER": user, "ABOX_DEV_USER": "abox-dev",
			"ABOX_DEV_UID_NUM": "1003", "HOME": t.TempDir()})
		h.Env.IsRoot = func() bool { return false }
		reg := cli.NewRegistry()
		Register(reg, nil)
		code := h.Run(reg, "push")
		return code, h.Out.String() + h.Err.String()
	}
	for _, c := range []struct {
		user string
		uid  int
	}{{"abox-agent", 1001}, {"tester", 1000}, {"abox-dev", 1001}, {"abox-dev", 0}} {
		if code, out := run(c.user, c.uid); code != 1 || !strings.Contains(out, "only root and the person's account abox-dev may run abox push") {
			t.Fatalf("%s (uid %d): %d %q", c.user, c.uid, code, out)
		}
	}
	// the person's uid, whatever $USER says, gets past the check (to its secret, which this box lacks)
	if code, out := run("someone", 1003); code != 1 || strings.Contains(out, "only root") || !strings.Contains(out, "has no gateway secret") {
		t.Fatalf("the person's uid: %d %q", code, out)
	}
}

// The row adds the files committed now and the draft (opened, or already open) to the link; a draft only, on a branch
// with nothing new, shows its link.
func TestTheRowNamesWhatHappened(t *testing.T) {
	p := &Pushed{SessionPushed: ops.SessionPushed{Unit: "shop", Members: []ops.MemberPushed{
		{Repo: "acme/web", Branch: "abox/x", Result: ops.PushedResult, Committed: 3, Draft: ops.DraftOpened, Link: "https://host.test/acme/web/pull/7"},
		{Repo: "acme/api", Branch: "topic", Result: ops.NothingToPush, Draft: ops.AlreadyOpen, Link: "https://host.test/acme/api/pull/2"},
		{Repo: "other/web", Branch: "abox/x", Result: ops.PushedResult, Committed: 1, Link: "https://host.test/other/web/pull/new/abox/x"},
	}}}
	var b bytes.Buffer
	p.Human(&b, nil)
	want := "REPO       BRANCH  LINK\n" +
		"acme/web   abox/x  https://host.test/acme/web/pull/7 (committed 3 files, draft opened)\n" +
		"acme/api   topic   https://host.test/acme/api/pull/2 (already open)\n" +
		"other/web  abox/x  https://host.test/other/web/pull/new/abox/x (committed 1 file)\n"
	if b.String() != want || p.ExitCode() != 0 {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// The box's `sudo abox` hints in the push's answer reach this machine in its own form.
func TestTheClientRewritesTheBoxsHints(t *testing.T) {
	e := &cli.Env{}
	e.BoxName = "box-1"
	got := clientWords(e, "nothing was pushed.\nacme/web: Forge refused the box's credential. Run sudo abox doctor to see why.")
	if got != "nothing was pushed.\nacme/web: Forge refused the box's credential. Run abox -b box-1 doctor to see why." {
		t.Fatalf("%q", got)
	}
}

// The unit is the working directory's, never a stale $PWD's: a program started without a shell may pass down the $PWD
// of another session folder.
func TestPushTakesTheWorkingDirectoryNotAStalePWD(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, box.GatewayCredentialsFile), box.GatewayStoreWith(nil, "abox-dev", []byte("s3cret-gw")), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	prevUID, prevWd := uidOf, getwd
	t.Cleanup(func() { uidOf, getwd = prevUID, prevWd })
	uidOf = func() int { return 1003 }
	getwd = func() (string, error) { return elsewhere, nil }
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "USER": "abox-dev", "ABOX_DEV_USER": "abox-dev",
		"ABOX_DEV_UID_NUM": "1003", "ABOX_DEV_HOME": home, "HOME": home, "PWD": filepath.Join(home, "work", "acme__web")})
	h.Env.IsRoot = func() bool { return false }
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, "push", "-m", "a title")
	if out := h.Out.String() + h.Err.String(); code != 1 || !strings.Contains(out, elsewhere+" is not in a session folder") {
		t.Fatalf("%d %q", code, out)
	}
}
