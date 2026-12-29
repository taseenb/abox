package ext

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const pluginSum = "f19adafb07d6ccd12e4530718bbb8b05725c838fd9fe0852b4e567c67f374211"

// pluginManifest is a manifest of extension ext-oc with one OpenCode plugin, edit changing it before it is parsed.
func pluginManifest(t *testing.T, edit func(m map[string]any)) *Manifest {
	t.Helper()
	m := map[string]any{"id": "ext-oc", "version": "1.0.0", "name": "Plugin", "description": "An OpenCode plugin.", "icon": "icon.png",
		"options": map[string]any{"port": map[string]any{"type": "number", "format": "port", "default": 18123, "description": "A port."}},
		"harness": map[string]any{"opencode": map[string]any{"plugins": []any{map[string]any{"name": "ext-oc", "url": "https://registry.test/ext-oc-1.0.0.tgz",
			"sha256": pluginSum, "dir": "~/.ext-oc/runtime", "entry": "index.js",
			"config": map[string]any{"source": "files/config.json", "target": "~/.ext-oc/config.json", "trees": "optInPaths"}}}}}}
	if edit != nil {
		edit(m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(data, "ext-oc")
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func plugin0(m map[string]any) map[string]any {
	return m["harness"].(map[string]any)["opencode"].(map[string]any)["plugins"].([]any)[0].(map[string]any)
}

func TestAPluginIsChecked(t *testing.T) {
	all := func(string) bool { return true }
	if problems := pluginManifest(t, nil).Check("ext-oc", all); problems != nil {
		t.Fatalf("a valid plugin: %q", problems)
	}
	// Memory's, as its 2.0.0 manifest will declare it (~/.hindsight is its own folder of the agents' home)
	memory := pluginManifest(t, func(m map[string]any) {
		m["id"] = "hindsight"
		p := plugin0(m)
		p["name"], p["dir"] = "hindsight-opencode2", "~/.hindsight/coding-agents"
		p["config"] = map[string]any{"source": "files/coding-agent.json", "target": "~/.hindsight/coding-agent.json", "trees": "optInPaths"}
	})
	if problems := memory.Check("hindsight", all); problems != nil {
		t.Errorf("Memory's plugin: %q", problems)
	}
	for _, c := range []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"a name not the id's", func(m map[string]any) { plugin0(m)["name"] = "other" }, `harness.opencode.plugins[0].name "other" is not named after the extension (ext-oc or ext-oc-NAME)`},
		{"not a name", func(m map[string]any) { plugin0(m)["name"] = "Ext-Oc" }, `harness.opencode.plugins[0].name "Ext-Oc" is not a plugin name`},
		{"http", func(m map[string]any) { plugin0(m)["url"] = "http://registry.test/x.tgz" }, "harness.opencode.plugins[0].url must be an https URL"},
		{"a short sha256", func(m map[string]any) { plugin0(m)["sha256"] = "abc" }, "harness.opencode.plugins[0].sha256 must be 64 lowercase hex digits"},
		{"a dir in another's folder", func(m map[string]any) { plugin0(m)["dir"] = "~/.other/runtime" }, `harness.opencode.plugins[0].dir: "~/.other/runtime" must be a plain path in the extension's folder of the agents' home, ~/.ext-oc/…`},
		{"the folder itself", func(m map[string]any) { plugin0(m)["dir"] = "~/.ext-oc" }, `harness.opencode.plugins[0].dir: "~/.ext-oc" must be`},
		{"a dir with ..", func(m map[string]any) { plugin0(m)["dir"] = "~/.ext-oc/../.ssh" }, `harness.opencode.plugins[0].dir: "~/.ext-oc/../.ssh" must be`},
		{"a root dir", func(m map[string]any) { plugin0(m)["dir"] = "/opt/abox/tools/ext-oc" }, `harness.opencode.plugins[0].dir: "/opt/abox/tools/ext-oc" must be`},
		{"an entry out of the package", func(m map[string]any) { plugin0(m)["entry"] = "../index.js" }, `harness.opencode.plugins[0].entry "../index.js" must be a .js or .mjs file`},
		{"an entry not JavaScript", func(m map[string]any) { plugin0(m)["entry"] = "index.ts" }, `harness.opencode.plugins[0].entry "index.ts" must be a .js or .mjs file`},
		{"a source not JSON", func(m map[string]any) { plugin0(m)["config"].(map[string]any)["source"] = "files/config.yaml" }, `harness.opencode.plugins[0].config.source "files/config.yaml" must be a .json file`},
		{"content and source", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["content"] = map[string]any{"a": 1}
		}, "harness.opencode.plugins[0].config: give content or source, one of them"},
		{"a target outside", func(m map[string]any) { plugin0(m)["config"].(map[string]any)["target"] = "~/.config/x.json" }, `harness.opencode.plugins[0].config.target: "~/.config/x.json" must be`},
		{"a target in the plugin's folder", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["target"] = "~/.ext-oc/runtime/config.json"
		}, `harness.opencode.plugins[0].config.target "~/.ext-oc/runtime/config.json" is in harness.opencode.plugins[0]'s folder "~/.ext-oc/runtime"`},
		{"a trees key not a key", func(m map[string]any) { plugin0(m)["config"].(map[string]any)["trees"] = "opt-in" }, `harness.opencode.plugins[0].config.trees "opt-in" is not a key name`},
		{"a folders key not a key", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["folders"] = map[string]any{"key": "map-path", "name": "b::{name}"}
		}, `harness.opencode.plugins[0].config.folders.key "map-path" is not a key name`},
		{"a folders key that is the trees key", func(m map[string]any) {
			c := plugin0(m)["config"].(map[string]any)
			c["trees"], c["folders"] = "paths", map[string]any{"key": "paths", "name": "b::{name}"}
		}, `harness.opencode.plugins[0].config.folders.key "paths" is also config.trees`},
		{"a bank with no name", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["folders"] = map[string]any{"key": "mapPathToBank", "name": "coding-agent::x"}
		}, `harness.opencode.plugins[0].config.folders.name "coding-agent::x" must hold {name} once`},
		{"a bank with two names", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["folders"] = map[string]any{"key": "mapPathToBank", "name": "{name}{name}"}
		}, `harness.opencode.plugins[0].config.folders.name "{name}{name}" must hold {name} once`},
		{"a folders key with no name", func(m map[string]any) {
			plugin0(m)["config"].(map[string]any)["folders"] = map[string]any{"key": "mapPathToBank"}
		}, `config.folders.name`},
		{"a file in the plugin's folder", func(m map[string]any) {
			m["files"] = []any{map[string]any{"source": "files/x", "target": "~/.ext-oc/runtime/x", "mode": "0644"}}
		}, `harness.opencode.plugins[0].dir "~/.ext-oc/runtime" overlaps "~/.ext-oc/runtime/x", and abox replaces a plugin's folder whole`},
		{"abox's own folder of the home", func(m map[string]any) {
			m["id"] = "ssh"
			p := plugin0(m)
			p["name"], p["dir"] = "ssh", "~/.ssh/runtime"
			delete(p, "config")
		}, `harness.opencode.plugins: ~/.ssh, the extension's folder in the agents' home, is abox's own. Choose another id`},
	} {
		m := pluginManifest(t, c.edit)
		problems := m.Check(m.ID, all)
		if !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Errorf("%s: %q, want %q", c.name, problems, c.want)
		}
	}
	if m := pluginManifest(t, nil); !slices.Contains(m.Check("ext-oc", func(rel string) bool { return rel != "files/config.json" }),
		"extension ext-oc: harness.opencode.plugins[0].config.source: files/config.json is missing") {
		t.Error("a missing source is not refused")
	}
}

