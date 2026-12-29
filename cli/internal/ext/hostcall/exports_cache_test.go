package hostcall

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// ownerFS reports every Lstat'ed file as uid's (a non-root test cannot make root's files).
type ownerFS struct {
	sys.OSFS
	uid uint32
}

type ownerInfo struct {
	fs.FileInfo
	uid uint32
}

func (o ownerInfo) Sys() any { return &syscall.Stat_t{Uid: o.uid} }

func (o ownerFS) Lstat(name string) (fs.FileInfo, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	return ownerInfo{info, o.uid}, nil
}

func exportsCall() Call { return Call{Ext: "stub", Export: KindExports, Kind: KindExports} }

func exportsHost(tree, dir string, exec Executor, euid int, files sys.FS) *Host {
	return &Host{FS: files, Getenv: func(string) string { return "" }, Exec: exec, Tree: tree, ExportsDir: dir,
		Euid: func() int { return euid }}
}

// Export names are kept for root in root's 0700 folder: a second Host asks no Node; a changed folder asks again and
// replaces it; a foreign folder, a non-root caller or a non-list answer are not trusted.
func TestTheExportNamesAreKeptForRootAcrossCommands(t *testing.T) {
	ctx := context.Background()
	answer := `{"result":["catalog","render"]}`
	h0, extDir := testHost(t, &countingExec{}, "")
	tree := h0.Tree
	state := t.TempDir()
	dir := filepath.Join(state, "hostcall-exports")
	root := ownerFS{uid: 0}

	first := &countingExec{out: answer}
	if out, err := exportsHost(tree, dir, first, 0, root).Call(ctx, exportsCall()); err != nil || string(out) != `["catalog","render"]` {
		t.Fatalf("the first: %q, %v", out, err)
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the folder: %v, %v", info, err)
	}
	second := &countingExec{out: answer}
	if out, err := exportsHost(tree, dir, second, 0, root).Call(ctx, exportsCall()); err != nil || string(out) != `["catalog","render"]` || second.runs != 0 {
		t.Errorf("the second Host: %q, %v, ran %d", out, err, second.runs)
	}

	if err := os.WriteFile(filepath.Join(extDir, "main.ts"), []byte("export const render = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed := &countingExec{out: `{"result":["render"]}`}
	if out, _ := exportsHost(tree, dir, changed, 0, root).Call(ctx, exportsCall()); string(out) != `["render"]` || changed.runs != 1 {
		t.Errorf("a changed folder: %q, ran %d", out, changed.runs)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the older answer stays: %v", entries)
	}

	for name, h := range map[string]*Host{
		"not root's":     exportsHost(tree, dir, nil, 0, ownerFS{uid: 1000}),
		"a non-root run": exportsHost(tree, dir, nil, 1000, root),
	} {
		exec := &countingExec{out: answer}
		h.Exec = exec
		if _, _ = h.Call(ctx, exportsCall()); exec.runs != 1 {
			t.Errorf("%s: ran %d", name, exec.runs)
		}
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if exec := (&countingExec{out: answer}); func() int { _, _ = exportsHost(tree, dir, exec, 0, root).Call(ctx, exportsCall()); return exec.runs }() != 1 {
		t.Error("a folder of mode 0755 was trusted")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(dir, e.Name()), []byte(`{"files":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if exec := (&countingExec{out: answer}); func() int { _, _ = exportsHost(tree, dir, exec, 0, root).Call(ctx, exportsCall()); return exec.runs }() != 1 {
		t.Error("a kept answer that is no list of names was trusted")
	}

	other := filepath.Join(t.TempDir(), "hostcall-exports")
	if _, _ = exportsHost(tree, other, &countingExec{out: answer}, 1000, root).Call(ctx, exportsCall()); func() bool { _, err := os.Lstat(other); return err == nil }() {
		t.Error("a non-root run made the folder")
	}
}
