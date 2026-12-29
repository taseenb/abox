package adminfiles_test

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
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The plan stages in a private copy; the apply re-plans under the locks; an apply that never started puts it back.

type planRig struct {
	*promptRig
	root  string
	runs  []*apply.Box
	start bool  // the fake apply gets past its checks
	fail  error // and ends with this
}

func newPlanRig(t *testing.T) *planRig {
	t.Helper()
	tree, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	deployed := strings.ReplaceAll(clitest.Replayed(t, "box-apply", "apply/snap-unchanged", "config.json"), "<ROOT>", root)
	home := filepath.Join(root, "home", "tester")
	admin := filepath.Join(home, ".abox", "config.json")
	for path, text := range map[string]string{filepath.Join(root, "etc", "abox", "config.json"): deployed, admin: deployed,
		filepath.Join(root, "etc", "abox", "instance.json"): `{"schema":"abox/instance@1","schema_version":1}` + "\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := clitest.New(map[string]string{"USER": "tester", "ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_SRC": tree, "TMPDIR": t.TempDir(),
		"ABOX_UID_NUM": "1001", "ABOX_AGENT_UID_NUM": "1002"})
	p, err := box.PathsFromEnv(h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &planRig{root: root, start: true}
	r.promptRig = &promptRig{t: t}
	r.w = &adminfiles.PromptsWhere{P: p, Admin: sys.Admin{User: "tester", Home: home, File: admin}, Source: apply.PromptsSourceOf(home),
		Deployed: apply.PromptsDeployed(p), Tree: tree, Env: &h.Env.Env}
	r.w.NewBox = func(ctx context.Context) (*apply.Box, string, error) {
		b := apply.New(ctx, h.Env.Session, p, false)
		b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
		b.AdminSource = filepath.Join(home, ".abox", "opencode")
		b.PromptsSource = apply.PromptsSourceOf(home)
		return b, admin, nil
	}
	r.w.Run = func(_ context.Context, b *apply.Box, source string) error {
		r.runs = append(r.runs, b)
		// config sync's own check of the digest, under the lock this flow holds
		if now := b.PlanFor(source); now.Digest != b.Expect {
			return apply.ErrStale
		}
		b.Started = r.start
		if r.start {
			b.Restarted = []string{"abox-agentd.service"}
		}
		if r.start && r.fail == nil {
			set, problems, _, err := apply.ReadPrompts(h.Env.FS, b.PromptsSource, nil)
			if err != nil || problems != nil {
				t.Fatalf("%v %q", err, problems)
			}
			if err := b.DeployPrompts(set); err != nil {
				t.Fatal(err)
			}
		}
		return r.fail
	}
	if r.defaults, err = r.w.Defaults(); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *planRig) source(rel string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(r.w.Source, filepath.FromSlash(rel)))
	return string(data), err == nil
}

