package config_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cmds/config"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/syncstate"
)

// syncWorld: a box whose fake apply deploys the admin's files as they are (the replay goldens run the real one).
func syncWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.reset(map[string]string{"SUDO_USER": "tester"})
	t.Cleanup(config.SetApplyStep(func(_ context.Context, b *apply.Box, source string) error {
		b.Started = true
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err := os.WriteFile(b.P.ConfigDeployed, data, 0o644); err != nil {
			return err
		}
		from, to := filepath.Join(w.home, ".abox", "opencode"), filepath.Join(w.root, "etc", "abox", "opencode-admin")
		if _, err := os.Stat(from); err != nil {
			return nil
		}
		return filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(from, p)
			w.write(filepath.Join(to, rel), w.readBytes(p), 0o644)
			return nil
		})
	}))
	return w
}

func (w *world) readBytes(path string) []byte {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return data
}

func (w *world) paths() box.Paths {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) record() {
	w.t.Helper()
	p := w.paths()
	m, _, err := configsync.BoxTree(p, "opencode").Read(w.h.Env.FS, false)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := syncstate.Save(w.h.Env.FS, configsync.BoxStateFile(p), m); err != nil {
		w.t.Fatal(err)
	}
	w.write(configsync.BoxBaseFile(p), w.readBytes(p.ConfigDeployed), 0o600)
}

func (w *world) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

