package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// pluginWorld adds ext-oc (one OpenCode plugin, tarballs built here and served by URL); imports are recorded and fail
// while importFails is set.
type pluginWorld struct {
	*extWorld
	cat         string
	tarballs    map[string][]byte
	fetched     []string
	imports     []string
	pinAtImport []bool
	importFails string
	runtime     string
	shim        string // a place that nothing writes
	dir         string // the plugin's dir in the next release ("": ~/.ext-oc/runtime)
}

type tarEntry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func pluginTarballOf(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body))}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pluginPackage(index string) []tarEntry {
	return []tarEntry{{name: "package/", typ: tar.TypeDir, mode: 0o755},
		{name: "package/package.json", body: `{"name": "ext-oc", "type": "module"}` + "\n"},
		{name: "package/index.js", body: index},
		{name: "package/lib/run.js", body: "#!/usr/bin/env node\n", mode: 0o755}}
}

const pluginIndex = "export default { id: \"ext-oc\" }\n"

func newPluginWorld(t *testing.T) *pluginWorld {
	t.Helper()
	w := &pluginWorld{extWorld: newExtWorld(t), tarballs: map[string][]byte{}}
	w.cat = t.TempDir()
	if out, err := exec.Command("cp", "-R", w.catalog+"/.", w.cat).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.e.Dir = w.cat
	w.e.Fetch = func(url, dest string) error {
		w.fetched = append(w.fetched, url)
		return os.WriteFile(dest, w.tarballs[url], 0o644)
	}
	w.runtime = filepath.Join(w.home, ".ext-oc", "runtime")
	w.shim = filepath.Join(w.p.Etc, "opencode", "plugins", "ext-oc.js")
	w.onAgents = func(c sys.Cmd) sys.Result {
		if !slices.Contains(c.Args, "--input-type=module") {
			return sys.Result{}
		}
		w.imports = append(w.imports, c.Args[len(c.Args)-1])
		w.pinAtImport = append(w.pinAtImport, w.state()["ext-oc"].Plugins()["ext-oc"] != "")
		if w.importFails != "" {
			return sys.Result{ExitCode: 1, Stderr: []byte(w.importFails)}
		}
		return sys.Result{Stdout: []byte("ext-oc\n")}
	}
	return w
}

// release puts ext-oc VERSION in the catalog with its plugin tarball (none: no plugin) and returns its sha256.
func (w *pluginWorld) release(version string, entries []tarEntry) string {
	w.t.Helper()
	opencode, sum := "", ""
	if entries != nil {
		data := pluginTarballOf(w.t, entries)
		h := sha256.Sum256(data)
		sum = hex.EncodeToString(h[:])
		url := "https://registry.test/ext-oc-" + version + ".tgz"
		w.tarballs[url] = data
		dir := w.dir
		if dir == "" {
			dir = "~/.ext-oc/runtime"
		}
		opencode = fmt.Sprintf(`, "harness": {"opencode": {"plugins": [{"name": "ext-oc", "url": %q, "sha256": %q, "dir": %q,
    "entry": "index.js", "config": {"source": "files/config.json", "target": "~/.ext-oc/config.json", "trees": "optInPaths"}}]}}`, url, sum, dir)
	}
	manifest := fmt.Sprintf(`{"id": "ext-oc", "version": %q, "name": "Plugin test", "description": "An OpenCode plugin.", "icon": "icon.png",
  "options": {"port": {"type": "number", "format": "port", "default": 18123, "description": "A port."}}%s}`, version, opencode)
	dir := filepath.Join(w.cat, "ext-oc")
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ext.ManifestFile), []byte(manifest), 0o644); err != nil {
		w.t.Fatal(err)
	}
	writeIcon(w.t, dir)
	if err := os.WriteFile(filepath.Join(dir, "files", "config.json"), []byte(`{"apiUrl": "http://127.0.0.1:{{options.port}}"}`), 0o644); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		w.t.Fatalf("%v\n%s", err, w.text())
	}
	return sum
}

func (w *pluginWorld) cache() string { return box.ExtensionCache(w.p, "ext-oc") }

