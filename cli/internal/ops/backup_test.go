package ops

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

func TestBackupStatusReadsTheNewestArchive(t *testing.T) {
	t.Parallel()
	w := newCredWorldWith(t, nil, nil)
	status := func() *BackupStatus {
		t.Helper()
		a, line := w.ask("backup.status", `null`)
		if !a.OK {
			t.Fatalf("%s", line)
		}
		return a.Result.(*BackupStatus)
	}
	dir := box.BackupsDir(w.d.P)
	if s := status(); !s.Scheduled || s.Dir != dir || s.Last != nil {
		t.Errorf("none yet: %+v", s)
	}

	staging := t.TempDir()
	if err := os.MkdirAll(filepath.Join(staging, "abox", "admin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "abox", "admin", "config.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	newest := filepath.Join(dir, "abox-20261113T020000Z.tar.gz")
	if err := backup.Write(newest, staging, backup.Manifest{Kind: backup.KindBox, Parts: []backup.Part{{Name: "abox/admin"}}}); err != nil {
		t.Fatal(err)
	}
	at := clitest.Now.Add(-3 * time.Hour)
	_ = os.Chtimes(newest, at, at)
	// an older one that is not an archive at all is never read
	if err := os.WriteFile(filepath.Join(dir, "abox-20261112T020000Z.tar.gz"), []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(newest)
	s := status()
	if l := s.Last; l == nil || l.Name != filepath.Base(newest) || l.Bytes != info.Size() || l.AgeH != 3 || l.Problem != "" ||
		l.At != at.UTC().Format(time.RFC3339) || !slices.Equal(l.Parts, []string{"abox/admin"}) {
		t.Errorf("the newest: %+v", s.Last)
	}

	if err := os.WriteFile(newest, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(`{"backup": {"scheduled": false}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := status(); s.Scheduled || s.Last == nil || s.Last.Problem == "" || len(s.Last.Parts) != 0 {
		t.Errorf("off, an unreadable manifest: %+v %+v", s, s.Last)
	}
	if _, err := os.Stat(AuditPath(w.d.P)); err == nil {
		t.Error("backup.status wrote an audit line")
	}
	if op := Must("backup.status"); op.Write || op.Sensitive || !op.Root || op.CacheFor != time.Minute {
		t.Errorf("backup.status is a root's read the web keeps a minute: %+v", op)
	}
}
