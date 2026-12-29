package extcmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
)

func editManifest(t *testing.T, dir string, change func(m map[string]any)) {
	t.Helper()
	file := filepath.Join(dir, "extension.json")
	var m map[string]any
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err != nil {
		t.Fatal(err)
	}
	change(m)
	if data, err = json.MarshalIndent(m, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnOptionSetOnAnUnchangedTreeApplies(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	editManifest(t, dir, func(m map[string]any) {
		m["options"] = map[string]any{"greeting": map[string]any{"type": "string", "default": "hi", "description": "A word."}}
	})
	if code, out, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", fixtureDigest(t, dir)); code != 0 {
		t.Fatalf("add: %d %s %s", code, out, errOut)
	}
	w.applies = nil
	code, out, errOut := w.run(answers("y"), "ext", "update", "outside-hello", "--from", dir, "--set", "greeting=yo")
	if code != 0 || strings.Contains(out, "nothing to update") || !slices.Equal(w.applies, []bool{false}) {
		t.Fatalf("exit %d, applies %v: %s %s", code, w.applies, out, errOut)
	}
	if !strings.Contains(w.read(w.src), `"greeting": "yo"`) || w.installedDigest() != fixtureDigest(t, dir) || len(w.stagedDirs()) != 0 {
		t.Errorf("the option, the tree, the staged ones: %s %s %q", w.read(w.src), w.installedDigest(), w.stagedDirs())
	}
	w.applies = nil
	if code, out, _ := w.run(nil, "ext", "update", "outside-hello", "--from", dir); code != 0 || !strings.HasPrefix(out, "nothing to update") ||
		len(w.applies) != 0 {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestAnUpdateAddsWhatItsNewVersionRequires(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	dir := fixtureV2(t)
	editManifest(t, dir, func(m map[string]any) { m["requires"] = []any{"mise"} })
	code, out, errOut := w.run(answers("y"), "ext", "update", "outside-hello", "--from", dir)
	if code != 0 || !strings.Contains(out, "\nupdated outside-hello (with mise)\n") {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(w.extensions(), `"mise"`) || w.installedDigest() != fixtureDigest(t, dir) {
		t.Errorf("the file's extensions %s, the tree %s", w.extensions(), w.installedDigest())
	}
}

func TestAStagedAddOrUpdateHoldsTheApplyLockFirst(t *testing.T) {
	saved := engine.ApplyLockWait
	engine.ApplyLockWait = 300 * time.Millisecond
	t.Cleanup(func() { engine.ApplyLockWait = saved })
	for _, c := range []struct {
		name  string
		setup func(w *world) (args []string, unchanged func() bool)
	}{
		{"add", func(w *world) ([]string, func() bool) {
			dir := fixture(w.t)
			w.stage(dir, "")
			return []string{"ext", "add", "outside-hello", "--staged", hexOf(w.t, dir), "--yes"}, func() bool {
				_, err := os.Lstat(filepath.Join(w.catalog(), "outside-hello"))
				return err != nil && len(w.stagedDirs()) == 1
			}
		}},
		{"update", func(w *world) ([]string, func() bool) {
			w.installed()
			v1, dir := w.installedDigest(), fixtureV2(w.t)
			w.stage(dir, "outside-hello")
			return []string{"ext", "update", "outside-hello", "--staged", hexOf(w.t, dir), "--yes"}, func() bool {
				return w.installedDigest() == v1 && len(w.stagedDirs()) == 1
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			args, unchanged := c.setup(w)
			before := w.read(w.src)
			etc := filepath.Join(w.root, "etc", "abox")
			held, err := sys.AcquireApplyLock(t.Context(), etc, func(string) string { return "" }, 0)
			if err != nil {
				t.Fatal(err)
			}
			code, out, errOut := w.run(nil, args...)
			held.Release()
			if code == 0 || !unchanged() || w.read(w.src) != before || len(w.applies) != 0 {
				t.Fatalf("under another's lock: exit %d, applies %v: %s %s", code, w.applies, out, errOut)
			}
			// the fake apply finds the verb's lock held
			var heldAtApply bool
			saved := w.apply
			w.apply = func(ctx context.Context, b *apply.Box, source string) error {
				l, err := sys.AcquireApplyLock(ctx, etc, func(string) string { return "" }, 0)
				if err == nil {
					l.Release()
				}
				heldAtApply = err != nil
				return saved(ctx, b, source)
			}
			if code, out, errOut := w.run(nil, args...); code != 0 || !heldAtApply {
				t.Errorf("exit %d, held at the apply %v: %s %s", code, heldAtApply, out, errOut)
			}
		})
	}
}

func (w *world) stage(dir, id string) {
	w.t.Helper()
	args := []string{"ext", "stage", "--json", "--from", dir}
	if id != "" {
		args = append(args, "--for", id)
	}
	if code, out, errOut := w.run(nil, args...); code != 0 {
		w.t.Fatalf("stage: %d %s %s", code, out, errOut)
	}
}

func hexOf(t *testing.T, dir string) string {
	return strings.TrimPrefix(fixtureDigest(t, dir), "sha256:")
}

func TestADigestGivenWithStagedMustBeTheStagedTrees(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, out, _ := w.run(nil, "ext", "stage", "--json", "--from", fixture(t))
	var c struct{ Staged string }
	if err := json.Unmarshal([]byte(out), &c); err != nil || code != 0 || c.Staged == "" {
		t.Fatalf("exit %d %v %q", code, err, out)
	}
	other := "sha256:" + strings.Repeat("e", 64)
	before := w.extensions()
	for _, verb := range [][]string{{"ext", "add", "outside-hello"}, {"ext", "update", "outside-hello"}} {
		args := append(slices.Clone(verb), "--staged", c.Staged, "--yes", "--digest", other)
		if code, _, errOut := w.run(nil, args...); code != 2 || !strings.Contains(errOut, "--digest "+other+" does not match the staged tree's digest sha256:"+c.Staged) {
			t.Errorf("%s: exit %d: %q", strings.Join(verb, " "), code, errOut)
		}
	}
	if w.extensions() != before || len(w.applies) != 0 {
		t.Fatalf("config %s, applies %v", w.extensions(), w.applies)
	}
	if code, out, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", c.Staged, "--yes", "--digest", "sha256:"+c.Staged); code != 0 {
		t.Errorf("its own digest: exit %d: %s %s", code, out, errOut)
	}
}