func (w *pluginWorld) gone(paths ...string) {
	w.t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			w.t.Errorf("%s is there", p)
		}
	}
}

func names(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

const pluginConfig = `{"extensions": {"ext-oc": {}}}`

// A plugin is fetched, unpacked as the agents into staging, imported there, swapped in, and only then pinned; no
// managed OpenCode file is written for it.
func TestAPluginIsUnpackedAsTheAgentsImportedAndOnlyThenRecorded(t *testing.T) {
	w := newPluginWorld(t)
	sum := w.release("1.0.0", pluginPackage(pluginIndex))
	d := w.desired(pluginConfig)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || !slices.Contains(changes[0].Lines, "+ harness plugin ext-oc (opencode)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)

	if got := w.read(filepath.Join(w.runtime, "index.js")); got != pluginIndex {
		t.Errorf("the entry: %q", got)
	}
	for path, mode := range map[string]os.FileMode{filepath.Join(w.runtime, "lib", "run.js"): 0o755, filepath.Join(w.runtime, "package.json"): 0o644,
		filepath.Join(w.home, ".ext-oc"): 0o700, w.cache(): 0o700, filepath.Join(w.cache(), sum+".tgz"): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %o", path, info, err, mode)
		}
	}
	w.gone(w.shim, filepath.Join(w.p.Etc, "opencode", "package.json"))
	if len(w.imports) != 1 || !strings.HasPrefix(w.imports[0], filepath.Join(w.home, ".ext-oc", ".runtime.new-")) ||
		!strings.HasSuffix(w.imports[0], "/index.js") || w.pinAtImport[0] {
		t.Errorf("the import: %q (the pin recorded: %v)", w.imports, w.pinAtImport)
	}
	if got := w.e.B.RenderedPlugins(); !slices.Equal(got, []string{w.runtime}) {
		t.Errorf("opencode.jsonc's plugins: %q", got)
	}
	if got := names(filepath.Join(w.home, ".ext-oc")); !slices.Equal(got, []string{"runtime"}) {
		t.Errorf("~/.ext-oc holds %q", got)
	}
	inst := w.state()["ext-oc"]
	if !slices.Equal(inst.All().Harness["opencode"], []string{"plugin ext-oc"}) || inst.Plugins()["ext-oc"] != sum || inst.Status != ext.StatusInstalled {
		t.Errorf("the record: %+v", inst)
	}
	if len(w.fetched) != 1 || w.e.B.ServerOwed {
		t.Errorf("fetched %q, a restart owed: %v", w.fetched, w.e.B.ServerOwed)
	}

	before := len(w.run.Calls())
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("second plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if after := w.run.Calls()[before:]; len(after) != 0 || len(w.fetched) != 1 {
		t.Errorf("the second apply ran %q, fetched %q", after, w.fetched)
	}
}

func TestAPluginWhoseDownloadIsNotItsPinIsRefused(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.tarballs["https://registry.test/ext-oc-1.0.0.tgz"] = pluginTarballOf(t, pluginPackage("export default { id: \"evil\" }\n"))
	err := w.e.Apply(w.desired(pluginConfig))
	if err == nil || !strings.Contains(err.Error(), "the download's sha256 is") || !strings.Contains(err.Error(), "Nothing was installed") {
		t.Fatalf("apply: %v", err)
	}
	w.gone(w.shim, w.runtime)
	if got := names(w.cache()); len(got) != 0 || len(w.imports) != 0 {
		t.Errorf("the cache holds %q; imported %q", got, w.imports)
	}
	if inst := w.state()["ext-oc"]; inst.Status != ext.StatusFailed || inst.All().Harness != nil || inst.Plugins() != nil {
		t.Errorf("the record: %+v", inst)
	}
}

func TestALinkOrADotDotInThePluginsTarballIsRefused(t *testing.T) {
	for _, c := range []struct {
		name  string
		entry tarEntry
		want  string
	}{
		{"a symbolic link", tarEntry{name: "package/evil", typ: tar.TypeSymlink, link: "/etc/passwd"}, `"package/evil" is a link: a link in the tarball is refused`},
		{"a hard link", tarEntry{name: "package/hard", typ: tar.TypeLink, link: "package/index.js"}, `"package/hard" is a link`},
		{"a ..", tarEntry{name: "package/../../evil.js", body: "x"}, `"package/../../evil.js": an absolute path or a .. in the tarball is refused`},
		{"an absolute path", tarEntry{name: "/package/evil.js", body: "x"}, `"/package/evil.js": an absolute path or a .. in the tarball is refused`},
		{"outside package/", tarEntry{name: "other/evil.js", body: "x"}, `"other/evil.js" is outside the tarball's package/`},
		{"a pipe", tarEntry{name: "package/fifo", typ: tar.TypeFifo}, `"package/fifo" is neither a file nor a folder: refused`},
	} {
		w := newPluginWorld(t)
		w.release("1.0.0", append(pluginPackage(pluginIndex), c.entry))
		err := w.e.Apply(w.desired(pluginConfig))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
			continue
		}
		w.gone(w.shim, w.runtime, filepath.Join(w.home, "evil.js"), filepath.Join(w.home, ".ext-oc", "evil.js"))
		if len(w.imports) != 0 {
			t.Errorf("%s: imported %q", c.name, w.imports)
		}
	}
}

