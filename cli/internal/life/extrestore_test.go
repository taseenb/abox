package life

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
)

// dumps makes ext-a's backup hook write what the extension holds now, read at each run.
func (w *backupWorld) dumps(now *string) {
	w.hook = func(c sys.Cmd) sys.Result {
		w.write(filepath.Join(c.Args[len(c.Args)-1], "dump"), *now)
		return sys.Result{}
	}
}

// A restore keeps what it replaces: an archive of the data that are there, made before the hook runs, which restores
// them again. With none named, the same command again takes the same archive, never a restore's own.
func TestARestoreBacksUpTheDataThatItReplaces(t *testing.T) {
	w, dest := restoreWorld(t)
	now := "learned since"
	w.dumps(&now)
	done, err := w.engine().ExtRestore("ext-a", "", false)
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(engine.FinalBackups(w.p), "ext-a")
	if want := (engine.Restored{From: dest, Before: filepath.Join(own, "before-restore-20261121T033000Z.tar.gz")}); done != want {
		t.Fatalf("%+v, want %+v", done, want)
	}
	now = "rows"
	again, err := w.engine().ExtRestore("ext-a", "", false)
	if err != nil || again.From != dest || again.Before == done.Before {
		t.Fatalf("the second: %+v %v", again, err)
	}
	if undone, err := w.engine().ExtRestore("ext-a", done.Before, false); err != nil || undone.From != done.Before {
		t.Fatalf("the undo: %+v %v", undone, err)
	}
	if !slices.Equal(w.given, []string{"ext-a: rows", "ext-a: rows", "ext-a: learned since"}) {
		t.Errorf("the hook got %q", w.given)
	}
	if archives := w.engine().ExtArchives("ext-a"); !slices.Contains(archives, done.Before) || !slices.Contains(archives, dest) {
		t.Errorf("the choice: %q", archives)
	}
}

// Without its backup nothing is restored, and the way past it is said; a restore that fails says where the data are.
func TestARestoreWithoutItsBackupRestoresNothing(t *testing.T) {
	w, _ := restoreWorld(t)
	w.hook = func(sys.Cmd) sys.Result { return sys.Result{ExitCode: 2} }
	_, err := w.engine().ExtRestore("ext-a", "", false)
	if err == nil || !strings.Contains(err.Error(), "so nothing was restored") || !strings.Contains(err.Error(), "abox ext restore --no-backup ext-a") || len(w.given) != 0 {
		t.Fatalf("%v; the hook got %q", err, w.given)
	}
	if done, err := w.engine().ExtRestore("ext-a", "", true); err != nil || done.Before != "" || len(w.given) != 1 {
		t.Fatalf("--no-backup: %+v %v, the hook got %q", done, err, w.given)
	}
	// nothing there: restored, with no archive
	w.hook = func(sys.Cmd) sys.Result { return sys.Result{} }
	if done, err := w.engine().ExtRestore("ext-a", "", false); err != nil || done.Before != "" {
		t.Fatalf("nothing to back up: %+v %v", done, err)
	}

	now := "learned since"
	w.dumps(&now)
	w.run.OnFirst(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/hooks/restore") }).Responds(func(sys.Cmd) sys.Result { return sys.Result{ExitCode: 1} })
	if _, err := w.engine().ExtRestore("ext-a", "", false); err == nil || !strings.Contains(err.Error(), "The data from before the restore are in "+engine.FinalBackups(w.p)+"/ext-a/before-restore-") {
		t.Errorf("a failed restore: %v", err)
	}
}

// An empty folder is refused before a backup is made.
func TestARestoreOfAnEmptyFolderRunsNothing(t *testing.T) {
	w, _ := restoreWorld(t)
	folder := filepath.Join(w.root, "empty")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := w.engine().ExtRestore("ext-a", folder, false); err == nil || !strings.Contains(err.Error(), "there is nothing to restore") || len(w.given) != 0 {
		t.Errorf("%v; the hook got %q", err, w.given)
	}
	if _, err := os.Stat(filepath.Join(engine.FinalBackups(w.p), "ext-a")); err == nil {
		t.Error("a backup was made")
	}
}
