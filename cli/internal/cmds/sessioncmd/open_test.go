package sessioncmd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
)

const testPassword = "0123456789abcdef-the-servers-password"

type boxWorld struct {
	h        *clitest.Harness
	f        *facts
	p        box.Paths
	prepared []string
	verbs    []string
	start    string // the start folder the fake prepare gives, under the unit's folder ("" : the unit's folder)
}

// newBoxWorld: a box whose harness is OpenCode, the person's account recorded, a project and two repositories, the
// folder step and the server faked.
func newBoxWorld(t *testing.T) *boxWorld {
	root := t.TempDir()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "TERM": "xterm-256color", "LANG": "C.UTF-8"})
	p, err := box.PathsFromEnv(h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	dev := box.DevAccount{User: "abox-dev", Group: "abox-dev", Home: filepath.Join(root, "home", "abox-dev")}
	cfg := &box.Config{Repos: []box.Repo{{Slug: "acme/web", Base: "main"}, {Slug: "acme/api", Base: "main"}},
		Projects: []box.Project{{Name: "shop", Repos: []string{"acme/web", "acme/api"}}}}
	w := &boxWorld{h: h, p: p, f: &facts{Paths: p, Active: OpenCode, Dev: dev, DevRecorded: true, Config: cfg,
		Environ: []string{"HOME=" + dev.Home, "USER=abox-dev", "PATH=/usr/bin"}, AgentsHome: "/home/abox", AdminHome: "/home/admin",
		Cat: sessionCatalog(t)}}
	savedFacts, savedPrepare, savedServer := loadFacts, prepare, ensureServer
	t.Cleanup(func() { loadFacts, prepare, ensureServer = savedFacts, savedPrepare, savedServer })
	loadFacts = func(context.Context, *cli.Env) (*facts, error) { return w.f, nil }
	prepare = func(_ context.Context, _ *cli.Env, _ box.Paths, unit, verb string) (Prepared, error) {
		w.prepared, w.verbs = append(w.prepared, unit), append(w.verbs, verb)
		folder := dev.Work() + "/" + unit
		start := folder
		if w.start != "" {
			start = folder + "/" + w.start
		}
		return Prepared{Folder: folder, Start: start, Unit: unit}, nil
	}
	return w
}

// ClaudeCode and OpenCode are the release harnesses' ids; MaxTUI, the most bytes of OpenCode's tui.json a session
// carries (its session block's prefs).
const (
	ClaudeCode = "claude-code"
	OpenCode   = "opencode"
	MaxTUI     = 16 << 10
)

// sessionCatalog: the release's harnesses with their session blocks, but no names or aliases (the words name the id).
func sessionCatalog(t *testing.T) ext.Catalog {
	cat, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "..", "extensions"), ext.OriginAbox)
	if len(problems) > 0 {
		t.Fatalf("the release's catalog: %q", problems)
	}
	out := ext.Catalog{}
	for _, id := range []string{OpenCode, ClaudeCode} {
		m := *cat[id]
		hp := *m.HarnessProfile()
		m.Name, hp.Alias = "", ""
		m.Provides = map[string]ext.Provide{ext.HarnessContract: hp}
		out[id] = &m
	}
	return out
}

