package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sessionWorld: a deployed configuration (acme/web, acme/api, other/web; the project shop of acme/web and other/web,
// both short-named web), a bare repository per slug standing in for the gateway (file://, its default branch main),
// and a rig running git as the test's own user; drafts recorded.
type sessionWorld struct {
	d       Deps
	work    string
	origins string
	drafts  []string
	bodies  []string
	// denied: a slug's access reason (none: it can be pushed); asked: the access reads, "SLUG change?"
	denied map[string]string
	asked  []string
	// unread: a slug whose access read fails
	unread map[string]bool
	// global: the person's global git config (the identity session.prefs sets)
	global string
}

func newSessionWorld(t *testing.T) *sessionWorld {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed: the session operations' tests need it")
	}
	d, root := world(t)
	w := &sessionWorld{d: d, work: filepath.Join(root, "home/abox-dev/work"), origins: filepath.Join(root, "origins")}
	writeFile(t, d.P.ConfigDeployed, `{"schema_version": 4, "repos": [{"slug": "acme/web", "base": "main"}, {"slug": "acme/api", "base": "main"},
  {"slug": "other/web", "base": "main"}], "projects": [{"name": "shop", "repos": ["acme/web", "other/web"]}]}`+"\n")
	if err := os.MkdirAll(w.work, 0o750); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	w.global = filepath.Join(home, ".gitconfig")
	writeFile(t, w.global, "[user]\n\tname = Ada\n\temail = ada@example.test\n")
	env := append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+w.global, "GIT_TERMINAL_PROMPT=0")
	run := func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
		c := exec.CommandContext(ctx, args[0], args[1:]...)
		c.Dir, c.Env = dir, env
		if stdin != nil {
			c.Stdin = bytes.NewReader(stdin)
		}
		var out, errOut bytes.Buffer
		c.Stdout, c.Stderr = &out, &errOut
		err := c.Run()
		return out.String(), errOut.String(), err
	}
	for _, slug := range []string{"acme/web", "acme/api", "other/web"} {
		bare := filepath.Join(w.origins, slug+".git")
		seed := filepath.Join(root, "seed", slug)
		w.git(t, run, root, "init", "-q", "--bare", "-b", "main", bare)
		w.git(t, run, root, "init", "-q", "-b", "main", seed)
		writeFile(t, filepath.Join(seed, "README"), slug+"\n")
		w.git(t, run, seed, "add", "-A")
		w.git(t, run, seed, "-c", "user.name=Seed", "-c", "user.email=seed@example.test", "commit", "-q", "-m", "seed")
		w.git(t, run, seed, "push", "-q", bare, "main")
	}
	prev := sessionRigOf
	t.Cleanup(func() { sessionRigOf = prev })
	sessionRigOf = func(context.Context, Deps) (sessionRig, error) {
		return sessionRig{Work: w.work, Remote: func(slug string) string { return "file://" + filepath.Join(w.origins, slug+".git") }, Run: run,
			Draft: func(_ context.Context, slug, head, title, body string) (string, bool, error) {
				existing := slices.ContainsFunc(w.drafts, func(d string) bool { return strings.HasPrefix(d, slug+" "+head+" ") })
				w.drafts, w.bodies = append(w.drafts, slug+" "+head+" "+title), append(w.bodies, body)
				return "https://host.test/" + slug + "/pull/1", existing, nil
			},
			Access: func(_ context.Context, slug string, change bool) (string, bool) {
				w.asked = append(w.asked, fmt.Sprint(slug, " ", change))
				if w.unread[slug] {
					return "Forge could not tell whether the box can push to " + slug + ". Run abox push again in a minute.", false
				}
				return w.denied[slug], true
			},
			Title: func() string { return "Forge" }}, nil
	}
	return w
}

func (w *sessionWorld) git(t *testing.T, run func(context.Context, string, []byte, ...string) (string, string, error), dir string, args ...string) string {
	t.Helper()
	out, errOut, err := run(context.Background(), dir, nil, append([]string{"git"}, args...)...)
	if err != nil {
		t.Fatalf("git %v in %s: %v: %s", args, dir, err, errOut)
	}
	return strings.TrimSpace(out)
}

func (w *sessionWorld) in(t *testing.T, dir string, args ...string) string {
	t.Helper()
	rig, _ := sessionRigOf(context.Background(), w.d)
	return w.git(t, rig.Run, dir, args...)
}

func (w *sessionWorld) prepare(t *testing.T, unit string) *SessionPrepared {
	t.Helper()
	res, err := sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: unit})
	if err != nil {
		t.Fatalf("prepare %s: %v", unit, err)
	}
	return res
}

