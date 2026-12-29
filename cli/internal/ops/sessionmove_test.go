package ops

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// sessions: the world's rig with a session open or not (asked counts the questions), and every command it runs as the
// person recorded ("DIR: ARGS").
func (w *sessionWorld) sessions(open bool) (calls *[]string, asked *int) {
	calls, asked = &[]string{}, new(int)
	prev := sessionRigOf
	sessionRigOf = func(ctx context.Context, d Deps) (sessionRig, error) {
		rig, err := prev(ctx, d)
		inner := rig.Run
		rig.Run = func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
			*calls = append(*calls, dir+": "+strings.Join(args, " "))
			return inner(ctx, dir, stdin, args...)
		}
		rig.Active = func(context.Context) (bool, error) { *asked++; return open, nil }
		return rig, err
	}
	return calls, asked
}

// clone: slug's clone through the world's gateway at dir (under the work folder), with a file not committed.
func (w *sessionWorld) clone(t *testing.T, slug, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(w.work, dir)), 0o750); err != nil {
		t.Fatal(err)
	}
	w.in(t, w.work, "clone", "-q", "file://"+filepath.Join(w.origins, slug+".git"), dir)
	writeFile(t, filepath.Join(w.work, dir, "draft.txt"), "not committed\n")
}

func prepareAs(t *testing.T, w *sessionWorld, unit, verb string) *SessionPrepared {
	t.Helper()
	res, err := sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: unit, Verb: verb})
	if err != nil {
		t.Fatalf("prepare %s: %v", unit, err)
	}
	return res
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// A member's folder at its old place (work/OWNER__REPO) moves into its project's folder, its work kept, with no git
// write there; the member named is where the harness starts.
func TestAMembersOldFolderMovesIntoItsProject(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "acme__web")
	calls, asked := w.sessions(false)
	res := prepareAs(t, w, "acme/web", "opencode")
	shop := filepath.Join(w.work, "project.shop")
	if res.Unit != "shop" || res.Folder != shop || res.Start != shop+"/acme__web" || len(res.Notes) != 0 ||
		!slices.Equal(res.Moved, []string{"moved ~/work/acme__web to ~/work/project.shop/acme__web"}) || *asked != 1 {
		t.Fatalf("the move: %+v (asked %d)", res, *asked)
	}
	if exists(filepath.Join(w.work, "acme__web")) || !exists(filepath.Join(shop, "acme__web", "draft.txt")) {
		t.Fatal("the folder was not moved with its work")
	}
	for _, c := range *calls {
		dir, args, _ := strings.Cut(c, ": ")
		if strings.HasPrefix(args, "git ") && strings.Contains(dir, "acme__web") && args != "git remote get-url origin" {
			t.Errorf("a git command in the moved folder: %s", c)
		}
	}
	if again := prepareAs(t, w, "acme/web", "opencode"); len(again.Moved) != 0 || len(again.Notes) != 0 {
		t.Fatalf("a second prepare: %+v", again)
	}
}

// A session open: nothing moves, the sentence says why and what to run, and the member is not cloned anew.
func TestAnOpenSessionKeepsTheOldFolder(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "acme__web")
	w.sessions(true)
	res := prepareAs(t, w, "acme/web", "opencode")
	shop := filepath.Join(w.work, "project.shop")
	want := "Your work in acme/web is still in ~/work/acme__web, because a session is open there. Close it, then run abox opencode acme/web again."
	if len(res.Moved) != 0 || !slices.Equal(res.Notes, []string{want}) || res.Start != shop {
		t.Fatalf("an open session: %+v", res)
	}
	if exists(filepath.Join(shop, "acme__web")) || !exists(filepath.Join(w.work, "acme__web", "draft.txt")) {
		t.Fatal("the member was cloned anew, or its old folder moved")
	}
	if !exists(filepath.Join(shop, "other__web", ".git")) {
		t.Fatal("the other member was not cloned")
	}
}

// Both folders there: nothing moves, the old one is said, and no session is asked about.
func TestBothFoldersThereMovesNothing(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	w.clone(t, "acme/web", "acme__web")
	_, asked := w.sessions(false)
	res := prepareAs(t, w, "shop", "claude")
	if len(res.Moved) != 0 || *asked != 0 || !slices.Equal(res.Notes, []string{"Your earlier work in acme/web is in ~/work/acme__web."}) {
		t.Fatalf("both there: %+v (asked %d)", res, *asked)
	}
}

