package ext

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func loadTestCatalog(t *testing.T) Catalog {
	t.Helper()
	cat, problems := Load(sys.OSFS{NoSync: true}, "testdata", OriginOutside)
	if problems != nil {
		t.Fatalf("the test catalog has problems:\n%s", strings.Join(problems, "\n"))
	}
	return cat
}

func TestTheTestCatalogLoadsInDependencyOrder(t *testing.T) {
	cat := loadTestCatalog(t)
	if got := cat.IDs(); !reflect.DeepEqual(got, []string{"ext-dep", "ext-test"}) {
		t.Fatalf("ids %v", got)
	}
	order, err := cat.Order(cat.IDs())
	if err != nil || !reflect.DeepEqual(order, []string{"ext-test", "ext-dep"}) {
		t.Fatalf("order %v %v", order, err)
	}
	if _, err := cat.Order([]string{"ext-dep"}); err == nil || err.Error() != "extension ext-dep requires ext-test. Add that extension too" {
		t.Fatalf("a missing requirement: %v", err)
	}
	if _, err := cat.Order([]string{"nope"}); err == nil || !strings.Contains(err.Error(), "not in the catalog") {
		t.Fatalf("an unknown id: %v", err)
	}
	if got := cat.Dependents("ext-test", State{"ext-test": {}, "ext-dep": {}}); !reflect.DeepEqual(got, []string{"ext-dep"}) {
		t.Fatalf("dependents %v", got)
	}
}

func TestACycleIsRefused(t *testing.T) {
	cat := Catalog{"aa": {ID: "aa", Requires: []string{"bb"}}, "bb": {ID: "bb", Requires: []string{"aa"}}}
	if _, err := cat.Order(cat.IDs()); err == nil || err.Error() != "extensions depend on each other in a cycle: aa requires bb, bb requires aa" {
		t.Errorf("cycle: %v", err)
	}
}

func mutated(t *testing.T, edit func(m map[string]any), payload func(dir string)) []string {
	t.Helper()
	return mutatedAs(t, "ext-test", edit, payload)
}

func mutatedAs(t *testing.T, id string, edit func(m map[string]any), payload func(dir string)) []string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, id)
	copyTree(t, "testdata/ext-test", dir)
	editManifest(t, dir, func(m map[string]any) {
		m["id"] = id
		if edit != nil {
			edit(m)
		}
	})
	if payload != nil {
		payload(dir)
	}
	_, problems := Load(osReader(), root, OriginOutside)
	return problems
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-R", from, to).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func editManifest(t *testing.T, dir string, edit func(m map[string]any)) {
	t.Helper()
	var m map[string]any
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	if data, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func osReader() Reader { return sys.OSFS{NoSync: true} }

func section(m map[string]any, key string) map[string]any { return m[key].(map[string]any) }

// tool: a download with no target, mode the given one ("" none).
func tool(mode string) map[string]any {
	f := map[string]any{"url": map[string]any{"amd64": "https://example.org/t-x64", "arm64": "https://example.org/t-arm64"},
		"sha256": map[string]any{"amd64": strings.Repeat("a", 64), "arm64": strings.Repeat("b", 64)}}
	if mode != "" {
		f["mode"] = mode
	}
	return f
}

