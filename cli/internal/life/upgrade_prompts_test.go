package life

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The upgrade keeps the admin's prompt overrides and says which overridden defaults the new release changed.

func promptUpgradeRun(t *testing.T, b *upgradeBox, code int, during func()) (string, *[]Handover) {
	t.Helper()
	src := releaseTree(t, filepath.Join(b.root, "src"), "0.0.1-test", 1)
	if err := os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"extensions":{"hindsight":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}},"admin":{"name":"tester","home":"`+
		filepath.Join(b.root, "home/tester")+`"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--check")
	b.run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--non-interactive").
		Responds(func(sys.Cmd) sys.Result { during(); return sys.Result{ExitCode: code} })
	b.units("abox-opencode.service")
	b.u.S.Getenv = env(map[string]string{"ABOX_UPGRADE_HANDOVER": "1", "ABOX_TEST": "1"})
	var handed []Handover
	return src, &handed
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func promptTree(t *testing.T, tree string, text map[string]string) {
	t.Helper()
	files := map[string]string{}
	for _, p := range box.Prompts {
		body := p.Name + " " + text[p.Name] + "\n"
		if p.Kind == box.PromptAgent {
			body = "---\ndescription: " + p.Name + "\n---\n" + body
		}
		files[p.Default] = body
	}
	writeFiles(t, tree, files)
}

func deployedOverrides(t *testing.T, b *upgradeBox) map[string]string {
	t.Helper()
	files := map[string]string{
		"run/build.md":       "mine {{ISSUE_JSON}}\n",
		"base/run/build.md":  "run/build old\n",
		"run/triage.md":      "my triage {{ISSUE_JSON}}\n",
		"base/run/triage.md": "run/triage same\n",
		"run/correct.md":     "my correction {{ISSUE_JSON}} {{FEEDBACK}}\n",
		"agent/lead.md":      "my lead\n",
		"base/agent/lead.md": "agent/lead old\n",
	}
	writeFiles(t, filepath.Join(b.p.Etc, "prompts"), files)
	return files
}

func TestAnUpgradeSaysWhichOverriddenDefaultsChangedAndKeepsThem(t *testing.T) {
	b := newUpgradeBox(t)
	deployed := deployedOverrides(t, b)
	src, handed := promptUpgradeRun(t, b, 0, func() {
		promptTree(t, b.p.Tree, map[string]string{"run/build": "new", "run/triage": "same", "agent/lead": "new"})
	})
	if err := b.runUpgrade(src, false, handed); err != nil {
		t.Fatalf("%v\n%s", err, b.out.String())
	}
	out := b.out.String()
	want := "! prompt run/build: abox's default changed since you edited yours. Run abox prompts diff run/build --change\n" +
		"! prompt agent/lead: abox's default changed since you edited yours. Run abox prompts diff agent/lead --change\n" +
		"   upgrade complete: 1.2.3-dev -> 0.0.1-test\n"
	if !strings.Contains(out, want) {
		t.Errorf("no\n%s\nin\n%s", want, out)
	}
	if n := strings.Count(out, "! prompt "); n != 2 {
		t.Errorf("%d prompt lines (yours and base unknown say nothing here):\n%s", n, out)
	}
	for rel, text := range deployed {
		if got := b.read(filepath.Join(b.p.Etc, "prompts", rel)); got != text {
			t.Errorf("the upgrade changed %s: %q", rel, got)
		}
	}
}

func TestAnUpgradeWithNoOverridesOrAnUnreadableTreeSaysNothingOfPrompts(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(b *upgradeBox)
		during  func(t *testing.T, b *upgradeBox)
	}{
		{"no overrides", func(*upgradeBox) {}, func(t *testing.T, b *upgradeBox) { promptTree(t, b.p.Tree, nil) }},
		// a tree without its defaults: the lines never fail the upgrade (the doctor says the tree is broken)
		{"no defaults", func(b *upgradeBox) { deployedOverrides(t, b) }, func(*testing.T, *upgradeBox) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newUpgradeBox(t)
			c.prepare(b)
			src, handed := promptUpgradeRun(t, b, 0, func() { c.during(t, b) })
			if err := b.runUpgrade(src, false, handed); err != nil {
				t.Fatalf("%v\n%s", err, b.out.String())
			}
			if out := b.out.String(); strings.Contains(out, "prompt ") || !strings.Contains(out, "   upgrade complete: ") {
				t.Errorf("output:\n%s", out)
			}
		})
	}
}

func TestAnUpgradeRollbackRestoresTheDeployedPrompts(t *testing.T) {
	b := newUpgradeBox(t)
	deployed := deployedOverrides(t, b)
	src, handed := promptUpgradeRun(t, b, 1, func() {
		_ = os.RemoveAll(filepath.Join(b.p.Etc, "prompts"))
		writeFiles(t, filepath.Join(b.p.Etc, "prompts"), map[string]string{"run/build.md": "half {{ISSUE_JSON}}\n"})
	})
	if err := b.runUpgrade(src, false, handed); err != ErrReported {
		t.Fatalf("%v\n%s", err, b.out.String())
	}
	if out := b.out.String() + b.err.String(); !strings.Contains(out, "The upgrade failed. abox 1.2.3-dev is back as it was.") || strings.Contains(out, "prompt ") {
		t.Errorf("output:\n%s", out)
	}
	for rel, text := range deployed {
		if got := b.read(filepath.Join(b.p.Etc, "prompts", rel)); got != text {
			t.Errorf("the rollback left %s as %q", rel, got)
		}
	}
}
