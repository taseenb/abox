package config_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *world) trail() [][3]any {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	var out [][3]any
	for _, l := range clitest.AuditLines(w.t, ops.AuditPath(p)) {
		if l.Via != ops.ViaCLI || l.Actor.User != "tester" {
			w.t.Errorf("line %+v: via or actor", l)
		}
		out = append(out, [3]any{l.Op, l.Outcome, l.Args})
	}
	return out
}

// One audit line per writing sync; none for a dry run or a decline; a refused edit's apply is config.apply's.
func TestASyncWritesTheAuditTrail(t *testing.T) {
	w := syncWorld(t)
	w.h.Env.AuditWrite = ops.AuditWrite
	w.write(w.src, []byte(strings.Replace(w.read(w.src), `"prefix": "/abox"`, `"prefix": "/here"`, 1)), 0o600)
	if code, _, errOut := w.run("config", "sync", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d %s", code, errOut)
	}
	w.h.Env.InTTY = true
	w.h.Prompt.Answers = []string{"n"}
	if code, _, _ := w.run("config", "sync"); code != 1 {
		t.Fatalf("declined: exit %d", code)
	}
	w.h.Env.InTTY = false
	if got := w.trail(); len(got) != 0 {
		t.Fatalf("a line of no write: %v", got)
	}
	if code, _, errOut := w.run("config", "sync", "--yes"); code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	held, err := sys.AcquireApplyLock(context.Background(), filepath.Join(w.root, "etc", "abox"), func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := engine.ApplyLockWait
	engine.ApplyLockWait = 300 * time.Millisecond
	defer func() { engine.ApplyLockWait = old }()
	if started, err := adminfiles.ApplyEdit(context.Background(), &w.h.Env.Env, false, "not applied"); started || err == nil {
		t.Fatalf("started %v, err %v", started, err)
	}
	held.Release()
	want := [][3]any{
		{"config.write", "ok", map[string]any{"put": "config.json", "remove": ""}},
		{"config.apply", "refused", map[string]any{}},
	}
	if got := w.trail(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the trail:\n got %v\nwant %v", got, want)
	}
}
