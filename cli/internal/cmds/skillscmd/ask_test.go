package skillscmd

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/skills"
)

// Each case draws one program (a choice or a form): a test's keys are read at once, so a second program would find
// none left (a terminal gives each its own).

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

type world struct {
	t    *testing.T
	root string
	home string
	h    *clitest.Harness
	reg  *cli.Registry
}

// newWorld: a box (run as root: ABOX_TEST) whose admin is tester, with the agents' home its store needs.
func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	w := &world{t: t, root: root, home: filepath.Join(root, "home", "tester")}
	w.h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "SUDO_USER": "tester", "HOME": w.home})
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + w.home + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	w.h.Runner.On("getent").Exits(2)
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{box.AgentAccountOf(p, w.h.Env.Getenv, nil).Home, w.home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.reg = cli.NewRegistry()
	Register(w.reg, nil)
	return w
}

func (w *world) run(keys string, args ...string) (int, string, string) {
	w.h.Out.Reset()
	w.h.Err.Reset()
	w.h.Env.In = strings.NewReader(keys)
	code := w.h.Run(w.reg, args...)
	return code, w.h.Out.String(), w.h.Err.String()
}

// term runs args with keys typed on a terminal (standard input and error a terminal's).
func (w *world) term(keys string, args ...string) (int, string, string) {
	w.h.Env.InTTY, w.h.Env.ErrTTY = true, true
	defer func() { w.h.Env.InTTY, w.h.Env.ErrTTY = false, false }()
	return w.run(keys, args...)
}