// stats: the person's server faked: its password file, and its stats answering body (checking the password and the range).
func (w *boxWorld) stats(t *testing.T, status int, body string) {
	pw := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(pw, []byte(testPassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		q := r.URL.Query()
		if r.URL.Path != "/api/experimental/session/stats" || !ok || user != "opencode" || pass != testPassword ||
			q.Get("from") == "" || q.Get("to") == "" || q.Get("to") == q.Get("from") || q.Get("tools") != "none" {
			http.Error(rw, "no", http.StatusUnauthorized)
			return
		}
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	ensureServer = func(_ context.Context, d session.Deps, s session.ServerSpec) (session.Server, error) {
		if s.Dev.User != "abox-dev" || !strings.HasSuffix(s.Wrapper, "opencode-server-wrapper") {
			t.Errorf("the server's spec: %+v", s)
		}
		if d.Warn == nil {
			t.Errorf("no Warn in the server's deps: a server kept for another session would be kept without a word")
		}
		return session.Server{URL: srv.URL, PasswordPath: pw}, nil
	}
}

func (w *boxWorld) audit(t *testing.T) []clitest.AuditLine {
	return clitest.AuditLines(t, ops.AuditPath(w.p))
}

func (w *boxWorld) noPassword(t *testing.T) {
	data, _ := os.ReadFile(ops.AuditPath(w.p))
	for _, s := range []string{w.h.Out.String(), w.h.Err.String(), string(data), strings.Join(w.h.Runner.Calls(), "\n")} {
		if strings.Contains(s, testPassword) {
			t.Fatalf("the password was shown: %q", s)
		}
	}
}

// The folder is made, then the TUI runs on this terminal (as the person, in the folder, the terminal's TERM and
// LANG); its exit code is the verb's; the cost is printed and audited; the tui.json is copied.
func TestASessionOpensTheFolderThenTheTUIOnTheTerminal(t *testing.T) {
	w := newBoxWorld(t)
	w.stats(t, 200, `{"data":{"cost":0.4213,"sessions":1}}`)
	if err := os.MkdirAll(w.f.Dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	w.h.Runner.On("systemd-run").Exits(3)
	err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "acme/web", Harness: OpenCode, Args: []string{"-c"}})
	var exit *flow.ExitError
	if !errors.As(err, &exit) || exit.Code != 3 || exit.Error() != "" {
		t.Fatalf("the exit code: %v", err)
	}
	if !slices.Equal(w.prepared, []string{"acme/web"}) {
		t.Fatalf("the folder: %q", w.prepared)
	}
	var tuis []sys.Cmd
	for _, call := range w.h.Runner.Recorded() {
		if call.Cmd.Name == "systemd-run" {
			tuis = append(tuis, call.Cmd)
		}
	}
	if len(tuis) != 1 {
		t.Fatalf("calls %q", w.h.Runner.Calls())
	}
	c := tuis[0]
	args := strings.Join(c.Args, " ")
	for _, want := range []string{"--pty", "--uid=abox-dev", "--working-directory=" + w.f.Dev.Work() + "/acme/web",
		"TERM=xterm-256color", "LANG=C.UTF-8", "opencode-tui-wrapper -c " + w.f.Dev.Work() + "/acme/web"} {
		if !strings.Contains(args, want) {
			t.Errorf("the TUI lacks %q: %s", want, args)
		}
	}
	if c.Stdin != w.h.Env.In || c.Timeout != 0 {
		t.Errorf("the TUI is not on this terminal: %+v", c)
	}
	if got := w.h.Out.String(); got != "This session cost $0.42.\nContinue with abox opencode acme/web -c\n" {
		t.Errorf("the cost line: %q", got)
	}
	// the tui.json is session.prefs's: the open writes none
	if _, err := os.Stat(filepath.Join(w.f.Dev.Home, ".config", "opencode", "tui.json")); !os.IsNotExist(err) {
		t.Errorf("the open wrote a tui.json: %v", err)
	}
	lines := w.audit(t)
	if len(lines) != 1 || lines[0].Op != "session.open" || lines[0].Outcome != "failed" || lines[0].Args["unit"] != "acme/web" ||
		lines[0].Args["harness"] != OpenCode || lines[0].Args["cost_usd"] != 0.4213 || lines[0].Args["seconds"] == nil {
		t.Fatalf("the audit: %+v", lines)
	}
	w.noPassword(t)
}

// A session that ends well is audited ok; a server that does not answer is "not reported" and unpriced.
func TestASessionsCostNotReported(t *testing.T) {
	w := newBoxWorld(t)
	w.stats(t, 500, `{}`)
	w.h.Runner.On("systemd-run").Exits(0)
	if err := Run(context.Background(), w.h.Env, OpenRequest{Unit: "shop", Harness: OpenCode}); err != nil {
		t.Fatal(err)
	}
	if got := w.h.Out.String(); got != "This session's cost was not reported.\nContinue with abox opencode shop -c\n" {
		t.Errorf("the cost line: %q", got)
	}
	lines := w.audit(t)
	if len(lines) != 1 || lines[0].Outcome != "ok" || lines[0].Args["unpriced"] != true || lines[0].Args["unit"] != "shop" {
		t.Fatalf("the audit: %+v", lines)
	}
	w.noPassword(t)
}

func TestTheCostLinesForms(t *testing.T) {
	for c, want := range map[Cost]string{
		{USD: 0.4213, Known: true}:            "This session cost $0.42.",
		{USD: 12, Known: true}:                "This session cost $12.00.",
		{USD: 0.004, Known: true}:             "This session cost less than $0.01.",
		{USD: 0, Known: true}:                 "This session cost less than $0.01.",
		{}:                                    "This session's cost was not reported.",
		{Note: "covered by the subscription"}: "This session's cost is covered by the subscription.",
	} {
		if got := CostLine(c); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
}

// Another harness's word: refused while the box does not hold it (naming its add) or while it has no default model
// (naming its model set); a harness with no opener is not built; no account; a unit not configured names those that
// are.
func TestASessionIsRefused(t *testing.T) {
	w := newBoxWorld(t)
	ctx := context.Background()
	if err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: "claude-code"}); err == nil ||
		err.Error() != "claude-code is not installed on this box. Run sudo abox ext add claude-code to add it" {
		t.Errorf("another harness, not installed: %v", err)
	}
	w.f.Config.Extensions = []box.Named[any]{{ID: "claude-code", Value: box.NewObject()}}
	if err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: "claude-code"}); err == nil ||
		err.Error() != "claude-code has no model, so it runs nothing. Run sudo abox model set --harness claude-code default PROVIDER/MODEL first" {
		t.Errorf("another harness held beside the default with no model: %v", err)
	}
	w.f.Config.Extensions = nil
	// from a client, its relay names the box
	if got := relayedLab(Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: "claude-code"}).Error()); got !=
		"claude-code is not installed on this box. Run abox -b lab ext add claude-code to add it" {
		t.Errorf("another harness, from a client: %q", got)
	}
	w.f.Active = "claude-code"
	saved := w.f.Cat["claude-code"]
	delete(w.f.Cat, "claude-code")
	if err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: "claude-code"}); err == nil ||
		err.Error() != "abox sessions for claude-code are not built yet" {
		t.Errorf("not built: %v", err)
	}
	// a harness the catalog holds whose profile declares no session block: not built either
	bare := *saved
	bare.Provides = map[string]ext.Provide{}
	for k, v := range saved.Provides {
		if k == ext.HarnessContract {
			v.Session = nil
		}
		bare.Provides[k] = v
	}
	w.f.Cat["claude-code"] = &bare
	if bare.HarnessProfile() == nil {
		t.Fatal("the bare manifest lost its harness profile")
	}
	if err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: "claude-code"}); err == nil ||
		err.Error() != "abox sessions for claude-code are not built yet" {
		t.Errorf("not built, a profile without a session: %v", err)
	}
	w.f.Cat["claude-code"] = saved
	w.f.Active, w.f.DevRecorded = OpenCode, false
	if err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/web", Harness: OpenCode}); err == nil ||
		err.Error() != "the person's account abox-dev is missing. Run sudo abox upgrade to make it" {
		t.Errorf("no account: %v", err)
	}
	w.f.DevRecorded = true
	err := Run(ctx, w.h.Env, OpenRequest{Unit: "acme/nope", Harness: OpenCode})
	if !isUsage(err) || err.Error() != `"acme/nope" is neither a configured repository nor a project. The box has shop` { // its members are its row
		t.Errorf("an unknown unit: %v", err)
	}
	// a box with no unit: the box's form, a client's relay naming the box
	full := w.f.Config
	w.f.Config = &box.Config{}
	for _, r := range []OpenRequest{{Unit: "acme/nope", Harness: OpenCode}, {Harness: OpenCode}} {
		err := Run(ctx, w.h.Env, r)
		if err == nil || !strings.HasSuffix(err.Error(), ". Run sudo abox repos add to add one") ||
			!strings.HasSuffix(relayedLab(err.Error()), ". Run abox -b lab repos add to add one") {
			t.Errorf("no unit, %q: %v", r.Unit, err)
		}
	}
	w.f.Config = full
	// no terminal for the picker: name a unit (a member is its project's row: one unit here)
	err = Run(ctx, w.h.Env, OpenRequest{Harness: OpenCode})
	if !isUsage(err) || !strings.Contains(err.Error(), "abox opencode needs a repository or a project. Run abox opencode shop.") {
		t.Errorf("the picker without a terminal: %v", err)
	}
	if len(w.prepared) != 0 || len(w.h.Runner.Calls()) != 0 || len(w.audit(t)) != 0 {
		t.Errorf("a refusal did something: %q %q", w.prepared, w.h.Runner.Calls())
	}
}

