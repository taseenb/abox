package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's steps are a fake; the replay goldens run the real ones.

const (
	adminBefore = `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {},
  "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
	adminAfter = `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {},
  "extensions": {"opencode": {"models": {"default": "groq/allam-2-7b"}}}}` + "\n"
)

const nowStamp = "20261110T120000.000Z"

// fakeApply fails as told (started: past the validation, so the admin's file stays).
type fakeApply struct {
	sources   []string
	expect    string
	err       error
	started   bool
	restarted []string
}

func (f *fakeApply) on(w *credWorld) *fakeApply {
	w.d.Apply = func(_ context.Context, b *apply.Box, source string) error {
		f.sources = append(f.sources, source)
		f.expect = b.Expect
		b.Started = f.err == nil || f.started
		if f.err == nil {
			b.Restarted = f.restarted
		}
		return f.err
	}
	return f
}

func quoted(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

func (w *credWorld) adminText() string {
	w.t.Helper()
	data, err := os.ReadFile(w.adminFile())
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *credWorld) backupDir() string {
	return filepath.Join(w.root, "home", "tester", ".abox", "backups")
}

func (w *credWorld) backups() []string {
	w.t.Helper()
	entries, err := os.ReadDir(w.backupDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (w *credWorld) plan(op, args string) *Planned {
	w.t.Helper()
	a, line := w.ask(op, args)
	if !a.OK {
		w.t.Fatalf("%s plan: %s", op, line)
	}
	p := a.Result.(*Planned)
	if !p.Plan.Valid || len(p.Digest) != 64 {
		w.t.Fatalf("%s plan: %s", op, line)
	}
	return p
}

func replaceArgs(text, step, digest string) string {
	args := `{"text":` + quoted(text) + `,"step":"` + step + `"`
	if digest != "" {
		args += `,"digest":"` + digest + `"`
	}
	return args + "}"
}

// renderable: the harness's render runs for real; its smoke passes unless *fail says why it does not.
func renderable(w *credWorld) *string {
	w.t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		w.t.Fatal(err)
	}
	// what the opencode extension's exports read of the tree (they run for real)
	for _, rel := range []string{"runner/src", "config/roles", "config/agents", "config/session"} {
		link := filepath.Join(w.d.P.Tree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(repo, filepath.FromSlash(rel)), link); err != nil && !os.IsExist(err) {
			w.t.Fatal(err)
		}
	}
	fail := new(string)
	w.h.Runner.OnFirst(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Responds(func(c sys.Cmd) sys.Result {
			if *fail != "" {
				out, _ := json.Marshal(map[string]any{"result": map[string]any{"problems": []string{*fail}, "notes": []string{}}})
				return sys.Result{Stdout: out}
			}
			return sys.Result{Stdout: []byte(`{"result":{"problems":[],"notes":[]}}`)}
		})
	return fail
}

func TestTheConfigIsReadValidatedAndPlanned(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	fail := renderable(w)
	a, line := w.ask("config.read", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	r := a.Result.(*ConfigRead)
	if r.Text != adminBefore || r.Digest != digestOf([]byte(adminBefore)) || r.File != w.adminFile() || r.Mtime == "" ||
		!strings.HasPrefix(string(r.Doc), `{"schema_version": 4`) {
		t.Errorf("%s", line)
	}

	for text, want := range map[string]string{
		adminAfter: "",
		`{"schema_version": 4, "admin_user": "tester", "repos": "x", "limits": {}}`: "repos: must be an array (it may be empty)",
		`{"schema_version": 4,`: "",
	} {
		a, line := w.ask("config.validate", `{"text":`+quoted(text)+`}`)
		if !a.OK {
			t.Fatalf("%s", line)
		}
		v := a.Result.(*ConfigValid)
		if v.Valid != (text == adminAfter) || v.Rendered != v.Valid || (want != "" && problemWords(v.Problems) != want) ||
			(!v.Valid && len(v.Problems) == 0) {
			t.Errorf("validate %q: %s", text, line)
		}
	}
	*fail = "opencode.jsonc: /agent/lead: unknown key"
	if a, line := w.ask("config.validate", `{"text":`+quoted(adminAfter)+`}`); !a.OK || a.Result.(*ConfigValid).Valid ||
		a.Result.(*ConfigValid).Rendered || problemWords(a.Result.(*ConfigValid).Problems) != *fail {
		t.Errorf("a render that fails the schema: %s", line)
	}
	*fail = ""
	if err := os.Remove(filepath.Join(w.d.P.Tree, "extensions", "opencode", "config", "managed.json")); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("config.validate", `{"text":`+quoted(adminAfter)+`}`); !a.OK || a.Result.(*ConfigValid).Valid ||
		!strings.Contains(problemWords(a.Result.(*ConfigValid).Problems), "managed.json") {
		t.Errorf("a render that fails: %s", line)
	}
	if a, line := w.ask("config.validate", `{"text":`+quoted(strings.Repeat(" ", maxConfigBytes+1))+`}`); a.OK ||
		a.Error.Kind != KindBadRequest {
		t.Errorf("a text too long: %s", line)
	}

	if err := os.WriteFile(w.adminFile(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("config.read", `null`); !a.OK || string(a.Result.(*ConfigRead).Doc) != "null" ||
		a.Result.(*ConfigRead).Text != "{not json" {
		t.Errorf("a file that is not JSON: %s", line)
	}
	if _, err := os.Stat(AuditPath(w.d.P)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a read was audited: %v", err)
	}
	if w.backups() != nil {
		t.Errorf("a read made backups: %v", w.backups())
	}
}

// config.replace: the audit names the step, never the document.
func TestConfigReplaceIsPlannedThenApplied(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{restarted: []string{"server"}}).on(w)
	read, _ := w.ask("config.read", `null`)
	base := read.Result.(*ConfigRead).Digest

	// the file as it is, its deployed copy another (an edit not deployed): the plan deploys it
	same := w.plan("config.replace", `{"text":`+quoted(read.Result.(*ConfigRead).Text)+`,"base":"`+base+`","step":"plan"}`)
	if !same.Plan.Valid || len(same.Digest) != 64 || w.adminText() != adminBefore || same.Unchanged || same.Plan.State != "changed" {
		t.Fatalf("the file as it is, not deployed: valid %v, digest %q, unchanged %v, state %s", same.Plan.Valid, same.Digest,
			same.Unchanged, same.Plan.State)
	}
	// the file as it is and deployed, but opencode not installed: the plan installs it
	deployed, err := os.ReadFile(w.d.P.ConfigDeployed)
	if err != nil {
		t.Fatal(err)
	}
	w.deploy(adminBefore)
	same = w.plan("config.replace", `{"text":`+quoted(read.Result.(*ConfigRead).Text)+`,"base":"`+base+`","step":"plan"}`)
	if same.Plan.State != "identical" || len(same.Plan.Extensions) != 1 || same.Unchanged {
		t.Fatalf("the file as it is, deployed: unchanged %v, state %s, extensions %+v", same.Unchanged, same.Plan.State,
			same.Plan.Extensions)
	}
	// a file without an extension, as it is and deployed: nothing to change
	bare := `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {}}` + "\n"
	if err := os.WriteFile(w.adminFile(), []byte(bare), 0o600); err != nil {
		t.Fatal(err)
	}
	w.deploy(bare)
	read, _ = w.ask("config.read", `null`)
	same = w.plan("config.replace", `{"text":`+quoted(bare)+`,"base":"`+read.Result.(*ConfigRead).Digest+`","step":"plan"}`)
	if !same.Plan.Valid || len(same.Digest) != 64 || !same.Unchanged {
		j, _ := json.Marshal(same.Plan)
		t.Fatalf("a bare file as it is, deployed: unchanged %v: %s", same.Unchanged, j)
	}
	if err := os.WriteFile(w.adminFile(), []byte(adminBefore), 0o600); err != nil {
		t.Fatal(err)
	}
	w.deploy(string(deployed))

	p := w.plan("config.replace", `{"text":`+quoted(adminAfter)+`,"base":"`+base+`","step":"plan"}`)
	if p.Plan.State != "changed" || w.adminText() != adminBefore || w.backups() != nil || len(f.sources) != 0 || p.Unchanged {
		t.Fatalf("the plan wrote: state %s, %q, %v (unchanged %v)", p.Plan.State, w.adminText(), w.backups(), p.Unchanged)
	}
	if a, line := w.ask("config.replace", `{"text":"{}","base":"`+strings.Repeat("0", 64)+`","step":"plan"}`); a.OK ||
		a.Error.Kind != KindConflict || !strings.Contains(a.Error.Detail, "changed since it was read") {
		t.Errorf("another base: %s", line)
	}
	for args, kind := range map[string]Kind{
		replaceArgs(adminAfter, "apply", ""):                    KindBadRequest,
		replaceArgs(adminAfter, "plan", p.Digest):               KindBadRequest,
		replaceArgs(adminAfter, "later", ""):                    KindBadRequest,
		replaceArgs(adminBefore, "apply", p.Digest):             KindConflict,
		replaceArgs(`{"schema_version": 4,`, "apply", p.Digest): KindRefused,
	} {
		if a, line := w.ask("config.replace", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}
	if w.adminText() != adminBefore || w.backups() != nil || len(f.sources) != 0 {
		t.Fatalf("a refusal wrote: %q, %v", w.adminText(), w.backups())
	}

	a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest))
	if !a.OK {
		t.Fatalf("%s", line)
	}
	res := a.Result.(*ConfigApplied)
	backup := filepath.Join(w.backupDir(), "config.json."+nowStamp)
	if !res.Applied || res.Backup != backup || strings.Join(res.Restarted, ",") != "server" || res.Plan.Digest != p.Plan.Digest {
		t.Errorf("%s", line)
	}
	if strings.Join(f.sources, ",") != w.adminFile() || f.expect != p.Plan.Digest {
		t.Errorf("the apply ran on %v following %s", f.sources, f.expect)
	}
	if w.adminText() != adminAfter {
		t.Errorf("the admin's file: %q", w.adminText())
	}
	for path, want := range map[string]string{w.adminFile(): adminAfter, backup: adminBefore} {
		data, err := os.ReadFile(path)
		info, _ := os.Stat(path)
		if err != nil || string(data) != want || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %q", path, err, data)
		}
	}
	if !lockFree(w) {
		t.Error("the admin's file's lock is still held")
	}

	audit, _ := os.ReadFile(AuditPath(w.d.P))
	if strings.Contains(string(audit), "allam") || strings.Contains(string(audit), "schema_version") {
		t.Errorf("the audit trail holds a document: %s", audit)
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+formatArgs(e.Args))
	}
	want := "config.replace ok step=plan;config.replace ok step=plan;config.replace ok step=plan;config.replace ok step=plan;" +
		"config.replace refused step=plan;" +
		"config.replace refused step=apply;config.replace refused step=plan;config.replace refused ;" +
		"config.replace refused step=apply;config.replace refused step=apply;config.replace ok step=apply"
	if got := strings.Join(steps, ";"); !sameSteps(got, want) {
		t.Errorf("the audit:\n%s\nwant (in any order):\n%s", got, want)
	}
}

func formatArgs(args map[string]any) string {
	var out []string
	for _, k := range []string{"stamp", "step", "target"} {
		if v, ok := args[k]; ok {
			out = append(out, k+"="+v.(string))
		}
	}
	if len(args) != len(out) {
		out = append(out, "more")
	}
	return strings.Join(out, ",")
}

// sameSteps compares audit summaries as multisets (a map's requests come in any order).
func sameSteps(got, want string) bool {
	g, w := strings.Split(got, ";"), strings.Split(want, ";")
	if len(g) != len(w) {
		return false
	}
	count := map[string]int{}
	for _, s := range g {
		count[s]++
	}
	for _, s := range w {
		count[s]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func lockFree(w *credWorld) bool {
	lock, held, err := sys.TryLock(adminfiles.LockPath(filepath.Join(w.root, "home", "tester"), "config"))
	if err != nil || !held {
		return false
	}
	lock.Release()
	return true
}

func TestAConfigChangedSinceItsPlanIsAConflict(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	p := w.plan("config.replace", replaceArgs(adminAfter, "plan", ""))
	edited := strings.Replace(adminBefore, `"limits": {}`, `"limits": {"max_runs_per_day": 3}`, 1)
	if err := os.WriteFile(w.adminFile(), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest))
	if a.OK || a.Error.Kind != KindConflict || a.Error.Detail != "the configuration changed since its plan. Plan it again" {
		t.Errorf("%s", line)
	}
	if w.adminText() != edited || w.backups() != nil || len(f.sources) != 0 {
		t.Errorf("the conflict wrote: %q %v", w.adminText(), w.backups())
	}
	if a.Error.Plan == nil || !a.Error.Plan.Valid || len(a.Error.Digest) != 64 || a.Error.Digest == p.Digest {
		t.Fatalf("the conflict's plan: %s", line)
	}
	if again := w.plan("config.replace", replaceArgs(adminAfter, "plan", "")); again.Digest != a.Error.Digest {
		t.Errorf("the conflict's digest is not the plan's now")
	}
	if a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", a.Error.Digest)); !a.OK || w.adminText() != adminAfter {
		t.Errorf("the apply of the conflict's plan: %s", line)
	}
}

func TestATerminalEditHoldsTheConfig(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	path := adminfiles.LockPath(filepath.Join(w.root, "home", "tester"), "config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	other, held, err := sys.TryLock(path)
	if err != nil || !held {
		t.Fatal(err)
	}
	_ = other.Record([]byte(`{"user":"tester","pid":4242,"ssh_client":"198.51.100.7","since":"2026-11-10 11:00:00 UTC"}`))
	p := w.plan("config.replace", replaceArgs(adminAfter, "plan", ""))
	a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest))
	want := w.adminFile() + " is being edited in a terminal by tester since 2026-11-10 11:00:00 UTC"
	if a.OK || a.Error.Kind != KindConflict || a.Error.Detail != want {
		t.Errorf("%s", line)
	}
	if a, line := w.set(`{"target":"default","ref":"groq/allam-2-7b"}`); a.OK || a.Error.Kind != KindConflict {
		t.Errorf("model.set under the terminal's edit: %s", line)
	}
	if w.adminText() != adminBefore || len(f.sources) != 0 {
		t.Errorf("the conflict wrote: %q", w.adminText())
	}
	other.Release()
	if a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest)); !a.OK || w.adminText() != adminAfter {
		t.Errorf("after the release: %s", line)
	}
}

// config.backups lists backups newest first; what is not a backup is left alone.
func TestTheBackupsAreKeptToTen(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	if err := os.MkdirAll(w.backupDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	var old []string
	for day := 1; day <= 11; day++ {
		name := "config.json.202610" + twoDigits(day) + "T000000.000Z"
		old = append(old, name)
		if err := os.WriteFile(filepath.Join(w.backupDir(), name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, other := range []string{"config.json.junk", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(w.backupDir(), other), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := w.plan("config.replace", replaceArgs(adminAfter, "plan", ""))
	if a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest)); !a.OK {
		t.Fatalf("%s", line)
	}
	want := append(append([]string{}, old[2:]...), "config.json."+nowStamp, "config.json.junk", "notes.txt")
	if got := w.backups(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the backups:\n%v\nwant\n%v", got, want)
	}
	a, line := w.ask("config.backups", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	list := a.Result.([]ConfigBackup)
	if len(list) != AdminBackupsKept || list[0].Stamp != nowStamp || list[0].Bytes != len(adminBefore) ||
		list[0].Digest != digestOf([]byte(adminBefore)) || list[9].Stamp != "20261003T000000.000Z" {
		t.Errorf("%s", line)
	}
}

func twoDigits(n int) string { return string(rune('0'+n/10)) + string(rune('0'+n%10)) }

// An apply that failed in its steps keeps the file and says what to run.
func TestAFailedApplyPutsTheFileBackUnlessItStarted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		err     error
		started bool
		kind    Kind
		detail  string
		file    string
	}{
		{"the plugins", errors.New("the plugin x is not there"), false, KindFailed, "the plugin x is not there", adminBefore},
		{"stale", apply.ErrStale, false, KindConflict, apply.ErrStale.Error(), adminBefore},
		{"a step", errors.New("could not stage AGENTS.md"), true, KindFailed, "could not stage AGENTS.md", adminAfter},
		{"a step said", apply.ErrSaid, true, KindFailed, "the configuration was not applied. Run sudo abox doctor", adminAfter},
	} {
		w := newModelWorld(t)
		(&fakeApply{err: c.err, started: c.started}).on(w)
		p := w.plan("config.replace", replaceArgs(adminAfter, "plan", ""))
		a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest))
		if a.OK || a.Error.Kind != c.kind || a.Error.Detail != c.detail {
			t.Errorf("%s: %s", c.name, line)
		}
		if w.adminText() != c.file {
			t.Errorf("%s: the admin's file %q", c.name, w.adminText())
		}
		if strings.Join(w.backups(), " ") != "config.json."+nowStamp || !lockFree(w) {
			t.Errorf("%s: the backups %v", c.name, w.backups())
		}
	}
}

func TestARefusedFirstWriteLeavesNoFile(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{err: errors.New("the plugin x is not there")}).on(w)
	if err := os.Remove(w.adminFile()); err != nil {
		t.Fatal(err)
	}
	p := w.plan("config.replace", replaceArgs(adminAfter, "plan", ""))
	if a, line := w.ask("config.replace", replaceArgs(adminAfter, "apply", p.Digest)); a.OK || a.Error.Kind != KindFailed {
		t.Errorf("%s", line)
	}
	if _, err := os.Lstat(w.adminFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the new file stayed: %v", err)
	}
	if w.backups() != nil || !lockFree(w) {
		t.Errorf("the backups %v", w.backups())
	}
}

func TestARestoreIsPlannedThenApplied(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	stamp := "20261109T080000.000Z"
	if err := os.MkdirAll(w.backupDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.backupDir(), "config.json."+stamp), []byte(adminAfter), 0o600); err != nil {
		t.Fatal(err)
	}
	// a backup that is a link is not followed
	elsewhere := filepath.Join(w.root, "elsewhere.json")
	if err := os.WriteFile(elsewhere, []byte(adminAfter), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w.backupDir(), "config.json.20261107T080000.000Z")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	for args, kind := range map[string]Kind{
		`{"stamp":"20261107T080000.000Z","step":"plan"}`:   KindRefused,
		`{"stamp":"../config.json","step":"plan"}`:         KindBadRequest,
		`{"stamp":"20261109T080000.000Z/x","step":"plan"}`: KindBadRequest,
		`{"stamp":"20261108T080000.000Z","step":"plan"}`:   KindRefused,
	} {
		if a, line := w.ask("config.restore", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}
	_ = os.Remove(link)
	p := w.plan("config.restore", `{"stamp":"`+stamp+`","step":"plan"}`)
	if w.adminText() != adminBefore || len(f.sources) != 0 {
		t.Fatal("the plan wrote")
	}
	a, line := w.ask("config.restore", `{"stamp":"`+stamp+`","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || w.adminText() != adminAfter {
		t.Fatalf("%s", line)
	}
	if got := strings.Join(w.backups(), " "); got != "config.json."+stamp+" config.json."+nowStamp {
		t.Errorf("the backups: %s", got)
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Outcome+" "+formatArgs(e.Args))
	}
	if !sameSteps(strings.Join(steps, ";"), "refused stamp=20261107T080000.000Z,step=plan;refused ;refused ;"+
		"refused stamp=20261108T080000.000Z,step=plan;ok stamp="+stamp+",step=plan;ok stamp="+stamp+",step=apply") {
		t.Errorf("the audit: %v", steps)
	}
}

func TestModelSetIsPlannedThenApplied(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	p := w.plan("model.set", `{"target":"default","ref":"groq/allam-2-7b","step":"plan"}`)
	if w.opencode() != `{"default":"deepseek/deepseek-flash"}` || w.backups() != nil || p.Unchanged {
		t.Fatalf("the plan wrote: %s (unchanged %v)", w.opencode(), p.Unchanged)
	}
	// the model in place but its file not deployed: the plan deploys it
	if same := w.plan("model.set", `{"target":"default","ref":"deepseek/deepseek-flash","step":"plan"}`); same.Unchanged || same.Digest == "" {
		t.Fatalf("the model in place, not deployed: unchanged %v, digest %q", same.Unchanged, same.Digest)
	}
	// the model in place and deployed, but opencode not installed: the plan installs it (apply's
	// TestAPlanDeploysWhatTheBoxLacks has the plan that deploys nothing)
	deployed, err := os.ReadFile(w.d.P.ConfigDeployed)
	if err != nil {
		t.Fatal(err)
	}
	w.deploy(w.adminText())
	if same := w.plan("model.set", `{"target":"default","ref":"deepseek/deepseek-flash","step":"plan"}`); same.Unchanged ||
		len(same.Plan.Extensions) != 1 {
		t.Fatalf("the model in place, deployed: unchanged %v, state %s", same.Unchanged, same.Plan.State)
	}
	w.deploy(string(deployed))
	for args, kind := range map[string]Kind{
		`{"target":"default","ref":"groq/allam-2-7b","step":"apply"}`:                                          KindBadRequest,
		`{"target":"default","ref":"groq/allam-2-7b","step":"plan","digest":"` + p.Digest + `"}`:               KindBadRequest,
		`{"target":"default","ref":"groq/allam-2-7b","step":"now"}`:                                            KindBadRequest,
		`{"target":"default","ref":"groq/allam-2-7b"}`:                                                         KindBadRequest,
		`{"target":"default","ref":"deepseek/deepseek-flash#high","step":"apply","digest":"` + p.Digest + `"}`: KindConflict,
	} {
		if a, line := w.ask("model.set", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}
	if w.opencode() != `{"default":"deepseek/deepseek-flash"}` || w.backups() != nil {
		t.Fatalf("a refusal wrote: %s", w.opencode())
	}
	a, line := w.ask("model.set", `{"target":"default","ref":"groq/allam-2-7b","step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	res := a.Result.(*ModelSet)
	if res.Ref != "groq/allam-2-7b" || res.Plan == nil || res.Plan.Digest != p.Plan.Digest ||
		res.Backup != filepath.Join(w.backupDir(), "config.json."+nowStamp) {
		t.Errorf("%s", line)
	}
	if w.opencode() != `{"default":"groq/allam-2-7b"}` {
		t.Errorf("the admin's opencode: %s", w.opencode())
	}
	if data, err := os.ReadFile(res.Backup); err != nil || string(data) != adminBefore {
		t.Errorf("the backup: %v %q", err, data)
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Outcome+" "+formatArgs(e.Args))
	}
	if !sameSteps(strings.Join(steps, ";"), "ok step=plan,target=default,more;ok step=plan,target=default,more;ok step=plan,target=default,more;"+
		"refused step=apply,target=default,more;"+
		"refused target=default,more;refused target=default,more;refused step=plan,target=default,more;"+
		"refused step=apply,target=default,more;ok step=apply,target=default,more") {
		t.Errorf("the audit: %v", steps)
	}
}
