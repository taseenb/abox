package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// An apply without admin prompts removes a deployed copy the check refuses (agentd reads run templates as is); a
// passing copy stays.
func TestAnApplyRemovesADeployedCopyThisReleaseRefuses(t *testing.T) {
	w, src := promptsWorld(t)
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}}.\n")
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	dest := PromptsDeployed(w.b.P)
	w.b.PromptsSource = ""
	if err := w.b.DropRefusedPrompts(); err != nil || !there(dest) {
		t.Fatalf("a copy that passes: %v, there %v", err, there(dest))
	}

	file := filepath.Join(dest, "run", "triage.md")
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("Triage {{ISSUE_JSON}} {{TEAM}}.\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if set := w.b.DeployedPrompts(); len(set.Overrides) != 0 {
		t.Fatalf("the agents' files would render it: %v", set.Overrides)
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	if err := os.WriteFile(source, deployed, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &systest.FakeRunner{}
	f.On("systemctl")
	f.RealRender()
	w.b.S.Runner = f
	_ = w.b.Apply(source, false)
	said := w.norm(w.err.String())
	if there(dest) || !strings.Contains(said, "removed the deployed prompts <ROOT>/etc/abox/prompts because this release refuses them") ||
		!strings.Contains(said, "{{TEAM}}") {
		t.Errorf("there %v; said %s", there(dest), said)
	}
	if _, err := os.Stat(filepath.Join(src, "run", "triage.md")); err != nil {
		t.Errorf("the admin's own prompt: %v", err)
	}
}

// a staged swap whose second rename fails puts the copy before back
func TestAFailedSwapPutsTheCopyBack(t *testing.T) {
	w, src := promptsWorld(t)
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}}.\n")
	if err := w.b.DeployPrompts(sourceSet(t, w)); err != nil {
		t.Fatal(err)
	}
	putPrompt(t, src, "run/triage.md", "Triage {{ISSUE_JSON}} again.\n")
	w.b.S.FS = &secondRenameFails{FS: w.b.S.FS}
	if err := w.b.DeployPrompts(sourceSet(t, w)); err == nil {
		t.Fatal("the swap did not fail")
	}
	got, err := os.ReadFile(filepath.Join(PromptsDeployed(w.b.P), "run", "triage.md"))
	if err != nil || string(got) != "Triage {{ISSUE_JSON}}.\n" {
		t.Errorf("the copy before: %q %v", got, err)
	}
	for _, gone := range []string{".prompts.new", ".prompts.old"} {
		if there(filepath.Join(w.b.P.Etc, gone)) {
			t.Errorf("%s left behind", gone)
		}
	}
}

type secondRenameFails struct {
	sys.FS
	n int
}

func (f *secondRenameFails) Rename(from, to string) error {
	if f.n++; f.n == 2 {
		return errors.New("rename refused")
	}
	return f.FS.Rename(from, to)
}

func there(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