func pluginCatalog(t *testing.T, config string, more map[string][]byte) (Catalog, []string) {
	t.Helper()
	data, err := json.Marshal(pluginManifest(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"ext-oc/extension.json": data, "ext-oc/files/config.json": []byte(config), "ext-oc/icon.png": PlaceholderIcon()}
	for k, v := range more {
		files[k] = v
	}
	return Load(FilesReader("/cat", files), "/cat", OriginAbox)
}

// A configuration in the manifest (content) is read as a source is.
func TestAPluginsConfigurationContentIsInTheManifest(t *testing.T) {
	m := pluginManifest(t, func(m map[string]any) {
		c := plugin0(m)["config"].(map[string]any)
		delete(c, "source")
		c["content"] = map[string]any{"apiUrl": "http://127.0.0.1:{{options.nope}}"}
	})
	if m.Check("ext-oc", func(string) bool { return false }) != nil {
		t.Fatal(m.Check("ext-oc", func(string) bool { return false }))
	}
	got := strings.Join(m.checkPluginConfigs(FilesReader("/x", nil)), "\n")
	if !strings.Contains(got, "harness.opencode.plugins[0].config: content: {{options.nope}} is not one of the extension's options") {
		t.Errorf("content's placeholders: %s", got)
	}
	data, err := m.PluginConfigData(m.AllPlugins()[0].Config, nil)
	if err != nil || !strings.Contains(string(data), "apiUrl") {
		t.Errorf("content: %s, %v", data, err)
	}
}

// The configuration's source is read at every load: a JSON object, its placeholders the extension's options.
func TestAPluginsConfigurationSourceIsRead(t *testing.T) {
	if _, problems := pluginCatalog(t, `{"apiUrl": "http://127.0.0.1:{{options.port}}", "optInPaths": []}`, nil); problems != nil {
		t.Fatalf("a valid source: %q", problems)
	}
	for config, want := range map[string]string{
		`["a list"]`:                        "harness.opencode.plugins[0].config.source: files/config.json is not a JSON object",
		`{"a": 1} {"b": 2}`:                 "is not a JSON object",
		`{"url": "{{options.nope}}"}`:       "{{options.nope}} is not one of the extension's options",
		`{"home": ["{{agents.home}}/x"]}`:   "{{agents.home}} is not one of the extension's options (only {{options.NAME}} fills it)",
		`{"deep": {"in": ["{{options}}"]}}`: "{{options}} is not one of the extension's options",
	} {
		_, problems := pluginCatalog(t, config, nil)
		if !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("%s: %q, want %q", config, problems, want)
		}
	}
}

