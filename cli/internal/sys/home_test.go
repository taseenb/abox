package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Root never follows a planted link: a link out fails, its target unchanged; a link at a file's path is replaced.
func TestHomeNeverFollowsALinkOut(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	victim := filepath.Join(base, "victim")
	for _, d := range []string{home, victim} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, filepath.Join(home, ".hindsight")); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHome(home, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.EnsureDir(filepath.Join(home, ".hindsight"), 0o700); err == nil || !strings.Contains(err.Error(), "refusing to manage a symbolic link") {
		t.Errorf("a link at a directory: %v", err)
	}
	if err := h.WriteFile(filepath.Join(home, ".hindsight", "coding-agent.json"), []byte("{}\n"), 0o600); err == nil {
		t.Error("a file was written through a link out of the home")
	}
	if _, err := h.ReadFile(filepath.Join(home, ".hindsight", "x")); err == nil {
		t.Error("a file was read through a link out of the home")
	}
	if info, _ := os.Stat(victim); info.Mode().Perm() != 0o755 {
		t.Errorf("the target changed: %v", info.Mode())
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 0 {
		t.Errorf("written into the target: %v", entries)
	}

	if err := os.MkdirAll(filepath.Join(home, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(victim, "f"), filepath.Join(home, "d", "f")); err != nil {
		t.Fatal(err)
	}
	if err := h.WriteFile(filepath.Join(home, "d", "f"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(home, "d", "f")); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o640 {
		t.Errorf("%v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(victim, "f")); err == nil {
		t.Error("written through the link")
	}
	if err := h.EnsureDir(filepath.Join(home, "a", "b"), 0o700); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(home, "a", "b")); info.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", info.Mode())
	}
	if err := h.EnsureDir(filepath.Join(base, "elsewhere"), 0o700); err == nil {
		t.Error("a path outside the home")
	}
	if err := h.WriteFile(filepath.Join(home, "missing", "f"), nil, 0o600); err == nil || !strings.Contains(err.Error(), "is missing. Apply the manifest first") {
		t.Errorf("%v", err)
	}
}

// DiskUsage is `du -sk`: 512-byte blocks, a hard link counted once, rounded up to KiB, no link followed.
func TestHomeDiskUsageIsDuSk(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	trails := filepath.Join(home, "trails")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(trails, "run"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, n int) {
		if err := os.WriteFile(path, []byte(strings.Repeat("x", n)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(trails, "a.jsonl"), 100_000)
	write(filepath.Join(trails, "run", "b.jsonl"), 5_000)
	write(filepath.Join(outside, "big"), 3<<20)
	if err := os.Link(filepath.Join(trails, "a.jsonl"), filepath.Join(trails, "run", "a-again.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(trails, "out")); err != nil {
		t.Fatal(err)
	}
	var blocks int64
	for _, p := range []string{trails, filepath.Join(trails, "run"), filepath.Join(trails, "a.jsonl"), filepath.Join(trails, "run", "b.jsonl"), filepath.Join(trails, "out")} {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		n, ok := FileBlocks(info)
		if !ok {
			t.Skip("no block counts on this platform")
		}
		blocks += n
	}
	h, err := OpenHome(home, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	got, ok := h.DiskUsage(trails)
	if want := (blocks*512 + 1023) / 1024; !ok || got != want {
		t.Errorf("DiskUsage = %d, %v; want %d KiB", got, ok, want)
	}
	if got >= 3<<10 {
		t.Errorf("the link out of the home was followed: %d KiB", got)
	}
	if _, ok := h.DiskUsage(filepath.Join(home, "missing")); ok {
		t.Error("a missing tree was measured")
	}
	if _, ok := h.DiskUsage(outside); ok {
		t.Error("a path outside the home was measured")
	}
}

// ReadRegularTail reads from the end a block at a time until enough says it suffices; ErrTooLarge past the limit.
func TestReadRegularTailReadsFromTheEndUntilEnough(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, fmt.Sprintf("line %03d", i))
	}
	file := filepath.Join(home, "ledger")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHome(home, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var blocks int
	tail, err := h.ReadRegularTail(file, 16, 1<<20, func(block []byte) bool {
		blocks++
		if len(block) > 16 {
			t.Errorf("a block of %d bytes", len(block))
		}
		return strings.Contains(string(block), "line 090")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(tail), "line 0") || !strings.HasSuffix(string(tail), "line 099\n") ||
		!strings.Contains(string(tail), "line 090\n") || strings.Contains(string(tail), "line 085") {
		t.Fatalf("the tail %q", tail)
	}
	if blocks > 6 {
		t.Errorf("%d blocks read for 10 lines of 9 bytes", blocks)
	}
	all, err := h.ReadRegularTail(file, 16, 1<<20, func([]byte) bool { return false })
	if err != nil || string(all) != strings.Join(lines, "\n")+"\n" {
		t.Fatalf("the whole file: %v %q", err, all)
	}
	if _, err := h.ReadRegularTail(file, 16, 100, func([]byte) bool { return false }); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("past the limit: %v", err)
	}
	if _, err := h.ReadRegularTail(file, 16, 100, func(b []byte) bool { return strings.Contains(string(b), "line 095") }); err != nil {
		t.Fatalf("enough within the limit: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := h.ReadRegularTail(filepath.Join(home, "empty"), 16, 100, func([]byte) bool { return false }); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %q", err, got)
	}
	if err := os.Symlink(file, filepath.Join(base, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "out"), filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReadRegularTail(filepath.Join(home, "link"), 16, 100, func([]byte) bool { return false }); err == nil {
		t.Fatal("read through a link out of the home")
	}
	if err := syscall.Mkfifo(filepath.Join(home, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReadRegularTail(filepath.Join(home, "fifo"), 16, 100, func([]byte) bool { return false }); err == nil ||
		!strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a pipe: %v", err)
	}
}
