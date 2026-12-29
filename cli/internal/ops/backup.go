package ops

import (
	"context"
	"path/filepath"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
)

// The newest whole-box archive and whether the nightly backup is on: a root read, neither sensitive nor audited.

func init() {
	register(&Op{Name: "backup.status", Root: true, Timeout: 30 * time.Second, CacheFor: time.Minute, Decode: strict[NoArgs],
		Run: typed(backupStatus)})
}

type BackupStatus struct {
	Scheduled bool        `json:"scheduled"`
	Dir       string      `json:"dir"`
	Last      *BackupLast `json:"last"`
}

// BackupLast: AgeH in whole hours, as the doctor reads it; Problem: why the manifest could not be read.
type BackupLast struct {
	Name    string   `json:"name"`
	At      string   `json:"at"`
	AgeH    int64    `json:"age_h"`
	Bytes   int64    `json:"bytes"`
	Parts   []string `json:"parts"`
	Problem string   `json:"problem,omitempty"`
}

func backupStatus(_ context.Context, d Deps, _ NoArgs) (*BackupStatus, error) {
	dir := box.BackupsDir(d.P)
	out := &BackupStatus{Scheduled: apply.ReadConfig(d.S.FS, d.P.ConfigDeployed).BackupScheduled(), Dir: dir}
	path := backup.Newest(dir, backup.BoxPrefix)
	info, err := d.S.FS.Lstat(path)
	if path == "" || err != nil {
		return out, nil
	}
	last := &BackupLast{Name: filepath.Base(path), Bytes: info.Size(), Parts: []string{},
		At: info.ModTime().UTC().Format(time.RFC3339), AgeH: max(0, (d.S.Now().Unix()-info.ModTime().Unix())/3600)}
	if m, err := backup.Peek(path); err != nil {
		last.Problem = err.Error()
	} else {
		for _, p := range m.Parts {
			last.Parts = append(last.Parts, p.Name)
		}
	}
	out.Last = last
	return out, nil
}
