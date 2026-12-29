package adminfiles_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
)

func TestNeverStartedAppliesKeepTheBackupHistory(t *testing.T) {
	r := newPlanRig(t)
	current := "Correct {{ISSUE_JSON}} after {{FEEDBACK}}.\n"
	r.put(r.w.Source, "run/correct.md", current)
	dir := adminfiles.BackupDir(r.w.Admin.Home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var history []string
	for i := 0; i < adminfiles.BackupsKept; i++ {
		stamp := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("20060102T150405.000Z")
		history = append(history, stamp)
		if err := os.WriteFile(filepath.Join(dir, "run-correct.md."+stamp), []byte("history "+stamp+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	r.w.Env.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	c := adminfiles.Change{Name: "run/correct", Override: []byte("Fix {{ISSUE_JSON}}: {{FEEDBACK}}.\n"), Base: r.defaults["run/correct"]}
	r.start, r.fail = false, errors.New("plugin check failed")
	for i := 0; i < 2*adminfiles.BackupsKept; i++ {
		if _, err := r.w.Apply(context.Background(), c, r.plan(c).Digest, adminfiles.Holder{}); err == nil {
			t.Fatal("applied")
		}
	}
	if got, _ := r.source("run/correct.md"); got != current {
		t.Fatalf("not put back: %q", got)
	}
	backups, err := r.w.Backups("run/correct")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != adminfiles.BackupsKept || backups[0].Stamp != history[len(history)-1] || backups[len(backups)-1].Stamp != history[0] {
		t.Fatalf("the history after applies that never started: %+v", backups)
	}

	r.start, r.fail = true, errors.New("a step failed")
	if res, err := r.w.Apply(context.Background(), c, r.plan(c).Digest, adminfiles.Holder{}); err == nil || res.Applied {
		t.Fatalf("apply: %v %+v", err, res)
	}
	backups, _ = r.w.Backups("run/correct")
	if len(backups) != adminfiles.BackupsKept || backups[len(backups)-1].Stamp != history[1] {
		t.Fatalf("after a started apply: %+v", backups)
	}
	if o, _, _ := r.w.ReadBackup("run/correct", backups[0].Stamp); string(o) != current {
		t.Errorf("the newest backup: %q", o)
	}
	r.fail = nil
	c2 := adminfiles.Change{Name: "run/correct", Override: []byte("Mend {{ISSUE_JSON}}: {{FEEDBACK}}.\n"), Base: r.defaults["run/correct"]}
	if res, err := r.w.Apply(context.Background(), c2, r.plan(c2).Digest, adminfiles.Holder{}); err != nil || !res.Applied {
		t.Fatalf("apply: %v %+v", err, res)
	}
	backups, _ = r.w.Backups("run/correct")
	if len(backups) != adminfiles.BackupsKept || backups[len(backups)-1].Stamp != history[2] {
		t.Fatalf("after an applied change: %+v", backups)
	}
}

func TestAChangeSkipsABackupLikeTheNewest(t *testing.T) {
	r := newPromptRig(t)
	h := r.hold("run/build")
	a := adminfiles.Change{Name: "run/build", Override: []byte("Build {{ISSUE_JSON}} a\n"), Base: r.defaults["run/build"]}
	count := func(want int, when string) {
		t.Helper()
		if got, _ := r.w.Backups("run/build"); len(got) != want {
			t.Fatalf("%s: %d backups, not %d", when, len(got), want)
		}
	}
	change := func(c adminfiles.Change) func() {
		t.Helper()
		undo, err := r.w.Change(h, c)
		if err != nil {
			t.Fatal(err)
		}
		return undo
	}
	change(a)
	count(0, "a first override")
	change(a)
	count(1, "a's backup")
	undo := change(a)
	count(1, "a again")
	undo()
	count(1, "the undo of a change that wrote no backup")
	older := adminfiles.Change{Name: "run/build", Override: a.Override, Base: []byte("an older default\n")}
	change(older)
	count(1, "the newest is a with its base already")
	undo = change(a)
	count(2, "a with another base")
	undo()
	count(1, "the undo of a change that wrote one")
	if tx, _ := r.w.Texts("run/build"); string(tx.Base) != "an older default\n" {
		t.Errorf("not put back: %q", tx.Base)
	}
}