// The picker's notes: each row's branch and changes read as the person; a folder not made is "not opened yet"; git
// that fails is a note.
func TestThePickersItems(t *testing.T) {
	w := newBoxWorld(t)
	work := w.f.Dev.Work()
	for _, dir := range []string{work + "/acme__web", work + "/project.shop"} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	w.h.Runner.On("runuser").Responds(func(c sys.Cmd) sys.Result {
		// a new session: no fsmonitor of the person's gets the admin's terminal
		if c.Args[0] != "-u" || c.Args[1] != "abox-dev" || c.Timeout != cli.NoteBound || !c.NewSession {
			return sys.Result{ExitCode: 9}
		}
		dir := c.Args[slices.Index(c.Args, "-C")+1]
		switch {
		case strings.HasSuffix(dir, "/acme__web"):
			return sys.Result{Stdout: []byte("## main...origin/main\n M a.go\n?? b.go\n M c.go\n")}
		case strings.HasSuffix(dir, "project.shop/web"):
			return sys.Result{Stdout: []byte("## feature\n M x\n")}
		}
		return sys.Result{ExitCode: 128, Stderr: []byte("fatal: not a git repository")}
	})
	var want []string
	for _, u := range w.f.Config.UnitRows() {
		want = append(want, u.Name+" | "+unitNote(context.Background(), w.h.Env, w.f, u))
	}
	// one working copy: a member is no row of its own, its project's row has its note
	if strings.Join(want, "\n") != "shop | feature · 1 changed file" {
		t.Fatalf("items:\n%s", strings.Join(want, "\n"))
	}
}