func TestSessionPrepareARepositoryAndAProject(t *testing.T) {
	w := newSessionWorld(t)
	res := w.prepare(t, "ACME/api")
	web := filepath.Join(w.work, "acme__api") // the lone repository
	if res.Unit != "acme/api" || res.Folder != web || len(res.Folders) != 1 || !res.Folders[0].Made || res.Folders[0].Repo != "acme/api" {
		t.Fatalf("repository: %+v", res)
	}
	for key, want := range map[string]string{"credential.helper": "store", "user.name": "Ada", "user.email": "ada@example.test",
		"remote.origin.url": "file://" + filepath.Join(w.origins, "acme/api.git")} {
		if got := w.in(t, web, "config", key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	// the identity is the person's global config (session.prefs), never the clone's own
	if local, err := os.ReadFile(filepath.Join(web, ".git", "config")); err != nil || strings.Contains(string(local), "[user]") {
		t.Fatalf("the clone's own config holds an identity: %s %v", local, err)
	}
	if again := w.prepare(t, "acme/api"); again.Folders[0].Made || again.Folders[0].Note != "" {
		t.Fatalf("a second prepare changed something: %+v", again)
	}

	res = w.prepare(t, "shop")
	shop := filepath.Join(w.work, "project.shop")
	var got []string
	for _, f := range res.Folders {
		got = append(got, strings.TrimPrefix(f.Path, shop)+" "+f.Repo)
		if !f.Made {
			t.Fatalf("%s was found, not made", f.Path)
		}
	}
	if want := []string{" ", "/scratch ", "/acme__web acme/web", "/other__web other/web"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("project folders: %q, want %q", got, want)
	}
	for _, dir := range []string{shop, filepath.Join(shop, "scratch")} {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o750 {
			t.Fatalf("%s: %v %v, want 0750", dir, fi, err)
		}
	}

	w.in(t, filepath.Join(shop, "other__web"), "remote", "set-url", "origin", "https://elsewhere.test/other/web.git")
	res = w.prepare(t, "shop")
	for _, f := range res.Folders {
		if f.Made {
			t.Fatalf("a second prepare made %s", f.Path)
		}
		if note := f.Note; (f.Repo == "other/web") != (note == "its origin is not the gateway's: left as it is") {
			t.Fatalf("%s: note %q", f.Path, note)
		}
	}
	if got := w.in(t, filepath.Join(shop, "other__web"), "remote", "get-url", "origin"); got != "https://elsewhere.test/other/web.git" {
		t.Fatalf("a foreign clone's origin was changed: %s", got)
	}
}

func TestSessionPrepareRefusals(t *testing.T) {
	w := newSessionWorld(t)
	_, err := sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/nope"})
	if KindOf(err) != KindRefused || !strings.Contains(err.Error(), `"acme/nope" is neither a configured repository nor a project. Run abox repos list`) {
		t.Fatalf("unknown unit: %v", err)
	}
	sessionRigOf = boxSessionRig // no instance: no person's account
	_, err = sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/web"})
	if KindOf(err) != KindRefused || err.Error() != "the box has no person's account yet. Run sudo abox upgrade to make it" {
		t.Fatalf("no account: %v", err)
	}
}

func TestSessionPrepareNamesTheRepositoryWhoseCloneFails(t *testing.T) {
	w := newSessionWorld(t)
	if err := os.RemoveAll(filepath.Join(w.origins, "acme/api.git")); err != nil {
		t.Fatal(err)
	}
	_, err := sessionPrepare(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api"})
	if KindOf(err) != KindFailed || !strings.HasPrefix(err.Error(), "cannot clone acme/api through the gateway: ") {
		t.Fatalf("a failing clone: %v", err)
	}
}

func (w *sessionWorld) push(t *testing.T, a SessionPushArgs) *SessionPushed {
	t.Helper()
	res, err := sessionPush(context.Background(), w.d, a)
	if err != nil {
		t.Fatalf("push %+v: %v", a, err)
	}
	return res
}

func TestSessionPushFromAFeatureBranch(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "acme/api")
	web := filepath.Join(w.work, "acme__api")
	w.in(t, web, "switch", "-q", "-c", "feat")
	writeFile(t, filepath.Join(web, "a.txt"), "a\n")
	w.in(t, web, "add", "-A")
	w.in(t, web, "commit", "-q", "-m", "the feature")
	res := w.push(t, SessionPushArgs{Unit: "acme/api"})
	if len(res.Members) != 1 || res.Members[0].Result != PushedResult || res.Members[0].Branch != "feat" || res.Members[0].Link != "" {
		t.Fatalf("feature push: %+v", res)
	}
	bare := filepath.Join(w.origins, "acme/api.git")
	if w.in(t, bare, "rev-parse", "refs/heads/feat") != w.in(t, web, "rev-parse", "HEAD") {
		t.Fatal("origin's feat is not the clone's HEAD")
	}
	if again := w.push(t, SessionPushArgs{Unit: "acme/api"}); again.Members[0].Result != NothingToPush {
		t.Fatalf("a second push: %+v", again)
	}
	if len(w.drafts) != 0 {
		t.Fatalf("drafts without pr: %v", w.drafts)
	}
}

func TestSessionPushMovesTheDefaultBranchsWork(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "acme/api")
	web := filepath.Join(w.work, "acme__api")
	bare := filepath.Join(w.origins, "acme/api.git")
	main := w.in(t, bare, "rev-parse", "refs/heads/main")
	writeFile(t, filepath.Join(web, "b.txt"), "b\n")

	_, err := sessionPush(context.Background(), w.d, SessionPushArgs{Unit: "acme/api"})
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindRefused || e.Hint != TitleNeeded ||
		!strings.HasSuffix(e.Detail, ". Run abox push acme/api -m TITLE to push") {
		t.Fatalf("no title: %v", err)
	}
	if w.in(t, web, "status", "--porcelain") == "" {
		t.Fatal("a refused push committed")
	}

	res := w.push(t, SessionPushArgs{Unit: "acme/api", Title: "Fix the Login page!", PR: true})
	m := res.Members[0]
	if m.Result != PushedResult || m.Branch != "abox/fix-the-login-page" || m.Link != "https://host.test/acme/api/pull/1" {
		t.Fatalf("default branch push: %+v", m)
	}
	if w.in(t, web, "symbolic-ref", "--short", "HEAD") != "abox/fix-the-login-page" || w.in(t, web, "log", "-1", "--format=%s") != "Fix the Login page!" {
		t.Fatal("the work is not on abox/fix-the-login-page with the title")
	}
	if w.in(t, web, "rev-parse", "refs/heads/main") != main || w.in(t, bare, "rev-parse", "refs/heads/main") != main {
		t.Fatal("the local default branch is not origin's, or origin's moved")
	}
	if w.in(t, bare, "rev-parse", "refs/heads/abox/fix-the-login-page") != w.in(t, web, "rev-parse", "HEAD") {
		t.Fatal("origin has not the branch")
	}
	if strings.Join(w.drafts, ";") != "acme/api abox/fix-the-login-page Fix the Login page!" {
		t.Fatalf("drafts: %v", w.drafts)
	}
}

func TestSessionPushAProjectSkipsAMemberWithoutWork(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	web := filepath.Join(w.work, "project.shop/acme__web")
	w.in(t, web, "switch", "-q", "-c", "topic")
	res := w.push(t, SessionPushArgs{Unit: "shop", PR: true})
	if len(res.Members) != 2 || res.Members[0].Result != PushedResult || res.Members[0].Branch != "topic" ||
		res.Members[1].Result != NothingToPush || res.Members[1].Repo != "other/web" {
		t.Fatalf("project push: %+v", res)
	}
	if strings.Join(w.drafts, ";") != "acme/web topic seed" {
		t.Fatalf("one draft per pushed member: %v", w.drafts)
	}
	if err := os.RemoveAll(filepath.Join(w.work, "project.shop/other__web")); err != nil {
		t.Fatal(err)
	}
	if res := w.push(t, SessionPushArgs{Unit: "shop"}); res.Members[1].Result != NotPrepared {
		t.Fatalf("a missing member: %+v", res.Members[1])
	}
}

func TestSessionPushIsAuditedWithoutItsTitle(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "acme/web")
	writeFile(t, filepath.Join(w.work, "acme__web/c.txt"), "c\n")
	if _, err := Do(context.Background(), w.d, Must("session.push"), SessionPushArgs{Unit: "acme/web", Title: "a private title"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(AuditPath(w.d.P))
	if !strings.Contains(string(data), `"session.push"`) || !strings.Contains(string(data), `"acme/web"`) || strings.Contains(string(data), "private") {
		t.Fatalf("audit: %s", data)
	}
}

func TestTitleSlug(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"Fix the Login page!":     "fix-the-login-page",
		"  --Ünïcode & co -- ":    "n-code-co",
		"":                        "update",
		"!!!":                     "update",
		strings.Repeat("ab-", 30): strings.TrimRight(strings.Repeat("ab-", 17)[:50], "-"),
	} {
		if got := TitleSlug(title); got != want || len(got) > 50 {
			t.Errorf("TitleSlug(%q) = %q, want %q", title, got, want)
		}
	}
}

// a repository's first clone asks whether the box can push there; when it cannot, the push's preflight
// line is a note (the session opens). A later open asks nothing; a failed read says nothing (the push asks again).
func TestAFirstCloneSaysTheBoxCannotPush(t *testing.T) {
	w := newSessionWorld(t)
	w.denied = map[string]string{"acme/api": "The box's credential cannot push to acme/api. Install the App on acme/api."}
	w.unread = map[string]bool{"other/web": true}
	res := w.prepare(t, "acme/api")
	if !slices.Equal(res.Notes, []string{"acme/api: The box's credential cannot push to acme/api. Install the App on acme/api."}) ||
		!res.Folders[0].Made || strings.Join(w.asked, ";") != "acme/api false" {
		t.Fatalf("the first clone: %+v (asked %v)", res, w.asked)
	}
	w.asked = nil
	if again := w.prepare(t, "acme/api"); len(again.Notes) != 0 || len(w.asked) != 0 {
		t.Fatalf("a later open: %+v (asked %v)", again, w.asked)
	}
	// acme/web can push; other/web's read fails: neither says a word
	res = w.prepare(t, "shop")
	if len(res.Notes) != 0 || strings.Join(w.asked, ";") != "acme/web false;other/web false" {
		t.Fatalf("a project's first clones: %+v (asked %v)", res, w.asked)
	}
}
