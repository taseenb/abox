package pushcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
)

func pushed() *Pushed {
	return &Pushed{SessionPushed: ops.SessionPushed{Unit: "shop", Members: []ops.MemberPushed{
		{Repo: "acme/web", Branch: "abox/fix-the-login-page", Result: ops.PushedResult, Link: "https://host.test/acme/web/pull/7"},
		{Repo: "acme/api", Branch: "main", Result: ops.NothingToPush},
		{Repo: "other/web", Branch: "topic", Result: ops.RefusedResult, Lines: []string{"! [remote rejected] topic -> topic (refused)"}},
		{Repo: "other/cli", Result: ops.NotPrepared},
	}}}
}

// One row per member: its repository, its branch and its link, or what happened instead; a refused push's git lines.
func TestPushPrintsARowPerMember(t *testing.T) {
	var b bytes.Buffer
	pushed().Human(&b, nil)
	want := "REPO       BRANCH                   LINK\n" +
		"acme/web   abox/fix-the-login-page  https://host.test/acme/web/pull/7\n" +
		"acme/api   main                     nothing to push\n" +
		"other/web  topic                    refused\n" +
		"other/cli  -                        not prepared\n" +
		"other/web: ! [remote rejected] topic -> topic (refused)\n"
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// --json is the operation's answer.
func TestPushJSONIsTheAnswer(t *testing.T) {
	data, err := json.Marshal(pushed())
	if err != nil {
		t.Fatal(err)
	}
	var got ops.SessionPushed
	if json.Unmarshal(data, &got) != nil || got.Unit != "shop" || len(got.Members) != 4 || got.Members[0].Link != "https://host.test/acme/web/pull/7" ||
		!strings.Contains(string(data), `"result":"nothing to push"`) {
		t.Fatalf("%s", data)
	}
}

func run(t *testing.T, config string, args ...string) (int, string) {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	if config != "" {
		if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.IsRoot = func() bool { return true }
	h.Runner.On("systemctl").Exits(1)
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, args...)
	return code, h.Out.String() + h.Err.String()
}

func TestPushIsShownAndRefusesPlainly(t *testing.T) {
	if pushCommand(nil).Spec.Hidden {
		t.Fatal("abox push is hidden")
	}
	if code, out := run(t, "", "help", "all"); code != 0 || !strings.Contains(out, "push [OWNER/REPO|PROJECT]") {
		t.Fatalf("help: %d %q", code, out)
	}
	if code, out := run(t, "", "push", "a/b", "c/d"); code != 2 || !strings.Contains(out, "push takes one repository or one project") {
		t.Fatalf("two units: %d %q", code, out)
	}
	two := `{"schema_version": 4, "repos": [{"slug": "acme/web"}, {"slug": "acme/api"}]}` + "\n"
	if code, out := run(t, two, "push"); code != 2 || !strings.Contains(out, "abox push needs a repository or a project, because the box has several: acme/web, acme/api. Run abox push NAME.") {
		t.Fatalf("no unit among two: %d %q", code, out)
	}
	one := `{"schema_version": 4, "repos": [{"slug": "acme/web"}]}` + "\n"
	if code, out := run(t, one, "push"); code != 1 || !strings.Contains(out, "the box has no person's account yet. Run sudo abox upgrade to make it") {
		t.Fatalf("no account: %d %q", code, out)
	}
}

// abox push with no target: on a terminal, the picker (projects, then lone repositories); without one, the sentence
// naming them; a project whose members are the box's only repositories is the one pushed.
func TestPushWithNoTargetAsks(t *testing.T) {
	shop := `{"schema_version": 4, "repos": [{"slug": "acme/web"}, {"slug": "acme/api"}, {"slug": "solo/tool"}],` +
		` "projects": [{"name": "shop", "repos": ["acme/web", "acme/api"]}]}` + "\n"
	if code, out := run(t, shop, "push"); code != 2 ||
		!strings.Contains(out, "abox push needs a repository or a project, because the box has several: shop, solo/tool. Run abox push NAME.") {
		t.Fatalf("no terminal: %d %q", code, out)
	}
	only := `{"schema_version": 4, "repos": [{"slug": "acme/web"}, {"slug": "acme/api"}],` +
		` "projects": [{"name": "shop", "repos": ["acme/web", "acme/api"]}]}` + "\n"
	if code, out := run(t, only, "push"); code != 1 || !strings.Contains(out, "the box has no person's account yet") {
		t.Fatalf("one project: %d %q", code, out)
	}
	root := clitest.MakeBox(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(shop), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Env.IsRoot = func() bool { return true }
	h.Env.InTTY, h.Env.ErrTTY, h.Env.In, h.Env.TermErr = true, true, strings.NewReader("tool\r"), &h.Err
	h.Runner.On("systemctl").Exits(1)
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, "push", "-m", "Fix it")
	out := ansi.Strip(h.Out.String() + h.Err.String())
	if code != 1 || !strings.Contains(out, "Which project or repository to push?  solo/tool") ||
		!strings.Contains(out, "the box has no person's account yet") {
		t.Fatalf("the picker: %d %q", code, out)
	}
}

// The folders moved before the push are said first, one line each.
func TestPushSaysTheFoldersMovedFirst(t *testing.T) {
	p := &Pushed{SessionPushed: ops.SessionPushed{Unit: "shop", Moved: []string{"moved ~/work/acme__web to ~/work/project.shop/web"},
		Members: []ops.MemberPushed{{Repo: "acme/web", Branch: "main", Result: ops.NothingToPush}}}}
	var b bytes.Buffer
	p.Human(&b, nil)
	if !strings.HasPrefix(b.String(), "moved ~/work/acme__web to ~/work/project.shop/web\nREPO ") {
		t.Fatalf("got\n%s", b.String())
	}
}
