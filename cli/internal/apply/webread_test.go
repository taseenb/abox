package apply

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// WebReadModes opens agentd's status, ledger and trails to the group (0640); everything else stays.
func TestWebReadModesOpensOnlyWhatTheWebReads(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root, User: "abox", Home: root + "/home/abox"}
	state := p.Home + "/.local/state/abox"
	b := New(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: func(string) string { return "" },
		Now: time.Now}, p, false)
	if n, err := b.WebReadModes(); n != 0 || err != nil {
		t.Fatalf("no home: %d %v", n, err)
	}
	files := map[string]os.FileMode{
		"status.json": 0o600, "runs.jsonl": 0o600, "state.json": 0o600, "agentd.lock": 0o600, "logs/agentd.log": 0o600,
		"trails/20260101000000000-0a1b2c3d.jsonl": 0o600, "trails/20260101000000001-0a1b2c3d.jsonl": 0o640, "trails/notes.txt": 0o600,
		"trails/20260101000000000-0a1b2c3d.diff": 0o600,
	}
	for name, mode := range files {
		file := filepath.Join(state, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}\n"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "secret")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(state, "trails", "20260101000000002-0a1b2c3d.jsonl")); err != nil {
		t.Fatal(err)
	}
	n, err := b.WebReadModes()
	if err != nil || n != 4 {
		t.Fatalf("%d %v", n, err)
	}
	want := map[string]os.FileMode{"status.json": 0o640, "runs.jsonl": 0o640, "trails/20260101000000000-0a1b2c3d.jsonl": 0o640,
		"trails/20260101000000001-0a1b2c3d.jsonl": 0o640, "trails/20260101000000000-0a1b2c3d.diff": 0o640}
	for name := range files {
		info, err := os.Stat(filepath.Join(state, name))
		if err != nil {
			t.Fatal(err)
		}
		mode, ok := want[name]
		if !ok {
			mode = 0o600
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s: %o, want %o", name, info.Mode().Perm(), mode)
		}
	}
	if info, _ := os.Stat(outside); info.Mode().Perm() != 0o600 {
		t.Errorf("followed the link: %o", info.Mode().Perm())
	}
	if n, err := b.WebReadModes(); n != 0 || err != nil {
		t.Errorf("again: %d %v", n, err)
	}
}

