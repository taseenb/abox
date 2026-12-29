package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type pluginWorld struct {
	t        *testing.T
	root     string
	home     string
	b        *Box
	run      *systest.FakeRunner
	out, err strings.Builder
}

func newPluginWorld(t *testing.T) *pluginWorld {
	t.Helper()
	w := &pluginWorld{t: t, root: t.TempDir(), run: &systest.FakeRunner{}}
	w.run.RealExports()
	env := map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "TMPDIR": t.TempDir()}
	getenv := func(k string) string { return env[k] }
	s := sys.Session{Out: &w.out, Err: &w.err, Getenv: getenv, FS: sys.OSFS{NoSync: true}, Runner: w.run, HTTP: sys.StubViaRunner{},
		Now: func() time.Time { return time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC) }}
	w.b = New(context.Background(), s, pathsOf(t, getenv), false)
	w.b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	w.home = w.b.Agents().Home
	for _, d := range []string{filepath.Join(ocDir(w.b), "plugins"), w.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeAboxMCP(t, w.b.Src)
	// the box runs OpenCode: a configuration naming no harness has none
	w.write(w.b.P.ConfigDeployed, `{"schema_version": 4, "extensions": {"opencode": {}}}`+"\n", 0o644)
	return w
}

func pathsOf(t *testing.T, getenv func(string) string) box.Paths {
	t.Helper()
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (w *pluginWorld) write(path, content string, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *pluginWorld) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

// memoryPlugin is the opencode.plugins entry of Memory's 2.0.0 manifest.
var memoryPlugin = ext.Plugin{Name: "hindsight-opencode2", Dir: "~/.hindsight/coding-agents", Entry: "index.js"}

var pluginRecord = `{"extensions": {"ext-oc": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "", "status": "installed",
  "digest": "sha256:0", "journal": [{"n": 1, "kind": "plugin", "key": "ext-oc", "data": {"sha256": "` + strings.Repeat("a", 64) + `",
    "dir": "~/.ext-oc/runtime"}, "undo": "remove", "gen": 1}, {"n": 2, "kind": "skill", "key": "ext-oc", "undo": "remove", "gen": 1}]}}}`

// renderRequests makes the opencode extension the box's harness and answers its render with no file, keeping each
// request.
func (w *pluginWorld) renderRequests() *[]harnessRenderRequest {
	w.t.Helper()
	dir := filepath.Join(w.b.Src, "extensions", "opencode")
	var m map[string]any
	if err := json.Unmarshal([]byte(w.read(filepath.Join("..", "..", "..", "extensions", "opencode", ext.ManifestFile))), &m); err != nil {
		w.t.Fatal(err)
	}
	delete(m, "web") // its page is not copied
	manifest, _ := json.Marshal(m)
	w.write(filepath.Join(dir, ext.ManifestFile), string(manifest), 0o644)
	w.write(filepath.Join(dir, "icon.png"), string(ext.PlaceholderIcon()), 0o644)
	w.write(filepath.Join(dir, "main.ts"), "export function render(request) { return request }\n", 0o644)
	w.write(filepath.Join(dir, "src", "server.ts"), "export {}\n", 0o644)  // its service's program
	for _, skel := range []string{"agent.md", "command.md", "plugin.js"} { // its admin kinds' skeletons
		w.write(filepath.Join(dir, "skeletons", skel), "{{name}}\n", 0o644)
	}
	for _, wrapper := range []string{"opencode-tui-wrapper", "opencode-server-wrapper"} { // its session's programs
		w.write(filepath.Join(dir, "bin", wrapper), "#!/bin/sh\n", 0o755)
	}
	var seen []harnessRenderRequest
	w.run.OnCmd(func(c sys.Cmd) bool { return len(c.Args) > 2 && c.Args[1] == "export" && c.Args[2] == "render" }).
		Responds(func(c sys.Cmd) sys.Result {
			var req harnessRenderRequest
			data, _ := io.ReadAll(c.Stdin)
			if err := json.Unmarshal(data, &req); err != nil {
				w.t.Errorf("the request: %v", err)
			}
			seen = append(seen, req)
			return sys.Result{Stdout: []byte(`{"result":{"files":{},"home":{},"problems":[],"notes":[]}}`)}
		})
	return &seen
}

func (w *pluginWorld) lastRender(seen *[]harnessRenderRequest, admin string) harnessRenderRequest {
	w.t.Helper()
	source := filepath.Join(w.root, "admin.json")
	w.write(source, admin, 0o600)
	before := len(*seen)
	w.b.calls = nil // each question asked: the third repeats the first
	if _, err := w.b.CheckRender(source); err != nil || len(*seen) != before+1 {
		w.t.Fatalf("the render was not asked: %v\n%s", err, w.err.String())
	}
	return (*seen)[before]
}

// The render's request lists a recorded plugin's folder once its pin is recorded; an unpinned runtime is not listed.
func TestTheRenderRequestListsARecordedPluginsFolder(t *testing.T) {
	w := newPluginWorld(t)
	seen := w.renderRequests()
	// the template seeded with the box's harness, as the installer seeds it
	admin := strings.Replace(w.read(filepath.Join("..", "..", "..", "config", "config.json")), `"extensions": {}`, `"extensions": {"opencode": {}}`, 1)
	if got := w.lastRender(seen, admin).Plugins; len(got) != 0 || w.b.RenderedPlugins() != nil {
		t.Errorf("no record, plugins %v", got)
	}
	w.write(w.b.P.Instance, pluginRecord, 0o644)
	if got := w.lastRender(seen, admin).Plugins; len(got) != 0 {
		t.Errorf("a plugin no manifest gives the harness is listed: %v", got)
	}
	writePluginExt(t, w.b.Src)
	if got := w.lastRender(seen, admin).Plugins; !reflect.DeepEqual(got, []harnessPlugin{{Name: "ext-oc", Dir: "~/.ext-oc/runtime", Ext: "ext-oc"}}) {
		t.Errorf("plugins %v", got)
	}
	w.write(w.b.P.Instance, strings.Replace(pluginRecord, `"sha256": "`+strings.Repeat("a", 64)+`",`, "", 1), 0o644)
	if got := w.lastRender(seen, admin).Plugins; len(got) != 0 {
		t.Errorf("a runtime not swapped in is listed: %v", got)
	}
}

// The server's plugins input is every file of its plugins folder; an admin's deployed plugin name is not an extension's
// to take.
func TestThePluginsFolderHoldsNoExtensionPlugin(t *testing.T) {
	w := newPluginWorld(t)
	server, _ := ext.CoreOfUnit(ext.CoreUnitsFor(serverUnit, ocInputs), serverUnit)
	input := func() string { return w.b.CoreInputs(server)[ext.InputFile+"opencode/plugins"] }
	plugins := filepath.Join(ocDir(w.b), "plugins")
	w.write(filepath.Join(plugins, "stray.js"), "export default {}\n", 0o644)
	before := input()
	w.write(filepath.Join(plugins, "ext-oc.js"), "export { default } from \"/x/index.js\"\n", 0o644)
	if input() == before {
		t.Error("a file of the plugins folder does not count")
	}
	w.write(w.b.P.Instance, pluginRecord, 0o644)
	if got := w.b.ExtensionPlugins(); !slices.Equal(got, []ExtensionPlugin{{Name: "ext-oc", Ext: "ext-oc", Dir: "~/.ext-oc/runtime"}}) {
		t.Errorf("the records' plugins: %+v", got)
	}
	w.b.Src = repo(t)
	w.write(filepath.Join(w.b.AdminDeployed(), "plugins", "mine.js"), "export default {}\n", 0o444)
	if w.b.AdminPlugin("mine") != filepath.Join(w.b.AdminDeployed(), "plugins", "mine.js") || w.b.AdminPlugin("ext-oc") != "" {
		t.Error("AdminPlugin does not name the admin's deployed plugins")
	}
}

const pluginManifestJSON = `{"id": "ext-oc", "version": "1.0.0", "name": "Plugin", "description": "An OpenCode plugin.", "icon": "icon.png",
  "options": {"port": {"type": "number", "format": "port", "default": 18123, "description": "A port."}},
  "harness": {"opencode": {"plugins": [{"name": "ext-oc", "url": "https://registry.test/ext-oc.tgz",
    "sha256": "f19adafb07d6ccd12e4530718bbb8b05725c838fd9fe0852b4e567c67f374211", "dir": "~/.ext-oc/runtime", "entry": "index.js",
    "config": {"source": "files/config.json", "target": "~/.ext-oc/state/config.json", "trees": "optInPaths"}}]}}}`

func writePluginExt(t *testing.T, src string) {
	t.Helper()
	dir := filepath.Join(src, "extensions", "ext-oc", "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{filepath.Join(dir, "..", ext.ManifestFile): pluginManifestJSON, filepath.Join(dir, "config.json"): `{"optInPaths": []}`,
		filepath.Join(dir, "..", "icon.png"): string(ext.PlaceholderIcon())} {
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The render's request holds each configured extension's plugin configurations (source, target, repositories' key,
// options) and the enabled repositories' trees; none for unconfigured extensions.
func TestTheRenderRequestHoldsThePluginsConfigurations(t *testing.T) {
	w := newPluginWorld(t)
	seen := w.renderRequests()
	cat := filepath.Join(w.b.Src, "extensions", "ext-oc")
	w.write(filepath.Join(cat, ext.ManifestFile), pluginManifestJSON, 0o644)
	w.write(filepath.Join(cat, "icon.png"), string(ext.PlaceholderIcon()), 0o644)
	source := `{"apiUrl": "http://127.0.0.1:{{options.port}}", "autoUpdate": false, "optInPaths": []}`
	w.write(filepath.Join(cat, "files", "config.json"), source, 0o644)
	req := w.lastRender(seen, `{"schema_version": 4, "repos": [{"slug": "o/r"}, {"slug": "o/off", "enabled": false}, {"slug": "o/two"}],
		"extensions": {"opencode": {}, "ext-oc": {"port": 18200}}}`)
	if len(req.PluginConfigs) != 1 {
		t.Fatalf("plugin configs: %+v", req.PluginConfigs)
	}
	c := req.PluginConfigs[0]
	if c.Ext != "ext-oc" || c.Name != "ext-oc" || c.Target != "~/.ext-oc/state/config.json" || c.Trees != "optInPaths" ||
		c.Content != source || fmt.Sprint(c.Options["port"]) != "18200" {
		t.Errorf("the plugin's configuration: %+v", c)
	}
	if want := []string{w.home + "/workspace/o__r", w.home + "/workspace/o__two"}; !slices.Equal(req.RepoTrees, want) {
		t.Errorf("the trees %q, want %q", req.RepoTrees, want)
	}
	if req := w.lastRender(seen, `{"schema_version": 4, "repos": [{"slug": "o/r"}], "extensions": {"opencode": {}}}`); len(req.PluginConfigs) != 0 {
		t.Errorf("the configuration of an extension the box does not ask for: %+v", req.PluginConfigs)
	}
}

// A project's slot roots and member folders go to the render with the name each one's bank takes (the slot
// root project.NAME, a member its clone's folder), beside the manifest's projects key; a box with no project sends none.
func TestTheRenderRequestHoldsTheProjectsTrees(t *testing.T) {
	w := newPluginWorld(t)
	seen := w.renderRequests()
	cat := filepath.Join(w.b.Src, "extensions", "ext-oc")
	w.write(filepath.Join(cat, ext.ManifestFile), strings.Replace(pluginManifestJSON, `"trees": "optInPaths"}`,
		`"trees": "optInPaths", "folders": {"key": "mapPathToBank", "name": "bank::{name}"}}`, 1), 0o644)
	w.write(filepath.Join(cat, "icon.png"), string(ext.PlaceholderIcon()), 0o644)
	w.write(filepath.Join(cat, "files", "config.json"), `{"optInPaths": []}`, 0o644)
	req := w.lastRender(seen, `{"schema_version": 4, "repos": [{"slug": "o/web"}, {"slug": "o/scratch"}, {"slug": "o/alone"}],
		"projects": [{"name": "demo", "repos": ["o/web", "o/scratch"]}], "extensions": {"opencode": {}, "ext-oc": {}}}`)
	if c := req.PluginConfigs; len(c) != 1 || c[0].Folders == nil || *c[0].Folders != (ext.PluginFolders{Key: "mapPathToBank", Name: "bank::{name}"}) {
		t.Fatalf("the plugin's projects key: %+v", c)
	}
	var want []box.ProjectTree
	for k := 0; k <= box.SlotMax; k++ {
		root := fmt.Sprintf("%s/workspace/project.demo@%d", w.home, k)
		want = append(want, box.ProjectTree{Path: root, Name: "project.demo"}, box.ProjectTree{Path: root + "/web", Name: "o__web"},
			box.ProjectTree{Path: root + "/o__scratch", Name: "o__scratch"})
	}
	if !slices.Equal(req.ProjectTrees, want) {
		t.Errorf("the projects' trees:\n%+v\nwant\n%+v", req.ProjectTrees, want)
	}
	// A renamed project's slot roots keep the bank of its first name; its members keep theirs
	w.write(box.ProjectRenamesFile(w.b.P), `{"renames": [{"from": "first", "to": "demo", "at": "2026-12-07T00:00:00Z"}]}`, 0o644)
	req = w.lastRender(seen, `{"schema_version": 4, "repos": [{"slug": "o/web"}, {"slug": "o/scratch"}, {"slug": "o/alone"}],
		"projects": [{"name": "demo", "repos": ["o/web", "o/scratch"]}], "extensions": {"opencode": {}, "ext-oc": {}}}`)
	for i := range want {
		if want[i].Name == "project.demo" {
			want[i].Name = "project.first"
		}
	}
	if !slices.Equal(req.ProjectTrees, want) {
		t.Errorf("the renamed project's trees:\n%+v\nwant\n%+v", req.ProjectTrees, want)
	}
	if req := w.lastRender(seen, `{"schema_version": 4, "repos": [{"slug": "o/web"}], "extensions": {"opencode": {}, "ext-oc": {}}}`); req.ProjectTrees != nil {
		t.Errorf("no project, yet trees: %+v", req.ProjectTrees)
	}
	raw, _ := json.Marshal(harnessRenderRequest{})
	if strings.Contains(string(raw), "project_trees") {
		t.Errorf("a request with no project names project_trees: %s", raw)
	}
}

// The import runs as the agents, the file an argument of its own, within its bound; a failure says what Node said.
func TestAPluginImportsAsTheAgents(t *testing.T) {
	w := newPluginWorld(t)
	file := filepath.Join(w.home, ".ext-oc", "runtime", "index.js")
	var seen sys.Cmd
	w.run.On("env").Responds(func(c sys.Cmd) sys.Result { seen = c; return sys.Result{Stdout: []byte("ext-oc\n")} }).Once()
	if id, err := w.b.ImportAsAgents(file); err != nil || id != "ext-oc" {
		t.Fatalf("%q %v", id, err)
	}
	if seen.Timeout != PluginImportTimeout || len(seen.Args) == 0 || seen.Args[len(seen.Args)-1] != file {
		t.Errorf("the import: %v (timeout %s)", seen.Args, seen.Timeout)
	}
	for _, a := range seen.Args[:len(seen.Args)-1] {
		if strings.Contains(a, file) {
			t.Errorf("the file is inside the script: %q", a)
		}
	}
	if !slices.Contains(seen.Args, ext.NodeBin(w.b.P.Tree)) {
		t.Errorf("not the box's Node: %v", seen.Args)
	}
	w.run.On("env").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{ExitCode: 1, Stderr: []byte("file:///x/index.js:1\nexport default {\n\nSyntaxError: Unexpected end of input\n")}
	}).Once()
	_, err := w.b.ImportAsAgents(file)
	if err == nil || err.Error() != file+" does not import as the agents (exit 1): file:///x/index.js:1 | export default { | SyntaxError: Unexpected end of input" {
		t.Errorf("%v", err)
	}
}

// A plugin runtime swapped under a listed folder (ServerOwed) restarts the server though no input changed; a plugin
// recorded after the render is rendered again, with a restart.
func TestARuntimeSwappedUnderItsFolderRestartsTheServer(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	w.b.S.Net.(*systest.FakeNet).FreeErr = errors.New("in use")
	sleep = func(time.Duration) {}
	defer func() { sleep = time.Sleep }()
	if err := os.WriteFile(filepath.Join(w.b.P.Systemd, "abox-opencode.service"), []byte("unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		w.out.Reset()
		if err := w.b.Apply(source, false); err != nil || i == 1 && strings.Contains(w.out.String(), "abox-opencode.service restarted") {
			t.Fatalf("apply %d: %v\n%s", i, err, w.out.String())
		}
	}
	w.out.Reset()
	w.b.Extensions = func(*box.Config) error { w.b.ServerOwed = true; return nil }
	if err := w.b.Apply(source, false); err != nil || !strings.Contains(w.out.String(), "abox-opencode.service restarted") {
		t.Errorf("the server was not restarted: %v\n%s", err, w.out.String())
	}

	w.b.ServerOwed = false
	w.out.Reset()
	live := filepath.Join(ocDir(w.b), "opencode.jsonc")
	w.b.Extensions = func(*box.Config) error {
		manifest, _ := os.ReadFile(w.b.P.Instance)
		doc, _ := box.ParseDoc(manifest)
		memory := strings.NewReplacer(`"ext-oc": {`, `"hindsight": {`, `"ext-oc"`, `"hindsight-opencode2"`, "~/.ext-oc/runtime", "~/.hindsight/coding-agents")
		record, _ := box.ParseDoc([]byte(memory.Replace(pluginRecord)))
		doc.(*box.Object).Set("extensions", box.FieldOf(record, "extensions"))
		return os.WriteFile(w.b.P.Instance, box.Format(doc), 0o644)
	}
	if err := w.b.Apply(source, false); err != nil || !strings.Contains(w.out.String(), "abox-opencode.service restarted") {
		t.Errorf("the server was not restarted for the new plugin: %v\n%s", err, w.out.String())
	}
	if text, _ := os.ReadFile(live); !strings.Contains(string(text), filepath.Join(w.b.Agents().Home, ".hindsight", "coding-agents")) {
		t.Errorf("opencode.jsonc does not list the plugin:\n%s", text)
	}
}

// Changing a Claude Code box to opencode installs OpenCode during the extensions' convergence, after provider-env was
// written without the catalog's key line. provider-env is rewritten after convergence and the harness's unit restarted.
func TestProviderEnvIsWrittenAgainOnceTheHarnessIsInstalled(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	installed := false
	var reqs []string
	w.b.Cat.Exec = installedHarness{installed: &installed, fixedHarness: fixedHarness{reqs: &reqs,
		answer: `{"providers":[{"id":"deepseek","name":"DeepSeek","key":{"env":["DEEPSEEK_API_KEY"],"sealed":false},"custom":false}],"models":[],"next":null}`}}
	if err := os.WriteFile(filepath.Join(w.b.P.Systemd, "abox-opencode.service"), []byte("unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, box.ProviderEnvFile(w.b.P), "DEEPSEEK_API_KEY provider_deepseek\n")
	w.b.RecordCoreUnit("abox-opencode.service")
	source := filepath.Join(w.root, "admin.json")
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	doc, _ := box.ParseDoc(data)
	box.FieldOf(box.FieldOf(doc, "providers"), "deepseek").(*box.Object).Delete("env")
	if err := os.WriteFile(source, box.Format(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	w.b.Extensions = func(*box.Config) error {
		if env, _ := os.ReadFile(box.ProviderEnvFile(w.b.P)); strings.Contains(string(env), "DEEPSEEK_API_KEY") {
			t.Fatalf("the catalog was there before the harness was installed: %q", env)
		}
		installed = true
		return nil
	}
	if err := w.b.Apply(source, false); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if env, _ := os.ReadFile(box.ProviderEnvFile(w.b.P)); !strings.Contains(string(env), "DEEPSEEK_API_KEY provider_deepseek") {
		t.Errorf("provider-env %q\n%s", env, w.err.String())
	}
	if !strings.Contains(w.out.String(), "abox-opencode.service: restart (provider-env)") {
		t.Errorf("the harness was not restarted for provider-env:\n%s", w.out.String())
	}
}

type installedHarness struct {
	fixedHarness
	installed *bool
}

func (h installedHarness) Exec(ctx context.Context, c hostcall.Call, cmd sys.Cmd) (sys.Result, error) {
	if !*h.installed {
		return sys.Result{Stdout: []byte(`{"result":null}`)}, nil
	}
	return h.fixedHarness.Exec(ctx, c, cmd)
}

// The request lists only the plugins given to the rendering harness, with their wiring; another harness's never.
func TestTheRenderRequestListsOnlyThisHarnesssPlugins(t *testing.T) {
	m := &ext.Manifest{ID: "mem", Harness: map[string]*ext.HarnessBlock{
		"one": {Plugins: []ext.Plugin{{Name: "mem-one"}}},
		"two": {Plugins: []ext.Plugin{{Name: "mem-two", Hooks: map[string][]ext.PluginHook{"Stop": {{Run: "stop.js", Timeout: 60}}}}}},
	}}
	if harnessBlockPlugin(m, "one", "mem-two") != nil || harnessBlockPlugin(m, "three", "mem-one") != nil || harnessBlockPlugin(nil, "one", "mem-one") != nil {
		t.Error("another harness's plugin is listed")
	}
	if p := harnessBlockPlugin(m, "two", "mem-two"); p == nil || p.Hooks["Stop"][0].Run != "stop.js" {
		t.Errorf("the harness's own plugin: %+v", p)
	}
}
