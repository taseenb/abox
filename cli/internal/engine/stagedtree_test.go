package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An update's install child runs from a temporary release copy (ABOX_SRC) that goes away; the engine reads the
// installed tree's catalog, so what it writes names the tree, not the copy (else a reboot breaks the units).

// stagedWorld is that install child: the catalog in the staged source and the tree, with ext-test and ext-oc.
func stagedWorld(t *testing.T) (w *pluginWorld, staged, tree string) {
	t.Helper()
	w = newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	staged = filepath.Join(t.TempDir(), "abox-src.dxC8ua")
	tree = apply.CatalogDir(w.p.Tree)
	for _, dir := range []string{apply.CatalogDir(staged), tree} {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := sys.CopyTree(w.cat, dir); err != nil {
			t.Fatal(err)
		}
	}
	w.env["ABOX_SRC"] = staged
	b := apply.New(context.Background(), w.e.S, w.p, false)
	b.LookupAccount = w.e.B.LookupAccount
	if b.Src != staged {
		t.Fatalf("the box's source is %s, want the staged %s", b.Src, staged)
	}
	e := NewExtensions(context.Background(), b, w.pkgs)
	e.Sleep, e.Fetch = w.e.Sleep, w.e.Fetch
	w.e = e
	if err := e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	unwrapHooks(w.run, tree)
	w.run.On(filepath.Join(tree, "ext-test", "hooks", "backup"))
	return w, staged, tree
}

func holding(t *testing.T, root, text string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(text)) {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnInstallFromAStagedSourceWritesTheInstalledTree(t *testing.T) {
	w, staged, tree := stagedWorld(t)
	config := `{"extensions": {"ext-test": {"greeting": "hi", "ports": {"api": 18080}}, "ext-oc": {}}}`
	w.mustApply(w.desired(config))

	if m := w.e.Cat["ext-test"]; m == nil || m.Dir != filepath.Join(tree, "ext-test") {
		t.Fatalf("the catalog: %+v", m)
	}
	// the units: the service's sandbox binds the tree's copy, and no unit names the source
	units, err := filepath.Glob(filepath.Join(w.p.Systemd, "abox-ext-test*"))
	if err != nil || len(units) == 0 {
		t.Fatalf("no units written: %v", err)
	}
	if got := w.read(filepath.Join(w.p.Systemd, "abox-ext-test.service")); !strings.Contains(got, " "+filepath.Join(tree, "ext-test")+"\n") &&
		!strings.Contains(got, " "+filepath.Join(tree, "ext-test")+" ") {
		t.Errorf("the service does not bind the tree's ext-test:\n%s", got)
	}
	if _, err := w.e.BackupData(w.e.Cat["ext-test"], filepath.Join(w.root, "dump")); err != nil {
		t.Fatal(err)
	}
	var hooks []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "systemd-run ") {
			hooks = append(hooks, c)
			if strings.Contains(c, staged) {
				t.Errorf("a hook names the staged source: %s", c)
			}
		}
	}
	if !slices.ContainsFunc(hooks, func(c string) bool {
		return strings.Contains(c, "--setenv=ABOX_EXT_DIR="+filepath.Join(tree, "ext-test")+" ") &&
			strings.Contains(c, " "+filepath.Join(tree, "ext-test", "hooks", "backup")+" ")
	}) {
		t.Errorf("no backup hook from the tree: %q", hooks)
	}
	if got := w.e.B.RenderedPlugins(); !slices.Equal(got, []string{w.runtime}) {
		t.Errorf("opencode.jsonc's plugins %q", got)
	}
	var sum Summary
	if err := json.Unmarshal([]byte(w.read(filepath.Join(w.p.Etc, SummaryFile))), &sum); err != nil {
		t.Fatal(err)
	}
	if path := sum.Extensions["ext-test"].Path; len(path) == 0 || slices.ContainsFunc(path, func(p string) bool { return !strings.HasPrefix(p, w.p.Tree+"/") }) {
		t.Errorf("the summary's path %q, want it under %s", path, w.p.Tree)
	}
	// nothing written anywhere on the box (units, the summary, the record, the agents' home) names the source
	if got := holding(t, w.root, staged); len(got) > 0 {
		t.Errorf("files naming the staged source: %q", got)
	}

	w.out.Reset()
	w.mustApply(w.desired(strings.Replace(config, `"hi"`, `"hey"`, 1)))
	if !strings.Contains(w.out.String(), "   extension ext-test 1.0.0: update (options changed)\n") {
		t.Errorf("the update's line:\n%s", w.text())
	}
	if got := holding(t, w.root, staged); len(got) > 0 {
		t.Errorf("after the update, files naming the staged source: %q", got)
	}
}

// A box whose units name a staged copy: the next apply rewrites them with the tree.
func TestAnApplyHealsAUnitThatNamesTheStagedSource(t *testing.T) {
	w, staged, tree := stagedWorld(t)
	fixed := w.e
	old := *fixed
	old.Dir = apply.CatalogDir(staged) // the source's catalog
	if err := old.Load(); err != nil {
		t.Fatal(err)
	}
	unwrapHooks(w.run, old.Dir)
	w.e = &old
	config := `{"extensions": {"ext-test": {"greeting": "hi", "ports": {"api": 18080}}}}`
	w.mustApply(w.desired(config))
	unit := filepath.Join(w.p.Systemd, "abox-ext-test.service")
	if !strings.Contains(w.read(unit), staged) {
		t.Fatalf("the precondition: the unit does not name the staged source:\n%s", w.read(unit))
	}

	w.e = fixed
	before := len(w.run.Calls())
	w.mustApply(w.desired(config))
	if got := w.read(unit); strings.Contains(got, staged) || !strings.Contains(got, filepath.Join(tree, "ext-test")) {
		t.Errorf("the unit after the apply:\n%s", got)
	}
	if after := w.run.Calls()[before:]; !slices.Contains(after, "systemctl daemon-reload") {
		t.Errorf("systemd was not told of the healed unit: %q", after)
	}
}