func (r *planRig) plan(c adminfiles.Change) *adminfiles.PromptsPlanned {
	r.t.Helper()
	p, err := r.w.Plan(context.Background(), c)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func TestAChangeIsPlannedThenApplied(t *testing.T) {
	r := newPlanRig(t)
	build := "Build {{ISSUE_JSON}} on {{BRANCH}}.\n"
	c := adminfiles.Change{Name: "run/build", Override: []byte(build), Base: r.defaults["run/build"]}
	p := r.plan(c)
	if !p.Plan.Valid || p.Digest == "" || p.Digest == p.Plan.Digest || p.Plan.Prompts == nil || p.Plan.Prompts.Source != r.w.Source {
		t.Fatalf("plan: %+v", p.Plan)
	}
	if ch := p.Plan.Prompts.Changes; len(ch) != 1 || ch[0].Op != "+" || ch[0].Name != "run/build" || ch[0].Diff[1] != "+++ "+r.w.Source+"/run/build.md" {
		t.Errorf("changes %+v", ch)
	}
	if len(p.Plan.Prompts.Warnings) == 0 {
		t.Error("no warning for the placeholders the default has")
	}
	if js, _ := json.Marshal(p); strings.Contains(string(js), "abox-prompts-plan") {
		t.Errorf("the plan names the staged copy: %s", js)
	}
	if _, there := r.source("run/build.md"); there || len(r.runs) != 0 {
		t.Fatal("the plan wrote")
	}

	res, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{})
	if err != nil || !res.Applied || len(res.Restarted) != 1 {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if got, _ := r.source("run/build.md"); got != build {
		t.Errorf("the override: %q", got)
	}
	if got, _ := r.source("base/run/build.md"); got != string(r.defaults["run/build"]) {
		t.Error("the base is not the default")
	}
	if info, _ := os.Stat(filepath.Join(r.w.Source, "run", "build.md")); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if b := r.runs[0]; b.PromptsSource != r.w.Source || b.Expect != p.Plan.Digest {
		t.Errorf("the apply read %q expecting %q", b.PromptsSource, b.Expect)
	}

	c2 := adminfiles.Change{Name: "run/build", Override: []byte("Build {{ISSUE_JSON}}.\n"), Base: r.defaults["run/build"]}
	if _, err := r.w.Apply(context.Background(), c2, r.plan(c2).Digest, adminfiles.Holder{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.w.Backups("run/build"); len(b) != 1 || !b[0].Base {
		t.Errorf("backups %+v", b)
	}
	reset := adminfiles.Change{Name: "run/build"}
	p = r.plan(reset)
	if ch := p.Plan.Prompts.Changes; len(ch) != 1 || ch[0].Op != "-" {
		t.Errorf("the reset's plan: %+v", ch)
	}
	if _, err := r.w.Apply(context.Background(), reset, p.Digest, adminfiles.Holder{}); err != nil {
		t.Fatal(err)
	}
	if _, there := r.source("run/build.md"); there {
		t.Error("the reset left the override")
	}
	if _, there := r.source("base/run/build.md"); there {
		t.Error("the reset left the base")
	}
}

func TestAStaleOrInvalidChangeIsRefused(t *testing.T) {
	r := newPlanRig(t)
	c := adminfiles.Change{Name: "agent/reviewer", Override: []byte("Review it.\n")}
	p := r.plan(c)
	r.put(r.w.Source, "agent/reviewer.md", "Review it twice.\n")
	_, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{})
	var stale *adminfiles.StaleError
	if !errors.As(err, &stale) || stale.Planned.Digest == "" || stale.Planned.Digest == p.Digest {
		t.Fatalf("an edited prompt: %v", err)
	}
	if got, _ := r.source("agent/reviewer.md"); got != "Review it twice.\n" || len(r.runs) != 0 {
		t.Errorf("written: %q", got)
	}
	p = r.plan(c)
	r.put(r.w.Source, "run/triage.md", "Triage {{ISSUE_JSON}}.\n")
	if _, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{}); !errors.As(err, &stale) {
		t.Errorf("another prompt edited: %v", err)
	}
	p = r.plan(c)
	data, _ := os.ReadFile(r.w.Admin.File)
	if err := os.WriteFile(r.w.Admin.File, []byte(strings.Replace(string(data), `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{}); !errors.As(err, &stale) {
		t.Errorf("the configuration edited: %v", err)
	}

	bad := adminfiles.Change{Name: "run/build", Override: []byte("Build {{TEST}}.\n")}
	p = r.plan(bad)
	if p.Plan.Valid || p.Digest != "" || len(p.Plan.Problems) == 0 || !strings.HasPrefix(p.Plan.Problems[0].Path, r.w.Source+"/run/build.md") {
		t.Fatalf("an invalid change: %+v", p.Plan.Problems)
	}
	_, err = r.w.Apply(context.Background(), bad, "x", adminfiles.Holder{})
	var invalid *adminfiles.InvalidError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "{{TEST}} is not a placeholder of run/build") {
		t.Errorf("apply: %v", err)
	}
	if _, there := r.source("run/build.md"); there {
		t.Error("an invalid change was written")
	}
}

func TestANeverStartedApplyPutsThePromptBack(t *testing.T) {
	r := newPlanRig(t)
	r.put(r.w.Source, "run/correct.md", "Correct {{ISSUE_JSON}} after {{FEEDBACK}}.\n")
	r.put(r.w.Source, "base/run/correct.md", "an older default\n")
	c := adminfiles.Change{Name: "run/correct", Override: []byte("Fix {{ISSUE_JSON}}: {{FEEDBACK}}.\n"), Base: r.defaults["run/correct"]}
	p := r.plan(c)
	r.start, r.fail = false, errors.New("another apply is changing this box")
	if _, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{}); err == nil || err.Error() != "another apply is changing this box" {
		t.Fatalf("apply: %v", err)
	}
	if got, _ := r.source("run/correct.md"); got != "Correct {{ISSUE_JSON}} after {{FEEDBACK}}.\n" {
		t.Errorf("the override: %q", got)
	}
	if got, _ := r.source("base/run/correct.md"); got != "an older default\n" {
		t.Errorf("the base: %q", got)
	}
	// one that started and failed keeps the change (the next apply finishes it)
	r.start, r.fail = true, errors.New("a step failed")
	if res, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{}); err == nil || res.Applied {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if got, _ := r.source("run/correct.md"); got != "Fix {{ISSUE_JSON}}: {{FEEDBACK}}.\n" {
		t.Errorf("the override: %q", got)
	}
}

func TestAnApplyWaitsForNoOne(t *testing.T) {
	r := newPlanRig(t)
	c := adminfiles.Change{Name: "run/triage", Override: []byte("Triage {{ISSUE_JSON}}.\n")}
	p := r.plan(c)
	r.hold("run/triage")
	_, err := r.w.Apply(context.Background(), c, p.Digest, adminfiles.Holder{User: "tester", Via: "web"})
	var busy *adminfiles.BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("apply: %v", err)
	}
	if _, there := r.source("run/triage.md"); there {
		t.Error("written under another's lock")
	}
}