// A renamed project's folder moves to its name now (the renames file leads there); a session open keeps it, and the
// session opens in it.
func TestARenamedProjectsFolderMoves(t *testing.T) {
	for _, open := range []bool{false, true} {
		w := newSessionWorld(t)
		writeFile(t, box.ProjectRenamesFile(w.d.P), `{"renames": [{"from": "old", "to": "store", "at": "x"}, {"from": "store", "to": "shop", "at": "y"}]}`+"\n")
		w.clone(t, "acme/web", "project.old/acme__web")
		w.sessions(open)
		res := prepareAs(t, w, "shop", "push")
		shop, old := filepath.Join(w.work, "project.shop"), filepath.Join(w.work, "project.old")
		if !open {
			if !slices.Equal(res.Moved, []string{"moved ~/work/project.old to ~/work/project.shop"}) || exists(old) ||
				!exists(filepath.Join(shop, "acme__web", "draft.txt")) || !exists(filepath.Join(shop, "other__web", ".git")) {
				t.Fatalf("the rename's move: %+v", res)
			}
			continue
		}
		want := "Your work in shop is still in ~/work/project.old, because a session is open there. Close it, then run abox push shop again."
		if len(res.Moved) != 0 || !slices.Equal(res.Notes, []string{want}) || res.Folder != old || exists(shop) {
			t.Fatalf("the rename's move with a session open: %+v", res)
		}
	}
}

// an old name configured again is never followed (the runner's renamedTo): its folder is that
// project's, left alone, and the renamed project's members are cloned at its own folder.
func TestAnOldNameConfiguredAgainKeepsItsFolder(t *testing.T) {
	w := newSessionWorld(t)
	writeFile(t, w.d.P.ConfigDeployed, `{"schema_version": 4, "repos": [{"slug": "acme/web", "base": "main"}, {"slug": "acme/api", "base": "main"},
  {"slug": "other/web", "base": "main"}], "projects": [{"name": "shop", "repos": ["acme/web", "other/web"]}, {"name": "lab", "repos": ["acme/api"]}]}`+"\n")
	writeFile(t, box.ProjectRenamesFile(w.d.P), `{"renames": [{"from": "lab", "to": "shop", "at": "x"}]}`+"\n")
	w.clone(t, "acme/api", "project.lab/api")
	_, asked := w.sessions(false)
	res := prepareAs(t, w, "shop", "opencode")
	lab, shop := filepath.Join(w.work, "project.lab"), filepath.Join(w.work, "project.shop")
	if len(res.Moved) != 0 || res.Folder != shop || *asked != 0 {
		t.Fatalf("the configured old name was followed: %+v (asked %d)", res, *asked)
	}
	if !exists(filepath.Join(lab, "api", "draft.txt")) || !exists(filepath.Join(shop, "acme__web", ".git")) || exists(filepath.Join(shop, "api")) {
		t.Fatal("lab's folder moved, or shop's members were not cloned at its own folder")
	}
}

// a push of a renamed project moves project.OLD first and pushes from project.NEW; with a
// session open it is refused in the prepare's words, and nothing is moved, committed or pushed.
func TestAPushOfARenamedProjectMovesItsFolderFirst(t *testing.T) {
	for _, open := range []bool{true, false} {
		w := newSessionWorld(t)
		writeFile(t, box.ProjectRenamesFile(w.d.P), `{"renames": [{"from": "old", "to": "shop", "at": "x"}]}`+"\n")
		w.clone(t, "acme/web", "project.old/acme__web")
		calls, _ := w.sessions(open)
		shop, old := filepath.Join(w.work, "project.shop"), filepath.Join(w.work, "project.old")
		if open {
			_, err := sessionPush(context.Background(), w.d, SessionPushArgs{Unit: "shop", Title: "Draft"})
			want := "Your work in shop is still in ~/work/project.old, because a session is open there. Close it, then run abox push shop again."
			if err == nil || err.Error() != want {
				t.Fatalf("an open session: %v", err)
			}
			for _, c := range *calls {
				if strings.Contains(c, "git push") || strings.Contains(c, "git commit") || strings.Contains(c, " clone ") {
					t.Errorf("a refused push ran %s", c)
				}
			}
			if exists(shop) || !exists(filepath.Join(old, "acme__web", "draft.txt")) {
				t.Fatal("the old folder moved")
			}
			continue
		}
		res := w.push(t, SessionPushArgs{Unit: "shop", Title: "Draft"})
		web := filepath.Join(shop, "acme__web")
		if !slices.Equal(res.Moved, []string{"moved ~/work/project.old to ~/work/project.shop"}) || len(res.Notes) != 0 {
			t.Fatalf("the push's move: %+v", res)
		}
		pushed := slices.ContainsFunc(res.Members, func(m MemberPushed) bool { return m.Path == web && m.Result == PushedResult })
		if !pushed || exists(old) {
			t.Fatalf("the push after the move: %+v", res)
		}
	}
}