// The walk finds what is readable, shallowest first, never what agentd shares, a link or behind an
// unsearchable directory; WebTighten removes group and other access.
func TestWebOverReadsFindsAnOldLayoutAndTightenFixesIt(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root, User: "abox", Group: "abox", Home: root + "/home/abox"}
	b := New(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: func(string) string { return "" },
		Now: time.Now}, p, false)
	if reads, err := b.WebOverReads(); len(reads.Paths) != 0 || err != nil {
		t.Fatalf("no home: %v %v", reads, err)
	}
	state := ".local/state/abox"
	dirs := map[string]os.FileMode{
		"": 0o750, ".local": 0o755, ".local/state": 0o755, state: 0o750, state + "/trails": 0o750, state + "/logs": 0o700,
		".config": 0o755, ".config/agentic": 0o755, "workspace": 0o750, "workspace/old__repo": 0o755, "workspace/old__repo/src": 0o755,
		".hindsight": 0o700,
	}
	files := map[string]os.FileMode{
		".bashrc": 0o644, ".profile": 0o644, ".config/agentic/settings": 0o644, "workspace/old__repo/README": 0o644,
		"workspace/old__repo/src/main.go": 0o664, "workspace/old__repo/private": 0o600,
		state + "/agentd.lock": 0o644, state + "/state.json": 0o600, state + "/status.json": 0o640, state + "/runs.jsonl": 0o644,
		state + "/trails/20260101000000000-0a1b2c3d.jsonl": 0o640, state + "/trails/20260101000000000-0a1b2c3d.diff": 0o640,
		state + "/logs/agentd.log": 0o644, ".hindsight/hindsight.env": 0o644,
	}
	for rel := range dirs {
		if err := os.MkdirAll(filepath.Join(p.Home, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for rel, mode := range files {
		if err := os.WriteFile(filepath.Join(p.Home, rel), []byte("x\n"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(p.Home, rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	for rel, mode := range dirs {
		if err := os.Chmod(filepath.Join(p.Home, rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.Home, ".link")); err != nil {
		t.Fatal(err)
	}
	reads, err := b.WebOverReads()
	if err != nil || reads.Cut {
		t.Fatalf("%v %v", reads, err)
	}
	var got []string
	for _, path := range reads.Paths {
		got = append(got, strings.TrimPrefix(path, p.Home+"/"))
	}
	want := []string{".bashrc", ".profile", ".config/agentic", "workspace/old__repo", ".config/agentic/settings", "workspace/old__repo/README",
		"workspace/old__repo/src", state + "/agentd.lock", "workspace/old__repo/src/main.go"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("found\n%v\nwant\n%v", got, want)
	}
	n, cut, err := b.WebTighten()
	if err != nil || cut || n != len(want) {
		t.Fatalf("tighten: %d %v %v", n, cut, err)
	}
	after := map[string]os.FileMode{".bashrc": 0o600, ".config/agentic": 0o711, ".config/agentic/settings": 0o600, state + "/agentd.lock": 0o600,
		"workspace/old__repo": 0o711, "workspace/old__repo/src/main.go": 0o600}
	for rel, mode := range after {
		if info, err := os.Stat(filepath.Join(p.Home, rel)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %o", rel, info, err, mode)
		}
	}
	for _, rel := range []string{state + "/status.json", state + "/trails/20260101000000000-0a1b2c3d.diff", ".config", ".local"} {
		if info, _ := os.Stat(filepath.Join(p.Home, rel)); info == nil || info.Mode().Perm()&0o040 == 0 {
			t.Errorf("%s lost its group read: %v", rel, info)
		}
	}
	if info, _ := os.Stat(outside); info.Mode().Perm() != 0o644 {
		t.Errorf("followed the link: %o", info.Mode().Perm())
	}
	if reads, err := b.WebOverReads(); len(reads.Paths) != 0 || err != nil {
		t.Errorf("after the fix: %v %v", reads.Paths, err)
	}
}

func TestWebOverReadsIsBounded(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root, User: "abox", Home: root + "/home/abox"}
	b := New(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: func(string) string { return "" },
		Now: time.Now}, p, false)
	dir := filepath.Join(p.Home, "workspace", "big")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < WebReadLimit+5; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reads, err := b.WebOverReads()
	if err != nil || !reads.Cut || len(reads.Paths) != WebReadLimit {
		t.Errorf("cut %v, %d paths, %v", reads.Cut, len(reads.Paths), err)
	}
	defer func(limit int) { WebWalkLimit = limit }(WebWalkLimit)
	WebWalkLimit = 100
	if reads, err = b.WebOverReads(); err != nil || !reads.Cut || len(reads.Paths) >= 100 {
		t.Errorf("walk bound: cut %v, %d paths, %v", reads.Cut, len(reads.Paths), err)
	}
}

// The bound counts findings: a tightened path is passed over, so the next doctor --fix goes on.
func TestASecondTightenGoesOnPastTheBound(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Root: root, User: "abox", Home: root + "/home/abox"}
	b := New(context.Background(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: func(string) string { return "" },
		Now: time.Now}, p, false)
	dir := filepath.Join(p.Home, "workspace", "big")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < WebReadLimit+5; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	n, cut, err := b.WebTighten()
	if err != nil || !cut || n != WebReadLimit {
		t.Fatalf("first: %d changed, cut %v, %v", n, cut, err)
	}
	if n, cut, err = b.WebTighten(); err != nil || cut || n != 6 {
		t.Fatalf("second: %d changed, cut %v, %v", n, cut, err)
	}
	if reads, err := b.WebOverReads(); err != nil || reads.Cut || len(reads.Paths) != 0 {
		t.Errorf("after: %+v %v", reads, err)
	}
}
