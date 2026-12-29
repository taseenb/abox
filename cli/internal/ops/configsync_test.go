package ops

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

func writeFile(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// config.state lists the deployed set; after config.write the record is the deployed set and a change shows.
func TestConfigStateListsTheDeployedSetAndWriteBacksUpFirst(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	etc := filepath.Dir(w.d.P.ConfigDeployed)
	writeFile(t, filepath.Join(etc, "prompts", "run", "triage.md"), "triage\n")
	writeFile(t, filepath.Join(etc, "opencode-admin", "agent", "mine.md"), "mine\n")
	deployed, _ := os.ReadFile(w.d.P.ConfigDeployed)

	res, err := Do(context.Background(), w.d, Must("config.state"), ConfigStateArgs{Files: true})
	if err != nil {
		t.Fatal(err)
	}
	st := res.(*ConfigSyncState)
	want := syncstate.Manifest{"config.json": syncstate.Hash(deployed), "prompts/run/triage.md": syncstate.Hash([]byte("triage\n")),
		"opencode/agent/mine.md": syncstate.Hash([]byte("mine\n"))}
	if st.Digest != want.Digest() || len(st.Files) != 3 || st.Synced != nil || string(st.Content["prompts/run/triage.md"]) != "triage\n" {
		t.Fatalf("the state: %+v", st)
	}

	before := w.adminText()
	if _, err := Do(context.Background(), w.d, Must("config.write"), ConfigWriteArgs{Digest: "0", Put: map[string][]byte{"config.json": []byte(adminAfter)}}); err == nil {
		t.Fatal("a stale digest was written")
	}
	if w.adminText() != before || len(f.sources) != 0 {
		t.Fatal("a refused write changed the admin's file or applied")
	}
	for _, bad := range []ConfigWriteArgs{{Put: map[string][]byte{"../x": nil}}, {Remove: []string{"config.json"}},
		{Put: map[string][]byte{"prompts/../../etc": nil}}} {
		if _, err := Do(context.Background(), w.d, Must("config.write"), bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}

	out, err := Do(context.Background(), w.d, Must("config.write"), ConfigWriteArgs{Digest: st.Digest,
		Put: map[string][]byte{"config.json": []byte(adminAfter), "prompts/run/build.md": []byte("build\n")}})
	if err != nil {
		t.Fatal(err)
	}
	written := out.(*ConfigWritten)
	if !written.Applied || len(f.sources) != 1 || w.adminText() != adminAfter || written.Backup == "" {
		t.Fatalf("the write: %+v, %q", written, w.adminText())
	}
	if kept, _ := os.ReadFile(filepath.Join(written.Backup, "admin", "config.json")); string(kept) != before {
		t.Fatalf("the admin's copy kept: %q", kept)
	}
	if kept, _ := os.ReadFile(filepath.Join(written.Backup, "box", "config.json")); string(kept) != string(deployed) {
		t.Fatalf("the deployed copy kept: %q", kept)
	}
	if data, _ := os.ReadFile(filepath.Join(w.root, "home", "tester", ".abox", "prompts", "run", "build.md")); string(data) != "build\n" {
		t.Fatalf("the prompt written: %q", data)
	}

	// the record is the deployed set (the fake apply deploys nothing): a change on the box since shows
	// (a configuration that still names the harness: with none, its admin tree is not the box's)
	writeFile(t, w.d.P.ConfigDeployed, "{\"extensions\": {\"opencode\": {}}}\n")
	res, _ = Do(context.Background(), w.d, Must("config.state"), ConfigStateArgs{})
	st = res.(*ConfigSyncState)
	if st.Synced == nil || len(st.Changed) != 1 || st.Changed[0] != "config.json" || st.Content != nil {
		t.Fatalf("after a change on the box: %+v", st)
	}
	if _, err := os.Stat(configsync.BoxStateFile(w.d.P)); err != nil {
		t.Fatal(err)
	}
}

// A failed apply that never started puts the admin's files back.
func TestAConfigWriteWhoseApplyNeverStartedPutsTheFilesBack(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{err: os.ErrInvalid}).on(w)
	before := w.adminText()
	if _, err := Do(context.Background(), w.d, Must("config.write"), ConfigWriteArgs{Put: map[string][]byte{"config.json": []byte(adminAfter),
		"prompts/run/build.md": []byte("build\n")}}); err == nil {
		t.Fatal("a failed apply answered success")
	}
	if w.adminText() != before {
		t.Fatalf("the admin's file: %q", w.adminText())
	}
	if _, err := os.Stat(filepath.Join(w.root, "home", "tester", ".abox", "prompts", "run", "build.md")); !os.IsNotExist(err) {
		t.Fatalf("a new prompt stayed: %v", err)
	}
	if _, err := os.Stat(configsync.BoxStateFile(w.d.P)); !os.IsNotExist(err) {
		t.Fatal("a failed write recorded a sync")
	}
}

// A link in the admin's ~/.abox is never followed as root: nothing outside is read, written or removed.
func TestAConfigWriteFollowsNoLinkInTheAdminsHome(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	outside := filepath.Join(w.root, "outside")
	writeFile(t, filepath.Join(outside, "build.md"), "keep me\n")
	prompts := filepath.Join(w.root, "home", "tester", ".abox", "prompts")
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(prompts, "run")); err != nil {
		t.Fatal(err)
	}
	for _, args := range []ConfigWriteArgs{{Remove: []string{"prompts/run/build.md"}},
		{Put: map[string][]byte{"prompts/run/build.md": []byte("new\n")}}} {
		out, err := Do(context.Background(), w.d, Must("config.write"), args)
		if err == nil {
			t.Errorf("%+v went through a link: %+v", args, out)
		}
		if data, _ := os.ReadFile(filepath.Join(outside, "build.md")); string(data) != "keep me\n" {
			t.Fatalf("the file outside the home: %q", data)
		}
		if out, ok := out.(*ConfigWritten); ok && out.Backup != "" {
			if _, err := os.Stat(filepath.Join(out.Backup, "admin", "prompts", "run", "build.md")); err == nil {
				t.Fatal("the file outside the home was read into the backup")
			}
		}
	}
}