// A removed member's folder (the repository lone now) is kept, and said once: when its new place is cloned.
func TestARemovedMembersFolderIsSaidOnce(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/api", "project.shop/api")
	w.sessions(false)
	res := prepareAs(t, w, "acme/api", "opencode")
	if !res.Folders[0].Made || !slices.Equal(res.Notes, []string{"Your earlier work in acme/api is in ~/work/project.shop/api."}) {
		t.Fatalf("a removed member: %+v", res)
	}
	if !exists(filepath.Join(w.work, "project.shop/api/draft.txt")) {
		t.Fatal("the earlier folder was not kept")
	}
	if again := prepareAs(t, w, "acme/api", "opencode"); len(again.Notes) != 0 {
		t.Fatalf("said twice: %+v", again)
	}
}

func TestRenamedFrom(t *testing.T) {
	t.Parallel()
	r := []ProjectRename{{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "x", To: "c"}, {From: "c", To: "d"}}
	if got := renamedFrom(r, "d"); !slices.Equal(got, []string{"c", "x", "b", "a"}) {
		t.Fatalf("to d: %q", got)
	}
	if got := renamedFrom(r, "b"); len(got) != 0 {
		t.Fatalf("b was renamed away: %q", got)
	}
}

// A member named to push is that member only, in its project's folder.
func TestAMemberPushesAlone(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	res := w.push(t, SessionPushArgs{Unit: "other/web"})
	if res.Unit != "shop" || len(res.Members) != 1 || res.Members[0].Repo != "other/web" ||
		res.Members[0].Path != filepath.Join(w.work, "project.shop/other__web") {
		t.Fatalf("a member's push: %+v", res)
	}
}

// The box asks systemd, as root, for the person's active session units.
func TestTheBoxAsksForAnOpenSession(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	for _, tc := range []struct {
		out  string
		code int
		open bool
		err  bool
	}{{"", 0, false, false}, {"abox-dev-session-opencode-1a2b.service loaded active running x\n", 0, true, false}, {"", 1, true, true}} {
		r := &systest.FakeRunner{}
		d.S.Runner = r
		r.On("systemctl").Responds(func(c sys.Cmd) sys.Result {
			if strings.Join(c.Args, " ") != "list-units --plain --no-legend --state=active abox-dev-session-*" {
				return sys.Result{ExitCode: 9}
			}
			return sys.Result{Stdout: []byte(tc.out), ExitCode: tc.code}
		})
		open, err := boxSessionOpen(d)(context.Background())
		if open != tc.open || (err != nil) != tc.err {
			t.Errorf("%q %d: open %v, err %v", tc.out, tc.code, open, err)
		}
	}
}

// A push moves a member's old folder into its project's first, as the prepare does (no clone), and pushes it there;
// with a session open nothing moves and nothing is pushed, in the prepare's words.
func TestAPushMovesAMembersOldFolderFirst(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "acme__web")
	calls, _ := w.sessions(true)
	_, err := sessionPush(context.Background(), w.d, SessionPushArgs{Unit: "shop", Title: "Draft"})
	want := "Your work in acme/web is still in ~/work/acme__web, because a session is open there. Close it, then run abox push shop again."
	if err == nil || err.Error() != want {
		t.Fatalf("an open session: %v", err)
	}
	for _, c := range *calls {
		if strings.Contains(c, "git push") || strings.Contains(c, "git commit") || strings.Contains(c, " clone ") {
			t.Errorf("a refused push ran %s", c)
		}
	}
	if !exists(filepath.Join(w.work, "acme__web", "draft.txt")) {
		t.Fatal("the old folder moved")
	}
	w.sessions(false)
	res := w.push(t, SessionPushArgs{Unit: "acme/web", Title: "Draft"})
	moved := filepath.Join(w.work, "project.shop", "acme__web")
	if !slices.Equal(res.Moved, []string{"moved ~/work/acme__web to ~/work/project.shop/acme__web"}) || len(res.Notes) != 0 ||
		len(res.Members) != 1 || res.Members[0].Path != moved || res.Members[0].Result != PushedResult {
		t.Fatalf("the push after the move: %+v", res)
	}
	if exists(filepath.Join(w.work, "acme__web")) || exists(filepath.Join(w.work, "project.shop", "other__web")) {
		t.Fatal("the old folder stayed, or another member was cloned")
	}
}