// A box-side change since the last sync (web UI, model set) is brought here, not overwritten, then deployed.
func TestABoxOnlyChangeIsPulled(t *testing.T) {
	w := syncWorld(t)
	w.record()
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	changed := strings.Replace(w.read(deployed), `"prefix": "/abox"`, `"prefix": "/box"`, 1)
	if changed == w.read(deployed) {
		t.Fatal("the fixture has no /abox prefix")
	}
	w.write(deployed, []byte(changed), 0o644)
	code, out, errOut := w.run("config", "sync", "--dry-run")
	if code != 0 || !strings.Contains(out, "would send 0 files to the box and bring 1") || !strings.Contains(out, "<- config.json") ||
		w.read(w.src) == changed {
		t.Fatalf("dry run: exit %d %q %q", code, out, errOut)
	}
	code, out, errOut = w.run("config", "sync", "--yes", "--json")
	var got struct {
		Pulled      []string `json:"pulled"`
		Pushed      []string `json:"pushed"`
		LocalBackup string   `json:"local_backup"`
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if json.Unmarshal([]byte(lines[len(lines)-1]), &got) != nil || len(got.Pulled) != 1 || got.Pulled[0] != "config.json" || len(got.Pushed) != 0 ||
		got.LocalBackup == "" {
		t.Fatalf("sync: exit %d %q %q", code, out, errOut)
	}
	if w.read(w.src) != changed || w.read(deployed) != changed {
		t.Fatalf("the admin's file %q, the deployed %q", w.read(w.src), w.read(deployed))
	}
	if kept := w.read(filepath.Join(strings.ReplaceAll(got.LocalBackup, "<ROOT>", w.root), "config.json")); kept == changed {
		t.Fatalf("the backup holds the new file")
	}
}

// Both changed, no terminal, no --prefer: nothing written, --prefer named; --prefer box wins for the box.
func TestBothChangedWithoutATerminalWritesNothing(t *testing.T) {
	w := syncWorld(t)
	w.record()
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	before := w.read(deployed)
	onBox := strings.Replace(before, `"prefix": "/abox"`, `"prefix": "/box"`, 1)
	here := strings.Replace(before, `"prefix": "/abox"`, `"prefix": "/here"`, 1)
	w.write(deployed, []byte(onBox), 0o644)
	w.write(w.src, []byte(here), 0o600)
	code, _, errOut := w.run("config", "sync", "--yes")
	if code != 1 || !strings.Contains(errOut, "--prefer local|box") || !strings.Contains(errOut, "config.json") {
		t.Fatalf("exit %d %q", code, errOut)
	}
	if w.read(w.src) != here || w.read(deployed) != onBox {
		t.Fatal("a refused sync wrote")
	}
	// moving a file without a terminal needs --yes
	if code, _, errOut := w.run("config", "sync", "--prefer", "box"); code != 1 || !strings.Contains(errOut, "Run it again with --yes") ||
		w.read(w.src) != here {
		t.Fatalf("no --yes: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("config", "sync", "--prefer", "box", "--yes"); code != 0 || w.read(w.src) != onBox {
		t.Fatalf("--prefer box: exit %d %q", code, errOut)
	}
}

// The admin's change goes to the box (no sync yet: the deployed set is the last apply's), its copy kept first.
func TestALocalChangeIsPushedAndApplied(t *testing.T) {
	w := syncWorld(t)
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	before := w.read(deployed)
	here := strings.Replace(before, `"prefix": "/abox"`, `"prefix": "/here"`, 1)
	w.write(w.src, []byte(here), 0o600)
	w.write(filepath.Join(w.home, ".abox", "opencode", "agents", "mine.md"), []byte("---\ndescription: mine\n---\nmine\n"), 0o644)
	w.h.Prompt.Answers = []string{"n"}
	w.h.Env.InTTY = true
	if code, out, _ := w.run("config", "sync"); code != 1 || !strings.Contains(out, "nothing was synced") || w.read(deployed) != before {
		t.Fatalf("declined: exit %d %q", code, out)
	}
	w.h.Env.InTTY = false
	code, out, errOut := w.run("config", "sync", "--yes")
	if code != 0 || w.read(deployed) != here || !strings.Contains(out, "config: sent 2 files to the box and brought 0") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if data, err := os.ReadFile(filepath.Join(w.root, "etc", "abox", "opencode-admin", "agents", "mine.md")); err != nil || !strings.Contains(string(data), "mine") {
		t.Fatalf("layer A was not deployed: %v", err)
	}
	m, err := syncstate.Load(w.h.Env.FS, configsync.BoxStateFile(w.paths()))
	if err != nil || m["config.json"] != syncstate.Hash([]byte(here)) {
		t.Fatalf("the record: %v %v", m, err)
	}
	backups, _ := filepath.Glob(filepath.Join(w.root, "var", "backups", "abox", "config-*", "box", "config.json"))
	if len(backups) != 1 || w.read(backups[0]) != before {
		t.Fatalf("the box's copy kept: %v", backups)
	}
	// in sync: the apply runs again (it converges), nothing moves
	if code, out, _ := w.run("config", "sync"); code != 0 || !strings.Contains(out, "are in sync") {
		t.Fatalf("again: exit %d %q", code, out)
	}
}

// Different keys merge without asking; the same key changed differently is a conflict for --prefer.
func TestConfigJSONMergesPerKey(t *testing.T) {
	w := syncWorld(t)
	w.record()
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	before := w.read(deployed)
	w.write(deployed, []byte(strings.Replace(before, `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o644)
	w.write(w.src, []byte(strings.Replace(before, `"max_fix_loops": 2`, `"max_fix_loops": 3`, 1)), 0o600)
	code, out, errOut := w.run("config", "sync", "--yes")
	if code != 0 || !strings.Contains(out, "config.json changed on both sides, so its keys were merged one by one") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	for _, f := range []string{w.src, deployed} {
		if got := w.read(f); !strings.Contains(got, `"prefix": "/box"`) || !strings.Contains(got, `"max_fix_loops": 3`) {
			t.Fatalf("%s: %q", f, got)
		}
	}
	if code, out, _ := w.run("config", "sync"); code != 0 || !strings.Contains(out, "are in sync") {
		t.Fatalf("again: exit %d %q", code, out)
	}

	now := w.read(deployed)
	w.write(deployed, []byte(strings.Replace(now, `"prefix": "/box"`, `"prefix": "/there"`, 1)), 0o644)
	w.write(w.src, []byte(strings.Replace(now, `"prefix": "/box"`, `"prefix": "/here"`, 1)), 0o600)
	w.h.Env.InTTY = true
	w.h.Prompt.Answers = []string{"b", "y"}
	code, out, _ = w.run("config", "sync")
	if code != 0 || !strings.Contains(out, "keys changed on both sides: mentions.prefix") || !strings.Contains(w.read(w.src), "/there") {
		t.Fatalf("a conflict settled for the box: exit %d %q", code, out)
	}
}

// A kept base that no longer matches the record is not the last sync's: no per-key merge from it (on the box both
// ops.ConfigSyncStateOf and baseConfigOf check it, so this kills only the two dropped together).
func TestConfigJSONStaleBaseIsNotMerged(t *testing.T) {
	w := syncWorld(t)
	w.record()
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	before := w.read(deployed)
	w.write(configsync.BoxBaseFile(w.paths()), []byte(before+"\n"), 0o600)
	w.write(deployed, []byte(strings.Replace(before, `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o644)
	w.write(w.src, []byte(strings.Replace(before, `"max_fix_loops": 2`, `"max_fix_loops": 3`, 1)), 0o600)
	_, out, errOut := w.run("config", "sync", "--yes")
	if strings.Contains(out+errOut, "its keys were merged one by one") {
		t.Fatalf("merged from a stale base: %q %q", out, errOut)
	}
}
