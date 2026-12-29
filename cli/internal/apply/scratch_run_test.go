package apply

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
)

// scratchCommand is the cleanup unit's ExecStart as systemd runs it: the rendered line, $$ made $, split into
// /bin/sh -c SCRIPT sh WORK.
func scratchCommand(t *testing.T) (script, work string) {
	t.Helper()
	g := newGatewayWorld(t)
	if err := g.b.ConvergeScratch(); err != nil {
		t.Fatalf("%v %s", err, g.err.String())
	}
	data, err := os.ReadFile(filepath.Join(g.b.P.Systemd, box.ScratchServiceUnit))
	if err != nil {
		t.Fatal(err)
	}
	var line string
	for l := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(l, "ExecStart="); ok {
			line = strings.ReplaceAll(rest, "$$", "$")
		}
	}
	rest, ok := strings.CutPrefix(line, "/bin/sh -c '")
	if !ok {
		t.Fatalf("the ExecStart is not /bin/sh -c '...': %q", line)
	}
	script, work, ok = strings.Cut(rest, "' sh ")
	if !ok || strings.Contains(work, " ") || strings.Contains(script, "'") {
		t.Fatalf("the ExecStart is not SCRIPT sh WORK: %q", line)
	}
	return script, work
}

func TestTheScratchCleanupCleansOnlyTheProjectsScratchFolders(t *testing.T) {
	script, rendered := scratchCommand(t)
	if !strings.HasSuffix(rendered, "/home/abox-dev/work") {
		t.Fatalf("the unit cleans %s", rendered)
	}
	work := t.TempDir()
	old := time.Now().Add(-9 * 24 * time.Hour)
	file := func(rel string, at time.Time) string {
		path := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	dir := func(rel string, at time.Time) string {
		path := filepath.Join(work, rel)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	repoOld := file("owner__repo/scratch/old", old)
	repoEmpty := dir("owner__repo/scratch/empty", old)
	projectOld := file("project.web/scratch/old", old)
	projectNew := file("project.web/scratch/new", time.Now())
	week := 7 * 24 * time.Hour // exactly 7 days, not 8 whole days (find -mtime +7)
	projectWeekOld := file("project.web/scratch/week", time.Now().Add(-week-2*time.Hour))
	projectWeekNew := file("project.web/scratch/almost", time.Now().Add(-week+time.Hour))
	projectEmptyOld := dir("project.web/scratch/gone", old)
	projectEmptyNew := dir("project.web/scratch/fresh", time.Now())
	memberOld := file("project.web/owner__repo/scratch/old", old)
	failing := ""
	if os.Geteuid() != 0 { // root reads a folder of mode 000
		failing = file("project.a/scratch/locked/old", old)
		if err := os.Chmod(filepath.Dir(failing), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(failing), 0o755) })
	}

	out, err := exec.Command("/bin/sh", "-c", script, "sh", work).CombinedOutput()
	if failing != "" {
		if err == nil {
			t.Errorf("a failing folder exits 0: %s", out)
		}
	} else if err != nil {
		t.Errorf("the cleanup failed: %v %s", err, out)
	}
	if failing != "" {
		_ = os.Chmod(filepath.Dir(failing), 0o755)
	}
	for _, kept := range []string{repoOld, repoEmpty, projectNew, projectWeekNew, projectEmptyNew, memberOld, failing} {
		if _, err := os.Lstat(kept); kept != "" && err != nil {
			t.Errorf("%s was removed", strings.TrimPrefix(kept, work))
		}
	}
	for _, gone := range []string{projectOld, projectWeekOld, projectEmptyOld} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s is left (after the failing folder: %v)", strings.TrimPrefix(gone, work), failing != "")
		}
	}
	if _, err := os.Lstat(filepath.Join(work, "project.web", "scratch")); err != nil {
		t.Errorf("the scratch folder itself was removed")
	}
}
