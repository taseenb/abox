package flow

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func testEnv(root string) *Env {
	vars := map[string]string{"ABOX_ROOT": root}
	return &Env{Session: sys.Session{Getenv: func(k string) string { return vars[k] }, FS: sys.OSFS{NoSync: true}}}
}

func testPaths(t *testing.T, e *Env) box.Paths {
	t.Helper()
	p, err := box.PathsFromEnv(e.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Without its executable a flow names the installed binary.
func TestSelfFallsBackToTheInstalledBinary(t *testing.T) {
	e := testEnv(t.TempDir())
	p := testPaths(t, e)
	installed := filepath.Join(p.Bin, "abox")
	if got := e.Self(p); got != installed {
		t.Errorf("no Executable: %s", got)
	}
	e.Executable = func() (string, error) { return "", errors.New("no /proc") }
	if got := e.Self(p); got != installed {
		t.Errorf("an Executable that cannot tell: %s", got)
	}
	e.Executable = func() (string, error) { return "/tmp/abox", nil }
	if got := e.Self(p); got != "/tmp/abox" {
		t.Errorf("this binary: %s", got)
	}
}

// An Env without IsRoot is not root: its writes write no audit line.
func TestAnEnvWithoutIsRootIsNotRoot(t *testing.T) {
	e := testEnv(t.TempDir())
	e.Now = time.Now
	wrote := false
	e.AuditWrite = func(context.Context, *Env, string, map[string]any, error, time.Duration) { wrote = true }
	if err := e.Audited(context.Background(), "config.apply", nil, func() error { return nil }); err != nil || wrote {
		t.Fatalf("err %v, a line written: %v", err, wrote)
	}
	e.IsRoot = func() bool { return true }
	if err := e.Audited(context.Background(), "config.apply", nil, func() error { return nil }); err != nil || !wrote {
		t.Fatalf("err %v, as root a line written: %v", err, wrote)
	}
}