// ~/.ID is extension ID's: another extension of the catalog declares nothing in it.
func TestTheExtensionsFolderOfTheHomeIsItsOwn(t *testing.T) {
	other := []byte(`{"id": "other", "version": "1.0.0", "name": "Other", "description": "Another.", "icon": "icon.png",
		"files": [{"source": "files/x", "target": "~/.ext-oc/config.json", "mode": "0600"}],
		"data": {"dirs": ["~/.ext-oc"]}}`)
	_, problems := pluginCatalog(t, `{}`, map[string][]byte{"other/extension.json": other, "other/files/x": []byte("x\n"), "other/icon.png": PlaceholderIcon()})
	got := strings.Join(problems, "\n")
	for _, want := range []string{`extension other: "~/.ext-oc/config.json" is in ~/.ext-oc, extension ext-oc's folder of the agents' home`,
		`extension other: "~/.ext-oc" is in ~/.ext-oc, extension ext-oc's folder of the agents' home`} {
		if !strings.Contains(got, want) {
			t.Errorf("%q, want %q", problems, want)
		}
	}
	if strings.Contains(got, "extension ext-oc:") {
		t.Errorf("its own folder is refused: %q", problems)
	}
}

func TestAPluginIsAPieceOfThePlanAndTheRisk(t *testing.T) {
	m := pluginManifest(t, nil)
	if got := HarnessPieces(m); !slices.Equal(got["opencode"], []string{"plugin ext-oc"}) || len(got) != 1 {
		t.Errorf("pieces: %q", got)
	}
	if lines := installLines(m); !slices.Contains(lines, "+ harness plugin ext-oc (opencode)") {
		t.Errorf("install lines: %q", lines)
	}
	r := m.Risk(nil)
	if r.Level != RiskElevated || len(r.Reasons) != 1 || !strings.HasPrefix(r.Reasons[0].Text,
		"the harness plugin ext-oc for opencode (https://registry.test/ext-oc-1.0.0.tgz, pinned by its sha256): code the harness runs") {
		t.Errorf("risk: %+v", r)
	}
	inst := Installed{Journal: journalOf(nil, Resources{Harness: map[string][]string{"opencode": {"plugin ext-oc"}, AnyHarness: {"skill ext-oc"}}}, Resources{Harness: map[string][]string{"claude-code": {"plugin ext-oc-two"}}})}
	if got := inst.PluginNames(); !slices.Equal(got, []string{"ext-oc", "ext-oc-two"}) {
		t.Errorf("a record's plugins: %q", got)
	}
	s := State{"ext-oc": inst, "abc": {Journal: journalOf(nil, Resources{Harness: map[string][]string{"opencode": {"plugin abc"}}})}}
	if got := s.Plugins(); !slices.Equal(got, []RecordedPlugin{{"abc", "abc", ""}, {"ext-oc", "ext-oc", ""}, {"ext-oc", "ext-oc-two", ""}}) {
		t.Errorf("the records' plugins: %+v", got)
	}
}