// skill writes skill name's folder under dir: its SKILL.md and a note.
func (w *world) skill(dir, name string) string {
	w.t.Helper()
	folder := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Join(folder, "refs"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	for file, text := range map[string]string{
		"SKILL.md":      "---\nname: " + name + "\ndescription: The " + name + " checklist.\n---\n\n# " + name + "\n",
		"refs/notes.md": "notes\n",
	} {
		if err := os.WriteFile(filepath.Join(folder, file), []byte(text), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	return folder
}

// stored: the box's skills, name=owner.
func (w *world) stored() string {
	w.t.Helper()
	st, err := local{e: w.h.Env}.state(context.Background(), false)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, r := range st.Skills {
		out = append(out, r.Name+"="+r.Owner)
	}
	return strings.Join(out, " ")
}

// add is quiet: a step reads the skills, one writes them; each skill's files are the details.
func TestAddIsQuiet(t *testing.T) {
	w := newWorld(t)
	mine := filepath.Join(t.TempDir(), "mine")
	w.skill(mine, "plan")
	w.skill(mine, "review")
	code, out, errOut := w.run("", "skills", "add", mine)
	if code != 0 || out != "✓ Read plan, review from "+mine+"\n✓ Added plan, review to this box\n" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if w.stored() != "plan=admin review=admin" {
		t.Errorf("the store: %s", w.stored())
	}
	code, out, _ = w.run("", "skills", "add", filepath.Join(mine, "review"), "-v")
	if code != 0 || !strings.Contains(out, "   review: 2 files from "+filepath.Join(mine, "review")+"\n") ||
		!strings.Contains(out, "the replaced copies are backed up in ") {
		t.Fatalf("-v: exit %d: %q", code, out)
	}
	// an extension's skill of the same name: refused after the read, its details printed
	if err := os.WriteFile(skills.ManifestFile(w.paths()), []byte(`{"v":1,"skills":{"plan":{"owner":"ext:docker","source":"docker","files":{}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = w.run("", "skills", "add", filepath.Join(mine, "plan"))
	if code != 1 || !strings.Contains(errOut, "abox: skill plan belongs to extension docker on local") ||
		!strings.Contains(errOut, "Details:\n   plan: 2 files from ") {
		t.Fatalf("refused: exit %d: %q %q", code, out, errOut)
	}
}

func (w *world) paths() box.Paths {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

// add without a path asks for it on a terminal.
func TestAddAsksForThePath(t *testing.T) {
	w := newWorld(t)
	mine := filepath.Join(t.TempDir(), "mine")
	w.skill(mine, "review")
	code, out, errOut := w.term(mine+"\r", "skills", "add")
	if code != 0 || !strings.HasPrefix(out, "✓ Read review from "+mine) || w.stored() != "review=admin" ||
		!strings.Contains(screen(errOut), "Add skills to this box\n  Path or git URL  "+mine[:20]) {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
}

// remove without a name offers the admin's skills, never an extension's.
func TestRemoveAsksForOneOfTheAdminsSkills(t *testing.T) {
	w := newWorld(t)
	mine := filepath.Join(t.TempDir(), "mine")
	w.skill(mine, "plan")
	w.skill(mine, "review")
	if code, out, errOut := w.run("", "skills", "add", mine); code != 0 {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	// plan becomes an extension's: review is the only choice
	if err := os.WriteFile(skills.ManifestFile(w.paths()), []byte(`{"v":1,"skills":{"plan":{"owner":"ext:docker","source":"docker","files":{}},`+
		`"review":{"owner":"admin","source":"x","files":{}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.term("\r", "skills", "remove")
	if code != 0 || !strings.HasPrefix(out, "✓ Removed review from this box") || !strings.Contains(out, "a backup of it is in ") ||
		!strings.Contains(screen(errOut), "Which skill?  review") || w.stored() != "plan=ext:docker" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if code, out, errOut := w.term("\r", "skills", "remove"); code != 2 || !strings.Contains(errOut, "abox: no skill to choose from") {
		t.Fatalf("none left: exit %d: %q %q", code, out, errOut)
	}
}

// Without a terminal a verb missing its word says its usage error, as it always did.
func TestWithoutATerminalAVerbKeepsItsUsageError(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"skills", "add"}, "skills add takes one PATH or GIT-URL[#SUBDIR]"},
		{[]string{"skills", "remove"}, "skills remove takes one skill's NAME"},
	} {
		code, out, errOut := w.run("", c.args...)
		if code != 2 || !strings.Contains(errOut, "abox: "+c.want+"\nusage: ") || out != "" {
			t.Errorf("%v: exit %d %q %q", c.args, code, out, errOut)
		}
	}
}

// sync is quiet: with --yes what moves is the details; the box's change is one step, then the summary.
func TestSyncIsQuiet(t *testing.T) {
	w := newWorld(t)
	mine := filepath.Join(w.home, ".abox", "skills")
	w.skill(mine, "review")
	code, out, errOut := w.run("", "skills", "sync", "--yes")
	if code != 0 || out != "✓ Sent review to this box\nskills: sent 2 files to this box and brought 0 to "+mine+"\n" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if err := os.WriteFile(filepath.Join(mine, "review", "refs", "notes.md"), []byte("more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = w.run("", "skills", "sync", "--yes", "-v")
	if code != 0 || !strings.Contains(out, "  -> local  review/refs/notes.md\n") || !strings.Contains(out, "✓ Sent review to this box") {
		t.Fatalf("-v: exit %d: %q", code, out)
	}
}

// list: aligned columns, the source last and its commit short; the owner as the store records it.
func TestListAlignsItsColumns(t *testing.T) {
	commit := strings.Repeat("0123456789", 4)
	l := &List{Dir: "/store", Skills: []Row{
		{Name: "lint", Owner: "admin", Source: "https://git.example.com/acme/skills#pack@" + commit, Sync: "in sync"},
		{Name: "compose", Owner: "ext:docker", Source: "docker", Sync: "owned"},
	}}
	var b strings.Builder
	l.Human(&b, &render.Renderer{})
	want := "NAME     OWNER       SYNC     SOURCE\n" +
		"lint     admin       in sync  https://git.example.com/acme/skills#pack@012345678901\n" +
		"compose  ext:docker  owned    docker\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	l.Human(&b, &render.Renderer{Width: 60})
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		if len([]rune(line)) > 60 {
			t.Errorf("wider than 60: %q", line)
		}
	}
}