func TestTheGuardRailsRefuse(t *testing.T) {
	file := func(target string) func(m map[string]any) {
		return func(m map[string]any) {
			m["files"].([]any)[0].(map[string]any)["target"] = target
		}
	}
	cases := []struct {
		name    string
		edit    func(m map[string]any)
		payload func(dir string)
		want    string
	}{
		{"an unknown key", func(m map[string]any) { m["surprise"] = 1 }, nil, `surprise: unknown key`},
		{"a notice of two lines", func(m map[string]any) { m["notice"] = "costs\nmore" }, nil, "notice must be one line of at most 200 characters"},
		{"a notice over 200 characters", func(m map[string]any) { m["notice"] = strings.Repeat("x", 201) }, nil, "notice must be one line of at most 200 characters"},
		{"an unknown key in a section", func(m map[string]any) { section(m, "data")["sideways"] = "x" }, nil, `sideways: unknown key`},
		{"a target outside the roots", file("/usr/local/bin/x"), nil, `"/usr/local/bin/x" is not under /etc/abox/ext/ext-test/ or /opt/abox/tools/ext-test/`},
		{"a target through ..", file("/etc/abox/../shadow"), nil, "is not a clean absolute path"},
		{"a home target through ..", file("~/../abox/.ssh/authorized_keys"), nil, "is not a clean path"},
		{"a relative target", file("etc/abox/x"), nil, "is not a clean absolute path"},
		{"a unit directory file", file("/etc/systemd/system/abox-ext-test.service"), nil, "is not under /etc/abox/ext/ext-test/"},
		// a generated unit never runs abox's own programs
		{"a service running abox", func(m map[string]any) {
			section(section(m, "services"), "ext-test")["run"] = []any{"/opt/abox/bin/abox", "ext", "hook"}
		}, nil,
			`services.ext-test.run: "/opt/abox/bin/abox" is in abox's tree or state`},
		{"a tool with a mode", func(m map[string]any) { m["files"] = append(m["files"].([]any), tool("0755")) }, nil,
			"files[2]: a download with no target is the extension's tool, placed with mode 0755. Leave mode out"},
		{"two tools", func(m map[string]any) { m["files"] = append(m["files"].([]any), tool(""), tool("")) }, nil,
			"files[3]: a second download has no target. Only one download can go without a target"},
		{"a file with no target", file(""), nil, "files[0].target: the path is empty"},
		{"a world-writable file", func(m map[string]any) { m["files"].([]any)[0].(map[string]any)["mode"] = "0666" }, nil, "lets anyone write"},
		{"a setuid file", func(m map[string]any) { m["files"].([]any)[0].(map[string]any)["mode"] = "4755" }, nil, "four octal digits"},
		{"a payload link", nil, func(dir string) {
			_ = os.Remove(filepath.Join(dir, "files/agent.json"))
			_ = os.Symlink("/etc/passwd", filepath.Join(dir, "files/agent.json"))
		}, "files[1]: files/agent.json is missing"},
		{"a payload path out of the folder", func(m map[string]any) { m["files"].([]any)[1].(map[string]any)["source"] = "../ext-dep/extension.json" }, nil,
			"must be a path inside the extension's folder"},
		{"PATH in the agents' environment", func(m map[string]any) { section(section(m, "agents"), "env")["PATH"] = "/x" }, nil, "agents.env: PATH is reserved, because it would reach the harness server"},
		{"a loader variable", func(m map[string]any) { section(section(m, "agents"), "env")["LD_PRELOAD"] = "/x.so" }, nil, "LD_PRELOAD is reserved"},
		{"an unknown placeholder", func(m map[string]any) { section(section(m, "agents"), "env")["EXT_X"] = "{{secrets.token}}" }, nil, "not a known placeholder"},
		{"a placeholder naming no option", func(m map[string]any) { section(section(m, "agents"), "env")["EXT_X"] = "{{options.nope}}" }, nil, "names no option"},
		{"an id that is not its folder", func(m map[string]any) { m["id"] = "ext-other" }, nil, `differs from its folder "ext-test"`},
		{"a default of the wrong type", func(m map[string]any) { section(section(m, "options"), "verbose")["default"] = "yes" }, nil, `"yes" is not a boolean`},
		{"a default outside its enum", func(m map[string]any) { section(section(m, "options"), "level")["default"] = "mid" }, nil, `"mid" is not one of`},
		{"a download without its sum", func(m map[string]any) {
			m["files"] = []any{map[string]any{"url": map[string]any{"amd64": "https://x/a", "arm64": "https://x/b"}, "target": "/opt/abox/tools/ext-test/x", "mode": "0755"}}
		}, nil, "sha256.amd64 must be 64"},
		{"a download into the agents' home", func(m map[string]any) {
			sum := strings.Repeat("a", 64)
			m["files"] = []any{map[string]any{"url": map[string]any{"amd64": "https://x/a", "arm64": "https://x/b"},
				"sha256": map[string]any{"amd64": sum, "arm64": sum}, "target": "~/.local/bin/x", "mode": "0755"}}
		}, nil, `files[0]: a download belongs to root, so "~/.local/bin/x" must be under a root directory`},
		{"a data dir outside /var/lib", func(m map[string]any) { section(m, "data")["dirs"] = []any{"/etc"} }, nil, "must be below /var/lib/"},
		{"a credential not generated", func(m map[string]any) { section(section(m, "credentials"), "ext_test_secret")["generate"] = "password" }, nil, `generate must be "hex32"`},
		{"a credential neither generated nor supplied", func(m map[string]any) { delete(section(section(m, "credentials"), "ext_test_secret"), "generate") }, nil,
			`credentials.ext_test_secret: give generate ("hex32") or supplied (true: a value the admin seals)`},
		{"a supplied credential guarding data", func(m map[string]any) {
			section(section(m, "credentials"), "ext_test_db")["supplied"] = true
			delete(section(section(m, "credentials"), "ext_test_db"), "generate")
			section(section(m, "credentials"), "ext_test_db")["unless_data"] = "/var/lib/ext-test/db"
		}, nil, `credentials.ext_test_db.unless_data guards a generated credential: a supplied one is never generated`},
		{"a credential guarding data outside its data", func(m map[string]any) {
			section(section(m, "credentials"), "ext_test_db")["unless_data"] = "/var/lib/other/db"
		}, nil, `credentials.ext_test_db.unless_data "/var/lib/other/db" is not at or below one of the extension's root data folders`},
		{"a credential guarding the agents' data", func(m map[string]any) {
			section(section(m, "credentials"), "ext_test_db")["unless_data"] = "~/.local/share/ext-test"
		}, nil, `unless_data "~/.local/share/ext-test" is not at or below`},
		{"a credential guarding a path through ..", func(m map[string]any) {
			section(section(m, "credentials"), "ext_test_db")["unless_data"] = "/var/lib/ext-test/../other"
		}, nil, `unless_data "/var/lib/ext-test/../other" is not at or below`},
		{"too much disk", func(m map[string]any) { m["resources"] = map[string]any{"disk_gib": 65} }, nil, "resources.disk_gib must be 0-64 (GiB)"},
		{"memory below nothing", func(m map[string]any) { m["resources"] = map[string]any{"mem_gib": -1} }, nil, "resources.mem_gib must be 0-64 (GiB)"},
		{"a fraction of a GiB", func(m map[string]any) { m["resources"] = map[string]any{"disk_gib": 1.5} }, nil, "disk_gib"},
		{"an unknown format", func(m map[string]any) { section(section(m, "options"), "greeting")["format"] = "port" }, nil, `format "port" is not a string format`},
		{"a required property that is not one", func(m map[string]any) { section(section(m, "options"), "ports")["required"] = []any{"admin"} }, nil,
			`required "admin" is not one of its properties`},
		{"a requirement not in the catalog", func(m map[string]any) { m["requires"] = []any{"ghost"} }, nil, "requires ghost, which is not in the catalog"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := mutated(t, c.edit, c.payload)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
	if problems := mutated(t, nil, nil); problems != nil {
		t.Fatalf("the unchanged copy has problems: %v", problems)
	}
}

// The port options and resolved values: what other extensions' sockets may not take.
func TestThePortOptions(t *testing.T) {
	m := &Manifest{Options: map[string]Option{
		"port":  {Type: "number", Format: "port", Default: 8080.0},
		"count": {Type: "number", Default: 3.0},
		"ports": {Type: "object", Properties: map[string]Option{
			"api": {Type: "number", Format: "port", Default: 8888.0}, "ui": {Type: "number", Format: "port"}}},
	}}
	resolved, problems := Resolve(m.Options, map[string]any{"ports": map[string]any{"api": json.Number("7777")}}, "x")
	if problems != nil {
		t.Fatal(problems)
	}
	if got, want := PortValues(m, resolved), []PortValue{{"port", 8080}, {"ports.api", 7777}}; !reflect.DeepEqual(got, want) {
		t.Errorf("PortValues %+v, want %+v", got, want)
	}
	if PortValues(nil, resolved) != nil || PortValues(m, nil) != nil {
		t.Error("ports without a manifest or values")
	}
}

func TestOptionsResolveWithTheirDefaults(t *testing.T) {
	m := loadTestCatalog(t)["ext-test"]
	got, problems := Resolve(m.Options, nil, "extensions.ext-test")
	if problems != nil {
		t.Fatal(problems)
	}
	want := `{"greeting":"hello","level":"low","ports":{"api":18888,"ui":19999},"verbose":false}`
	if data, _ := json.Marshal(got); string(data) != want {
		t.Fatalf("resolved %s", data)
	}
	given := map[string]any{"level": "high", "ports": map[string]any{"api": json.Number("8888")}}
	got, problems = Resolve(m.Options, given, "extensions.ext-test")
	if problems != nil {
		t.Fatal(problems)
	}
	if v, _ := Lookup(got, "ports.api"); v != "8888" {
		t.Fatalf("ports.api %q", v)
	}
	if v, _ := Lookup(got, "ports.ui"); v != "19999" {
		t.Fatalf("ports.ui keeps its default: %q", v)
	}
	if Hash(got) == Hash(map[string]any{"level": "high"}) {
		t.Fatal("different options hash alike")
	}
	if Hash(map[string]any{"a": json.Number("8888")}) != Hash(map[string]any{"a": 8888.0}) {
		t.Fatal("a number hashes by its value, not its spelling")
	}
	_, problems = Resolve(m.Options, map[string]any{"level": "mid", "colour": "red", "ports": map[string]any{"api": "x"}}, "extensions.ext-test")
	joined := strings.Join(problems, "\n")
	for _, want := range []string{`unknown option "colour"`, `extensions.ext-test.level: "mid" is not one of "high", "low"`, `extensions.ext-test.ports.api: "x" is not a number`} {
		if !strings.Contains(joined, want) {
			t.Errorf("want %q in:\n%s", want, joined)
		}
	}
}

func TestThePlan(t *testing.T) {
	cat := loadTestCatalog(t)
	opts := func(id string, given any) map[string]any {
		r, p := Resolve(cat[id].Options, given, id)
		if p != nil {
			t.Fatal(p)
		}
		return r
	}
	desired := Desired{"ext-test": opts("ext-test", nil), "ext-dep": opts("ext-dep", nil)}
	changes, err := Plan(cat, desired, State{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || changes[0].ID != "ext-test" || changes[1].ID != "ext-dep" || changes[0].Action != ActionInstall {
		t.Fatalf("install order %+v", changes)
	}
	for _, want := range []string{"+ package ext-test-pkg", "+ file /etc/abox/ext/ext-test/ext-test.conf", "+ file ~/.config/ext-test/agent.json",
		"+ credential ext_test_db", "+ unit abox-ext-test.service", "+ unit abox-ext-test-worker.service", "+ user unit ext-test-agent.service",
		"+ dir ~/.config/ext-test", "+ the agents' PATH /opt/abox/tools/ext-test, environment EXT_TEST_HOME EXT_TEST_LEVEL",
		"+ harness skill ext-test"} {
		if !contains(changes[0].Lines, want) {
			t.Errorf("want %q in %q", want, changes[0].Lines)
		}
	}

	recorded := whole(cat["ext-test"])
	recorded.Packages = []Package{{"ext-test-pkg", "created"}, {"curl", "pre-existing"}}
	installed := State{
		"ext-test": {V: RecordVersion, Version: "1.0.0", OptionsHash: Hash(desired["ext-test"]), Status: StatusInstalled,
			Journal: journalOf(nil, recorded)},
		"ext-dep": {V: RecordVersion, Version: "0.1.0", OptionsHash: Hash(desired["ext-dep"]), Status: StatusInstalled,
			Journal: journalOf(nil, whole(cat["ext-dep"]))},
	}
	if changes, err = Plan(cat, desired, installed, nil, nil, nil); err != nil || len(changes) != 0 {
		t.Fatalf("a second plan is empty: %+v %v", changes, err)
	}

	missing := func(id string, _ Installed) []string {
		if id == "ext-test" {
			return []string{"file /etc/abox/ext/ext-test/ext-test.conf"}
		}
		return nil
	}
	changed := Desired{"ext-test": opts("ext-test", map[string]any{"level": "high"}), "ext-dep": desired["ext-dep"]}
	failed := installed
	dep := failed["ext-dep"]
	dep.Version = "0.0.9"
	failed["ext-dep"] = dep
	changes, err = Plan(cat, changed, failed, missing, nil, nil)
	if err != nil || len(changes) != 2 {
		t.Fatalf("updates %+v %v", changes, err)
	}
	if c := changes[0]; c.Action != ActionUpdate || c.Why != "options changed, 1 missing" || !reflect.DeepEqual(c.Lines, []string{"+ file /etc/abox/ext/ext-test/ext-test.conf (missing)"}) {
		t.Fatalf("ext-test update %+v", c)
	}
	if c := changes[1]; c.Action != ActionUpdate || c.Why != "version 0.0.9 -> 0.1.0" {
		t.Fatalf("ext-dep update %+v", c)
	}
	dep.Version = "0.1.0"
	failed["ext-dep"] = dep

	asked := 0
	drift := func(id string) []string {
		asked++
		if id == "ext-test" {
			return []string{"the API is unhealthy"}
		}
		return nil
	}
	changes, err = Plan(cat, desired, installed, nil, drift, nil)
	if err != nil || len(changes) != 1 || changes[0].ID != "ext-test" || changes[0].Action != ActionUpdate ||
		changes[0].Why != "the API is unhealthy" || asked != 2 {
		t.Fatalf("drift %+v %v (asked %d)", changes, err, asked)
	}
	asked = 0
	if changes, err = Plan(cat, changed, installed, nil, drift, nil); err != nil || len(changes) != 1 || changes[0].Why != "options changed" || asked != 1 {
		t.Fatalf("drift beside a change %+v %v (asked %d)", changes, err, asked)
	}

	changes, err = Plan(cat, Desired{"ext-test": desired["ext-test"]}, installed, nil, nil, nil)
	if err != nil || len(changes) != 1 || changes[0].ID != "ext-dep" || changes[0].Action != ActionRemove {
		t.Fatalf("remove ext-dep %+v %v", changes, err)
	}
	changes, err = Plan(cat, Desired{}, installed, nil, nil, nil)
	if err != nil || len(changes) != 2 || changes[0].ID != "ext-dep" || changes[1].ID != "ext-test" {
		t.Fatalf("remove both %+v %v", changes, err)
	}
	lines := changes[1].Lines
	for _, want := range []string{"- unit abox-ext-test.service", "- file /etc/abox/ext/ext-test/ext-test.conf", "- credential ext_test_secret",
		"- package ext-test-pkg", "= data kept: /var/lib/ext-test (abox ext purge ext-test deletes it)"} {
		if !contains(lines, want) {
			t.Errorf("want %q in %q", want, lines)
		}
	}
	for _, not := range []string{"- credential ext_test_db", "- package curl"} {
		if contains(lines, not) {
			t.Errorf("%q must stay: %q", not, lines)
		}
	}
	purge := RemoveLines(installed["ext-test"], cat["ext-test"], nil, true)
	for _, want := range []string{"- credential ext_test_db", "- data /var/lib/ext-test"} {
		if !contains(purge, want) {
			t.Errorf("purge: want %q in %q", want, purge)
		}
	}
	if _, err := Plan(cat, Desired{"ext-dep": desired["ext-dep"]}, installed, nil, nil, nil); err == nil {
		t.Fatal("removing ext-test while ext-dep stays is refused")
	}

	var out []string
	Write(changes[:1], func(s string) { out = append(out, s) })
	if out[0] != "   extensions:" || out[1] != "    - remove ext-dep 0.1.0" {
		t.Fatalf("written %q", out)
	}
}

func TestTheStateRoundTrips(t *testing.T) {
	doc, err := box.ReadInstance([]byte(`{"schema_version": 1, "extensions": {"ext-test": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "sha256:x", "status": "failed",
		"journal": [{"n": 1, "kind": "package", "key": "p", "data": {"provenance": "created"}, "undo": "remove", "gen": 1},
			{"n": 2, "kind": "dir", "key": "~/.config/ext-test", "undo": "remove", "gen": 1}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	s, err := StateOf(doc)
	if err != nil || s["ext-test"].Status != StatusFailed || s["ext-test"].All().Packages[0].Name != "p" {
		t.Fatalf("%+v %v", s, err)
	}
	in := &box.Instance{}
	if err := SetRecords(in, s, nil); err != nil {
		t.Fatal(err)
	}
	if back, err := StateOf(in); err != nil || !reflect.DeepEqual(back, s) {
		t.Fatalf("round trip %+v %v", back, err)
	}
	if empty, err := StateOf(&box.Instance{}); err != nil || len(empty) != 0 {
		t.Fatalf("no record %+v %v", empty, err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Two extensions may not set the same variable for the agents: the winner would depend on order.
func TestTwoExtensionsMaySetNoVariableTwice(t *testing.T) {
	cat := Catalog{
		"aa": {ID: "aa", Agents: &Agents{Env: map[string]string{"SHARED": "a", "AA": "1"}}},
		"bb": {ID: "bb", Agents: &Agents{Env: map[string]string{"SHARED": "b"}}},
		"cc": {ID: "cc"},
	}
	if got := cat.checkAgentsEnv(); !reflect.DeepEqual(got, []string{"extension bb: agents.env.SHARED is set by aa too"}) {
		t.Fatalf("%q", got)
	}
	delete(cat, "aa")
	if got := cat.checkAgentsEnv(); got != nil {
		t.Fatalf("%q", got)
	}
}

func TestAgentsOfMergesTheInstalledExtensions(t *testing.T) {
	s := State{
		"mise":   {Journal: journalOf(nil, Resources{Agents: &AgentsState{Path: []string{"/m/bin", "/h/shims"}, Env: map[string]string{"MISE_X": "1"}}})},
		"docker": {Journal: journalOf(nil, Resources{Agents: &AgentsState{Env: map[string]string{"DOCKER_HOST": "unix:///d"}}})},
		"plain":  {},
	}
	path, env := s.Agents()
	if !reflect.DeepEqual(path, []string{"/m/bin", "/h/shims"}) || !reflect.DeepEqual(env, map[string]string{"MISE_X": "1", "DOCKER_HOST": "unix:///d"}) {
		t.Fatalf("%v %v", path, env)
	}
	if path, env := (State{}).Agents(); path != nil || env != nil {
		t.Fatalf("no extensions: %v %v", path, env)
	}
}

// A manifest is read strictly: a key given twice, or in another case than its name, is refused (a map's keys are data).
func TestParseRefusesTwiceAndCase(t *testing.T) {
	for in, want := range map[string]string{
		`{"id":"x","id":"y","version":"1.0.0"}`:             `x/extension.json:1:11: id: given twice`,
		`{"ID":"x","version":"1.0.0"}`:                      `x/extension.json:1:2: ID: unknown key. Did you mean "id"?`,
		`{"id":"x","data":{"backup":"a","Backup":"b"}}`:     `x/extension.json:1:32: data.Backup: given twice`,
		`{"id":"x","credentials":{"x_a":{},"x_a":{}}}`:      `x/extension.json:1:35: credentials.x_a: given twice`,
		`{"id":"x","version":"1.0.0"} {}`:                   `x/extension.json:1:30: data after the manifest`,
		`{"id":"x","agents":{"env":{"X_A":"1","x_a":"2"}}}`: ``,
		`{"id":"x","files":[{"source":"a","Source":"b"}]}`:  `x/extension.json:1:34: files[0].Source: given twice`,
	} {
		_, err := Parse([]byte(in), "x")
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