// The picker's rows: the projects, then the lone repositories, no member twice; a project's row is found by its
// members' names; the rows come before any note is read (a slow note holds none back), the note after.
func TestThePickersRowsComeBeforeTheirNotes(t *testing.T) {
	cfg := &box.Config{Repos: []box.Repo{{Slug: "solo/tool"}, {Slug: "acme/web"}, {Slug: "acme/api"}},
		Projects: []box.Project{{Name: "shop", Repos: []string{"acme/web", "acme/api"}}, {Name: "blog", Repos: []string{"acme/api"}}}}
	units := cfg.UnitRows()
	if got := strings.Join(box.UnitNames(units), ", "); got != "shop, blog, solo/tool" {
		t.Fatalf("rows: %s", got)
	}
	release := make(chan struct{})
	read := 0
	items := cli.UnitItems(units, func(_ context.Context, u box.SessionUnit) string {
		<-release
		read++
		return u.Name + "'s note"
	})
	if read != 0 || items[0].Note != "reading…" || strings.Join(items[0].Also, ",") != "acme/web,acme/api" ||
		strings.Join(items[1].Also, ",") != "acme/api" || items[2].Also != nil {
		t.Fatalf("before the notes: %+v", items)
	}
	close(release)
	if note := items[2].Later(context.Background()); note != "solo/tool's note" {
		t.Errorf("the note: %q", note)
	}
	// the choice made (the notes' context ended), a note not read yet is never read
	ended, end := context.WithCancel(context.Background())
	end()
	if note := items[1].Later(ended); note != "" || read != 1 {
		t.Errorf("a note was read after the choice: %q (%d read)", note, read)
	}
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"shop", "solo/tool"}, "abox opencode needs a repository or a project, because the box has several: shop, solo/tool. Run abox opencode NAME."},
		{[]string{"shop"}, "abox opencode needs a repository or a project. Run abox opencode shop."},
	} {
		if got := box.NeedsAUnit("opencode", c.names); got != c.want {
			t.Errorf("%v: %s", c.names, got)
		}
	}
}

// The picker's note reads git status without its optional locks: it never takes index.lock from a session's own git.
func TestTheNotesGitTakesNoOptionalLock(t *testing.T) {
	h := clitest.New(nil)
	h.Runner.On("runuser").Prints("## main...origin/main\n M a.go\n")
	f := &facts{Dev: box.DevAccount{User: "abox-dev"}}
	if branch, n, err := gitStatus(context.Background(), h.Env, f, "/home/abox-dev/work/acme__web"); err != nil || branch != "main" || n != 1 {
		t.Fatalf("%q %d %v", branch, n, err)
	}
	got := h.Runner.Recorded()
	if len(got) != 1 || !strings.Contains(got[0].Cmd.Describe(), "git --no-optional-locks -C /home/abox-dev/work/acme__web status") {
		t.Fatalf("argv: %v", got)
	}
}

// relayedLab: s as a client's relay shows it for its box lab, not its default (render.HintWriter).
func relayedLab(s string) string {
	var b strings.Builder
	h := render.NewHintWriter(&b, render.ClientHint("lab", false))
	_, _ = h.Write([]byte(s))
	_ = h.Close()
	return b.String()
}

// No harness is a state: a harness's word on a box with none names the add that brings it, never an empty harness's
// verb.
func TestAnotherHarnesssWordOnABoxWithNone(t *testing.T) {
	err := (&facts{}).usable("claude-code")
	if err == nil || err.Error() != "This box has no harness. Run "+render.BoxHint+"ext add claude-code to add one" {
		t.Errorf("%v", err)
	}
}
