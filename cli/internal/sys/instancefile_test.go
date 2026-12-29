package sys_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

const fixedID = "0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6"

func instanceFile(t *testing.T) *sys.InstanceFile {
	t.Helper()
	return &sys.InstanceFile{FS: sys.OSFS{NoSync: true}, Path: filepath.Join(t.TempDir(), "etc", "abox", "instance.json")}
}

func newID(id string) func() (string, error) { return func() (string, error) { return id, nil } }

// Init makes the folder and the file (0644); again, it keeps the install id and created_at, and renews a foreign id.
func TestInstanceFileInit(t *testing.T) {
	f := instanceFile(t)
	if err := f.Init("tester", "/home/tester", "t1", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.Path)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", info, err)
	}
	in, err := f.Read()
	if err != nil || !in.Valid() || in.InstallID != fixedID || in.CreatedAt != "t1" || in.Admin.Name != "tester" {
		t.Fatalf("%+v %v", in, err)
	}
	if err := f.Edit(func(in *box.Instance) error { in.AddUnit("abox-agentd.service"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := f.Init("tester", "/home/tester", "t2", func() (string, error) { return "", errors.New("must not be asked") }); err != nil {
		t.Fatal(err)
	}
	in, _ = f.Read()
	if in.InstallID != fixedID || in.CreatedAt != "t1" || in.UpdatedAt != "t2" || len(in.Units) != 1 {
		t.Errorf("init again: %+v", in)
	}
	if err := f.Edit(func(in *box.Instance) error { in.InstallID = "not-an-id"; return nil }); err != nil {
		t.Fatal(err)
	}
	other := "1b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6"
	if err := f.Init("tester", "/home/tester", "t3", newID(other)); err != nil {
		t.Fatal(err)
	}
	if in, _ = f.Read(); in.InstallID != other {
		t.Errorf("a bad id kept: %q", in.InstallID)
	}
	if err := os.WriteFile(f.Path, []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.Init("tester", "/home/tester", "t4", newID(fixedID)); err == nil {
		t.Error("a file that is no manifest was overwritten")
	}
	// a manifest of another schema is refused in the install's words, the file unchanged
	other2 := `{"schema":"abox/instance@2","schema_version":1}` + "\n"
	if err := os.WriteFile(f.Path, []byte(other2), 0o644); err != nil {
		t.Fatal(err)
	}
	want := f.Path + " is not a valid abox/instance@1 file, so abox does not overwrite it. Move it aside and run the command again"
	if err := f.Init("tester", "/home/tester", "t5", newID(fixedID)); err == nil || err.Error() != want {
		t.Errorf("another schema: %v", err)
	}
	if data, _ := os.ReadFile(f.Path); string(data) != other2 {
		t.Errorf("another schema rewritten: %s", data)
	}
}

// Edit: no file, no change; a file that does not decode, or is not abox/instance@1, is an error and stays as it was.
func TestInstanceFileEdit(t *testing.T) {
	f := instanceFile(t)
	touch := func(in *box.Instance) error { in.AddPath("/x", "dir"); return nil }
	if err := f.Edit(touch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatalf("an edit made %s: %v", f.Path, err)
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"schema":"other"}`, `{"schema":"abox/instance@1","schema_version":1,"units":"x"}`, `not json`} {
		if err := os.WriteFile(f.Path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := f.Edit(touch); err == nil || !strings.Contains(err.Error(), f.Path) {
			t.Errorf("%s: %v", bad, err)
		}
		if data, _ := os.ReadFile(f.Path); string(data) != bad {
			t.Errorf("%s became %s", bad, data)
		}
	}
	if err := os.WriteFile(f.Path, []byte(`{"schema":"abox/instance@1","schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Edit(func(*box.Instance) error { return errors.New("no") }); err == nil {
		t.Error("the change's error was lost")
	}
	if err := f.Edit(touch); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(f.Path); info.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", info.Mode())
	}
	if in, err := f.Read(); err != nil || len(in.Paths) != 1 {
		t.Errorf("%+v %v", in, err)
	}
}

// A link at the manifest's path is replaced by the file, never written through.
func TestInstanceFileReplacesALink(t *testing.T) {
	f := instanceFile(t)
	if err := f.Init("tester", "/home/tester", "t", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	data, _ := os.ReadFile(f.Path)
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.Path); err != nil {
		t.Fatal(err)
	}
	if err := f.Edit(func(in *box.Instance) error { in.AddPath("/opt/abox", "tree"); return nil }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(f.Path); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the link was not replaced by the file: %v %v", info, err)
	}
	if after, _ := os.ReadFile(target); string(after) != string(data) {
		t.Error("the write went through the link")
	}
}

// countFS counts the reads and the writes of the files it serves.
type countFS struct {
	sys.FS
	reads, writes int
}

func (c *countFS) ReadFile(path string) ([]byte, error) { c.reads++; return c.FS.ReadFile(path) }

func (c *countFS) WriteFileAs(path string, data []byte, mode os.FileMode, uid, gid int) error {
	c.writes++
	return c.FS.WriteFileAs(path, data, mode, uid, gid)
}

func addUnit(u string) func(in *box.Instance) error {
	return func(in *box.Instance) error { in.AddUnit(u); return nil }
}

// The held document: read once for two edits, no write for a no-op; another writer's change is read again.
func TestInstanceFileHoldsTheDocument(t *testing.T) {
	c := &countFS{FS: sys.OSFS{NoSync: true}}
	f := instanceFile(t)
	f.FS = c
	if err := f.Init("tester", "/home/tester", "t", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	c.reads, c.writes = 0, 0
	for _, p := range []string{"u-a", "u-b"} {
		if err := f.Edit(addUnit(p)); err != nil {
			t.Fatal(err)
		}
	}
	if c.reads != 0 || c.writes != 2 {
		t.Errorf("two edits after the init: %d reads, %d writes", c.reads, c.writes)
	}
	if err := f.Edit(addUnit("u-a")); err != nil || c.writes != 2 {
		t.Errorf("an edit that changes nothing wrote: %d writes, %v", c.writes, err)
	}

	other := &sys.InstanceFile{FS: sys.OSFS{NoSync: true}, Path: f.Path}
	if err := other.Edit(addUnit("u-other")); err != nil {
		t.Fatal(err)
	}
	if err := f.Edit(addUnit("u-c")); err != nil {
		t.Fatal(err)
	}
	if in, _ := f.Read(); !slices.Equal(in.Units, []string{"u-a", "u-b", "u-c", "u-other"}) {
		t.Errorf("another store's write lost: %q", in.Units)
	}

	// in place, the same file (its inode): a longer text, then one of the same size with another time
	for _, c := range []struct{ old, new string }{{"u-c", "u-hand-edited"}, {"u-a", "u-z"}} {
		if err := f.Edit(addUnit("u-e")); err != nil {
			t.Fatal(err)
		}
		before, _ := os.Stat(f.Path)
		data, _ := os.ReadFile(f.Path)
		edited := strings.Replace(string(data), `"`+c.old+`"`, `"`+c.new+`"`, 1)
		h, err := os.OpenFile(f.Path, os.O_RDWR|os.O_TRUNC, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.WriteString(edited); err != nil {
			t.Fatal(err)
		}
		_ = h.Close()
		if err := os.Chtimes(f.Path, before.ModTime(), before.ModTime().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.Stat(f.Path); !os.SameFile(before, after) {
			t.Fatal("not a change in place")
		}
		if err := f.Edit(addUnit("f" + c.new)); err != nil {
			t.Fatal(err)
		}
		in, _ := f.Read()
		got := in.Units
		if !slices.Contains(got, c.new) || slices.Contains(got, c.old) || !slices.Contains(got, "f"+c.new) {
			t.Errorf("a change in place lost: %q", got)
		}
	}
}

// The held identity is the file's, its size and its time: each change is seen.
func TestInstanceFileSeesASizeOrAnotherFileAtTheHeldTime(t *testing.T) {
	f := instanceFile(t)
	if err := f.Init("tester", "/home/tester", "t", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	if err := f.Edit(addUnit("u-a")); err != nil {
		t.Fatal(err)
	}
	held, _ := os.Lstat(f.Path)
	data, _ := os.ReadFile(f.Path)
	// in place, longer, the time set back
	h, err := os.OpenFile(f.Path, os.O_RDWR|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WriteString(strings.Replace(string(data), `"u-a"`, `"u-longer"`, 1)); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if err := os.Chtimes(f.Path, held.ModTime(), held.ModTime()); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Lstat(f.Path); !os.SameFile(held, after) || !after.ModTime().Equal(held.ModTime()) {
		t.Fatal("not a change in place at the held time")
	}
	if err := f.Edit(addUnit("u-b")); err != nil {
		t.Fatal(err)
	}
	if in, _ := f.Read(); !slices.Equal(in.Units, []string{"u-b", "u-longer"}) {
		t.Errorf("a longer change at the held time lost: %q", in.Units)
	}

	// another file, the same length, renamed over the path at the held time
	held, _ = os.Lstat(f.Path)
	data, _ = os.ReadFile(f.Path)
	other := f.Path + ".other"
	if err := os.WriteFile(other, []byte(strings.Replace(string(data), `"u-b"`, `"u-c"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, held.ModTime(), held.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, f.Path); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Lstat(f.Path); os.SameFile(held, after) || after.Size() != held.Size() || !after.ModTime().Equal(held.ModTime()) {
		t.Fatal("not another file of the same length at the held time")
	}
	if err := f.Edit(addUnit("u-d")); err != nil {
		t.Fatal(err)
	}
	if in, _ := f.Read(); !slices.Equal(in.Units, []string{"u-c", "u-d", "u-longer"}) {
		t.Errorf("another file at the held time lost: %q", in.Units)
	}
}

// ownerlessFS writes every file as the writer's own (a test is not root): asked for root's, it leaves the owner.
type ownerlessFS struct{ countFS }

func (c *ownerlessFS) WriteFileAs(path string, data []byte, mode os.FileMode, _, _ int) error {
	return c.countFS.WriteFileAs(path, data, mode, -1, -1)
}

// With Owners, a file that is not root's is written again though its bytes are the same.
func TestInstanceFileRewritesAFileThatIsNotRoots(t *testing.T) {
	c := &ownerlessFS{countFS{FS: sys.OSFS{NoSync: true}}}
	f := instanceFile(t)
	f.FS, f.Owners = c, true
	if err := f.Init("tester", "/home/tester", "t", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	if uid, _, ok := sys.FileOwner(mustLstat(t, f.Path)); !ok || uid == 0 {
		t.Skip("the test runs as root: every file is root's")
	}
	c.writes = 0
	for range 2 {
		if err := f.Edit(addUnit("u-a")); err != nil {
			t.Fatal(err)
		}
	}
	if c.writes != 2 {
		t.Errorf("the same edit twice on a file not root's: %d writes, want 2", c.writes)
	}
}

func mustLstat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// A change that fails leaves nothing held: the next edit reads the file again.
func TestInstanceFileForgetsAFailedChange(t *testing.T) {
	c := &countFS{FS: sys.OSFS{NoSync: true}}
	f := instanceFile(t)
	f.FS = c
	if err := f.Init("tester", "/home/tester", "t", newID(fixedID)); err != nil {
		t.Fatal(err)
	}
	half := func(in *box.Instance) error { in.AddPath("/half", "dir"); return errors.New("no") }
	if err := f.Edit(half); err == nil {
		t.Fatal("the change's error was lost")
	}
	if err := f.Edit(func(in *box.Instance) error { in.AddPath("/whole", "dir"); return nil }); err != nil {
		t.Fatal(err)
	}
	in, _ := f.Read()
	if len(in.Paths) != 1 || in.Paths[0].Path != "/whole" {
		t.Errorf("the failed change was written: %+v", in.Paths)
	}
}