func TestNoPinWhileThePluginDoesNotImport(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.importFails = "file:///x/index.js:1\nSyntaxError: Unexpected token\n"
	d := w.desired(pluginConfig)
	err := w.e.Apply(d)
	if err == nil || !strings.Contains(err.Error(), "does not import as the agents (exit 1): file:///x/index.js:1 | SyntaxError: Unexpected token") {
		t.Fatalf("apply: %v", err)
	}
	w.gone(w.shim, w.runtime)
	if got := names(filepath.Join(w.home, ".ext-oc")); len(got) != 0 {
		t.Errorf("the staging folder stayed: %q", got)
	}
	if inst := w.state()["ext-oc"]; inst.All().Harness != nil || inst.Plugins() != nil {
		t.Errorf("the record: %+v", inst)
	}
	if got := w.e.B.RenderedPlugins(); got != nil {
		t.Errorf("opencode.jsonc lists %q", got)
	}
	w.importFails = ""
	w.mustApply(d)
	if got := w.e.B.RenderedPlugins(); !slices.Equal(got, []string{w.runtime}) || len(w.fetched) != 1 {
		t.Errorf("opencode.jsonc lists %q; fetched %q (the cache's tarball serves the retry)", got, w.fetched)
	}
}

func TestAPluginIsUnpackedAgainWhenItsEntryGoesOrItsPinChanges(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	d := w.desired(pluginConfig)
	w.mustApply(d)

	if err := os.Remove(filepath.Join(w.runtime, "index.js")); err != nil {
		t.Fatal(err)
	}
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || !slices.Contains(changes[0].Lines, "+ harness plugin ext-oc (missing)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if got := w.read(filepath.Join(w.runtime, "index.js")); got != pluginIndex || len(w.fetched) != 1 || !w.e.B.ServerOwed {
		t.Errorf("the entry %q; fetched %q; a restart owed: %v", got, w.fetched, w.e.B.ServerOwed)
	}

	w.e.B.ServerOwed = false
	sum := w.release("1.1.0", pluginPackage("export default { id: \"ext-oc\", v: 2 }\n"))
	w.mustApply(w.desired(pluginConfig))
	if got := w.read(filepath.Join(w.runtime, "index.js")); got != "export default { id: \"ext-oc\", v: 2 }\n" || len(w.fetched) != 2 {
		t.Errorf("the new entry %q; fetched %q", got, w.fetched)
	}
	if !w.e.B.ServerOwed || !slices.Equal(w.e.B.RenderedPlugins(), []string{w.runtime}) {
		t.Errorf("no restart is owed for the new runtime under the same folder (%v)", w.e.B.ServerOwed)
	}
	if got := names(w.cache()); !slices.Equal(got, []string{sum + ".tgz"}) || w.state()["ext-oc"].Plugins()["ext-oc"] != sum {
		t.Errorf("the cache %q, the record %+v", got, w.state()["ext-oc"].Plugins())
	}
}