// The state a client pulls carries the admin's tree on the box where it differs from the deployed copy.
func TestConfigStateCarriesTheAdminsChangesNotApplied(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	etc := filepath.Dir(w.d.P.ConfigDeployed)
	writeFile(t, filepath.Join(etc, "prompts", "run", "triage.md"), "triage\n")
	home := filepath.Join(w.root, "home", "tester", ".abox")
	writeFile(t, filepath.Join(home, "prompts", "run", "build.md"), "build\n")
	res, err := Do(context.Background(), w.d, Must("config.state"), ConfigStateArgs{Files: true})
	if err != nil {
		t.Fatal(err)
	}
	st := res.(*ConfigSyncState)
	admin, _ := os.ReadFile(w.adminFile())
	if st.AdminFiles == nil || st.AdminFiles["prompts/run/build.md"] == "" || st.AdminFiles["prompts/run/triage.md"] != "" ||
		st.AdminFiles["config.json"] != syncstate.Hash(admin) || string(st.AdminContent["prompts/run/build.md"]) != "build\n" {
		t.Fatalf("the admin's tree: %+v %v", st.AdminFiles, st.AdminContent)
	}
	if _, ok := st.Files["prompts/run/build.md"]; ok {
		t.Fatal("the deployed set holds a file not applied")
	}
}

// A config write that waits out another's apply lock is the conflict and lets go of the admin's file too: once the
// lock is free, the next write runs at once.
func TestAConfigWriteRefusedByTheApplyLockLetsGoOfTheAdminsFile(t *testing.T) {
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	lock, err := sys.AcquireApplyLock(context.Background(), w.d.P.Etc, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := engine.ApplyLockWait
	engine.ApplyLockWait = 300 * time.Millisecond
	defer func() { engine.ApplyLockWait = old }()
	// no collection meanwhile: a file left held would be let go by its finalizer, not by the op
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	write := ConfigWriteArgs{Put: map[string][]byte{"config.json": []byte(adminAfter)}}
	_, err = Do(context.Background(), w.d, Must("config.write"), write)
	if KindOf(err) != KindConflict || !strings.Contains(err.Error(), "is changing this box") {
		t.Fatalf("under another's apply lock: %v", err)
	}
	lock.Release()
	if _, err := Do(context.Background(), w.d, Must("config.write"), write); err != nil {
		t.Fatalf("after the lock was let go: %v", err)
	}
	if len(f.sources) != 1 || w.adminText() != adminAfter {
		t.Fatalf("the write after the lock: %d applies, %q", len(f.sources), w.adminText())
	}
}