// The person's own push: a member's slug is its folder in its project's, and a member's folder pushes that member
// only; the project's folder pushes the project.
func TestAPersonsPushFindsAMembersFolder(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	rig := personRig(PersonPush{FS: sys.OSFS{}, Runner: sys.OSRunner{}, Work: w.work})
	shop := filepath.Join(w.work, "project.shop")
	for _, c := range []struct{ dir, name, want string }{
		{w.work, "other/web", "shop: other/web in other__web"},
		{filepath.Join(shop, "acme__web"), "", "shop: acme/web in acme__web"},
		{filepath.Join(shop, "scratch"), "", "shop: acme/web in acme__web, other/web in other__web"},
		{shop, "", "shop: acme/web in acme__web, other/web in other__web"},
		{w.work, "shop", "shop: acme/web in acme__web, other/web in other__web"},
	} {
		u, err := rig.unitHere(context.Background(), sys.OSFS{}, c.dir, c.name)
		var members []string
		for _, m := range u.Members {
			members = append(members, m.Repo.Slug+" in "+m.Folder)
		}
		if got := u.Name + ": " + strings.Join(members, ", "); err != nil || got != c.want {
			t.Errorf("%s %q: %s %v", c.dir, c.name, got, err)
		}
	}
}

// One working copy: a member's clone left in a project's folder no configured member holds (its folder
// renamed when a second member of the same name joined) moves to the member's folder, its work kept; while a session
// is open it stays, said, and the member is not cloned anew.
func TestAMembersCloneInAProjectsFolderMoves(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "project.shop/web")
	w.sessions(true)
	res := prepareAs(t, w, "shop", "opencode")
	want := "Your work in acme/web is still in ~/work/project.shop/web, because a session is open there. Close it, then run abox opencode shop again."
	if len(res.Moved) != 0 || !slices.Equal(res.Notes, []string{want}) || exists(filepath.Join(w.work, "project.shop/acme__web")) {
		t.Fatalf("an open session: %+v", res)
	}
	w.sessions(false)
	res = prepareAs(t, w, "shop", "opencode")
	if !slices.Equal(res.Moved, []string{"moved ~/work/project.shop/web to ~/work/project.shop/acme__web"}) || len(res.Notes) != 0 ||
		!exists(filepath.Join(w.work, "project.shop/acme__web/draft.txt")) || exists(filepath.Join(w.work, "project.shop/web")) {
		t.Fatalf("the move: %+v", res)
	}
}

// A push moves such a clone first too; when the member's folder is there as well, the push names the other copy at
// every push (the prepare says it once, at the clone anew).
func TestAPushNamesAMembersOtherCopy(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "project.docs/web")
	w.sessions(false)
	res := w.push(t, SessionPushArgs{Unit: "acme/web", Title: "Draft"})
	if !slices.Equal(res.Moved, []string{"moved ~/work/project.docs/web to ~/work/project.shop/acme__web"}) ||
		len(res.Members) != 1 || res.Members[0].Result != PushedResult {
		t.Fatalf("the push's move: %+v", res)
	}
	w.clone(t, "acme/web", "project.docs/web")
	writeFile(t, filepath.Join(w.work, "project.shop/acme__web/more.txt"), "more\n")
	note := "Your earlier work in acme/web is in ~/work/project.docs/web."
	for range 2 {
		writeFile(t, filepath.Join(w.work, "project.shop/acme__web/more.txt"), "more "+time.Now().String()+"\n")
		res = w.push(t, SessionPushArgs{Unit: "acme/web", Title: "Draft"})
		if len(res.Moved) != 0 || !slices.Equal(res.Notes, []string{note}) {
			t.Fatalf("the push with two copies: %+v", res)
		}
	}
	if again := prepareAs(t, w, "shop", "opencode"); len(again.Notes) != 0 {
		t.Fatalf("an open said the other copy: %+v", again)
	}
}