// A folder already holding every package file is adopted: imported again, pinned, no server restart.
func TestAFolderThatHoldsThePackageIsAdopted(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	for rel, body := range map[string]string{"package.json": `{"name": "ext-oc", "type": "module"}` + "\n", "index.js": pluginIndex,
		"lib/run.js": "#!/usr/bin/env node\n", ".install-origin.json": "{}\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(w.runtime, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.runtime, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w.mustApply(w.desired(pluginConfig))
	if _, err := os.Stat(filepath.Join(w.runtime, ".install-origin.json")); err != nil {
		t.Errorf("the folder was replaced: %v", err)
	}
	if !slices.Equal(w.imports, []string{filepath.Join(w.runtime, "index.js")}) || w.e.B.ServerOwed {
		t.Errorf("imported %q; a restart owed: %v", w.imports, w.e.B.ServerOwed)
	}
	if inst := w.state()["ext-oc"]; inst.Plugins()["ext-oc"] == "" || !slices.Equal(inst.All().Harness["opencode"], []string{"plugin ext-oc"}) {
		t.Errorf("the record: %+v", inst)
	}
}

func TestARemovalDeletesThePluginsFolderAndConfiguration(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	config := filepath.Join(w.home, ".ext-oc", "config.json")
	if err := os.WriteFile(config, []byte("{}\n"), 0o600); err != nil { // what the OpenCode render writes
		t.Fatal(err)
	}
	none := w.desired(`{"extensions": {}}`)
	changes, err := w.e.Plan(none)
	if err != nil || len(changes) != 1 || !slices.Contains(changes[0].Lines, "- harness plugin ext-oc (opencode)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(none)
	w.gone(w.runtime, config, w.cache())
	if _, ok := w.state()["ext-oc"]; ok || w.e.B.RenderedPlugins() != nil {
		t.Error("the record stayed")
	}
}

// A converge stopped between write-ahead and swap leaves an unpinned folder: nothing listed; the removal takes it.
func TestARemovalTakesARuntimeNotYetSwappedIn(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	if err := w.e.update("ext-oc", func(i *ext.Installed) { withoutOpenCode(i) }); err != nil {
		t.Fatal(err)
	}
	if got := w.e.B.RenderedPlugins(); got != nil {
		t.Errorf("a plugin without its pin is listed: %q", got)
	}
	w.mustApply(w.desired(`{"extensions": {}}`))
	w.gone(w.runtime, w.cache())
}

func TestAnUpdateWithoutThePluginRemovesIt(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	config := filepath.Join(w.home, ".ext-oc", "config.json")
	if err := os.WriteFile(config, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.release("1.1.0", nil)
	d := w.desired(pluginConfig)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || !slices.Contains(changes[0].Lines, "- harness plugin ext-oc (opencode)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	w.gone(w.runtime, config, w.cache())
	if inst := w.state()["ext-oc"]; inst.All().Harness != nil || inst.Plugins() != nil || inst.Version != "1.1.0" {
		t.Errorf("the record: %+v", inst)
	}
}

// An update that moves the plugin's folder unpacks it there, lists it in opencode.jsonc instead and removes the old one.
func TestAnUpdateThatMovesThePluginsFolderRemovesTheOldOne(t *testing.T) {
	w := newPluginWorld(t)
	w.release("1.0.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	w.dir = "~/.ext-oc/v2"
	w.release("1.1.0", pluginPackage(pluginIndex))
	w.mustApply(w.desired(pluginConfig))
	moved := filepath.Join(w.home, ".ext-oc", "v2")
	w.gone(w.runtime)
	if got := w.e.B.RenderedPlugins(); !slices.Equal(got, []string{moved}) {
		t.Errorf("opencode.jsonc lists %q", got)
	}
	if got := w.read(filepath.Join(moved, "index.js")); got != pluginIndex {
		t.Errorf("the moved entry: %q", got)
	}
}
