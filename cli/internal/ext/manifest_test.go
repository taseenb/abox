package ext

import (
	"path/filepath"
	"strings"
	"testing"
)

// What an extension gives a harness is under harness.ID.

func TestTheHarnessKey(t *testing.T) {
	plugin := func(name string) map[string]any {
		return map[string]any{"name": name, "url": "https://registry.test/x.tgz", "sha256": strings.Repeat("a", 64),
			"dir": "~/.ext-test/" + name, "entry": "index.js"}
	}
	with := func(m map[string]any) {
		m["harness"] = map[string]any{
			"opencode":    map[string]any{"plugins": []any{plugin("ext-test")}},
			"claude-code": map[string]any{"plugins": []any{plugin("ext-test-cc")}},
		}
	}
	if problems := mutated(t, with, nil); len(problems) > 0 {
		t.Fatalf("harness.ID: %v", problems)
	}
	cat, problems := loadMutated(t, with)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	m := cat["ext-test"]
	if got := m.HarnessPlugins("opencode"); len(got) != 1 || got[0].Name != "ext-test" || m.Plugin("ext-test") == nil {
		t.Errorf("harness.opencode.plugins not parsed: %+v", got)
	}
	// every block is read the same way: no harness is the core's
	if got := m.HarnessPlugins("claude-code"); len(got) != 1 || m.Plugin("ext-test-cc") == nil {
		t.Errorf("harness.claude-code.plugins not parsed: %+v", got)
	}
	if got := HarnessLines(HarnessPieces(m)); strings.Join(got, ",") != "plugin ext-test (opencode),plugin ext-test-cc (claude-code),skill ext-test" {
		t.Errorf("pieces %v", got)
	}
	bad := mutated(t, func(m map[string]any) {
		m["harness"] = map[string]any{"claude-code": map[string]any{"plugins": []any{map[string]any{"name": "whatever"}}}}
	}, nil)
	if !strings.Contains(strings.Join(bad, "\n"), "harness.claude-code.plugins[0].name") {
		t.Errorf("a bad plugin of another harness's block: %q", bad)
	}
	// its id is checked against the release's harnesses once their set is known
	_, problems = loadMutated(t, func(m map[string]any) {
		m["harness"] = map[string]any{"nosuch": map[string]any{"plugins": []any{plugin("ext-test")}}}
	})
	if !strings.Contains(strings.Join(problems, "\n"), "harness.nosuch: nosuch is not one of the release's harnesses") {
		t.Errorf("a block for no release harness: %q", problems)
	}

	moved := mutated(t, func(m map[string]any) { m["opencode"] = map[string]any{"plugins": []any{plugin("ext-test")}} }, nil)
	if !strings.Contains(strings.Join(moved, "\n"), "opencode: unknown key") {
		t.Errorf("the top-level opencode key: %q", moved)
	}
	// what a harness keeps is in provides["agent-harness@1"]; harness.ID is what an extension gives harness ID
	bad = mutated(t, func(m map[string]any) {
		m["harness"] = map[string]any{"opencode": map[string]any{"reserved_home": []any{"~/.x"}, "env_prefixes": []any{"X_"}}}
	}, nil)
	for _, want := range []string{"harness.opencode.reserved_home: unknown key", "harness.opencode.env_prefixes: unknown key"} {
		if !strings.Contains(strings.Join(bad, "\n"), want) {
			t.Errorf("got %q, want %q", bad, want)
		}
	}
	badPlugin := mutated(t, func(m map[string]any) {
		p := plugin("ext-test")
		p["url"] = "http://x"
		m["harness"] = map[string]any{"opencode": map[string]any{"plugins": []any{p}}}
	}, nil)
	if !strings.Contains(strings.Join(badPlugin, "\n"), "harness.opencode.plugins[0].url must be an https URL") {
		t.Errorf("a plugin's problem names its new place: %q", badPlugin)
	}
}

func loadMutated(t *testing.T, edit func(m map[string]any)) (Catalog, []string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "ext-test")
	copyTree(t, "testdata/ext-test", dir)
	editManifest(t, dir, edit)
	return Load(osReader(), root, OriginOutside)
}

// A harness's data in the agents' home may be its own data folder when its own block reserves it; another extension's
// block gives nothing.
func TestAHarnessesDataInItsReservedHome(t *testing.T) {
	check := func(provides string) []string {
		m, err := Parse([]byte(`{"id": "hx", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"harness": {"run": ["/usr/bin/harness"], "as": "agents"}},
  "provides": {"agent-harness@1": {"service": "harness"`+provides+`}},
  "data": {"dirs": ["~/.local/share/abox/hx"]}}`), "hx")
		if err != nil {
			t.Fatal(err)
		}
		m.Origin = OriginAbox
		return m.Check("hx", func(string) bool { return true })
	}
	if problems := check(`, "reserved_home": ["~/.local/share/abox/hx"]`); len(problems) > 0 {
		t.Errorf("its own profile reserves it: %v", problems)
	}
	if got := strings.Join(check(""), "\n"); !strings.Contains(got, `data.dirs: "~/.local/share/abox/hx" is abox's own`) {
		t.Errorf("no reservation: %q", got)
	}
}

// The harness profile keys are agent-harness@1's only, each in its form; an alias a trusted extension's only.
func TestTheHarnessProfileKeys(t *testing.T) {
	const svc = `"harness": {"run": ["/usr/bin/harness"], "as": "agents"}`
	got := strings.Join(harnessCaseFrom(t, "hx", OriginAbox, svc), "\n")
	if got != "" {
		t.Fatalf("a bare harness: %q", got)
	}
	m, err := Parse([]byte(`{"id": "hx", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {`+svc+`},
  "provides": {"agent-harness@1": {"service": "harness", "reserved_home": ["/etc"], "env_prefixes": ["x", "ABOX_X_", "GH_", "N_"],
    "skills_link": "../up", "subscription": {"provider": "Bad Id"}, "alias": "Bad",
    "auth": {"login": ["/usr/bin/sudo"], "logout": [], "status": ["bin/missing"]}}}}`), "hx")
	if err != nil {
		t.Fatal(err)
	}
	m.Origin = OriginAbox
	all := strings.Join(m.Check("hx", func(rel string) bool { return rel == "bin/present" }), "\n")
	for _, want := range []string{`reserved_home: "/etc" must be a path`, `env_prefixes: "x" is not a variable prefix`,
		`env_prefixes: "ABOX_X_" overlaps the core's reserved names (ABOX_)`, `env_prefixes: "GH_" overlaps the core's reserved names (GH_ENTERPRISE_TOKEN)`,
		`skills_link: "../up" must be a path`, `subscription.provider: "Bad Id"`, `alias: "Bad" is not a command word`,
		`auth.login[0]: "/usr/bin/sudo" must be a file in the extension's folder`, "auth.logout is empty",
		"auth.status[0]: bin/missing is not a file"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in %q", want, all)
		}
	}
	m.Provides[HarnessContract] = Provide{Service: "harness", Alias: "hh",
		Auth: &Auth{Login: []string{"/opt/abox/hx/bin/hx", "login"}, Logout: []string{"bin/present"}, Status: []string{"bin/present"}}}
	if got := m.Check("hx", func(rel string) bool { return rel == "bin/present" }); len(got) > 0 {
		t.Errorf("a good profile: %q", got)
	}
	// the sign-in's end: a file inside its own reserved_home paths, a dotted path of keys
	good := m.Provides[HarnessContract]
	good.ReservedHome = []string{"~/.hx", "~/.hx.json"}
	for file, ok := range map[string]bool{".hx/creds.json": true, ".hx.json": true, ".hxother/creds.json": false, "../.hx/c.json": false, ".ssh/id": false} {
		for field, fieldOK := range map[string]bool{"oauth.ends_at": true, "ends": true, "oauth..x": false, "oauth.ends-at": false, "$.x": false} {
			p := good
			p.Subscription = &Subscription{Provider: "acme", Signin: &SigninFile{File: file, EndsAt: field}}
			m.Provides[HarnessContract] = p
			got := strings.Join(m.Check("hx", func(rel string) bool { return rel == "bin/present" }), "\n")
			if strings.Contains(got, "subscription.signin.file") == ok || strings.Contains(got, "subscription.signin.ends_at") == fieldOK {
				t.Errorf("signin %s %s: %q", file, field, got)
			}
		}
	}
	m.Provides[HarnessContract] = good
	m.Origin = OriginOutside
	if got := strings.Join(m.Check("hx", func(string) bool { return true }), "\n"); !strings.Contains(got, "alias: only a trusted extension") {
		t.Errorf("an outside alias: %q", got)
	}
	saved := CoreWord
	CoreWord = func(w string) bool { return w == "hh" }
	defer func() { CoreWord = saved }()
	m.Origin = OriginAbox
	if got := strings.Join(m.Check("hx", func(string) bool { return true }), "\n"); !strings.Contains(got, `alias: "hh" is one of abox's own commands`) {
		t.Errorf("a core word: %q", got)
	}
	// unset, the check falls back to CoreWords (fails closed)
	CoreWord = nil
	p := m.Provides[HarnessContract]
	p.Alias = "status"
	m.Provides[HarnessContract] = p
	if got := strings.Join(m.Check("hx", func(string) bool { return true }), "\n"); !strings.Contains(got, `alias: "status" is one of abox's own commands`) {
		t.Errorf("a core word, CoreWord unset: %q", got)
	}
	p.Alias = "hh"
	m.Provides[HarnessContract] = p
	m2, _ := Parse([]byte(`{"id": "e", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"events": {"run": ["/usr/bin/e", "{{provides.trigger@1}}"]}},
  "provides": {"trigger@1": {"service": "events", "alias": "ee"}}}`), "e")
	if got := strings.Join(m2.Check("e", func(string) bool { return true }), "\n"); !strings.Contains(got, "are a harness's (agent-harness@1) only") {
		t.Errorf("on trigger@1: %q", got)
	}
}

// A repo host declares env_prefixes as a harness does: each a variable prefix overlapping none of the core's reserved
// names; another contract's provider declares none.
func TestARepoHostDeclaresItsEnvPrefixes(t *testing.T) {
	check := func(k, prefixes string) string {
		m, err := Parse([]byte(`{"id": "rh", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"host": {"run": ["/usr/bin/host", "{{provides.`+k+`}}"]}},
  "provides": {"`+k+`": {"service": "host", "env_prefixes": [`+prefixes+`]}}}`), "rh")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(m.Check("rh", func(string) bool { return true }), "\n")
	}
	if got := check(RepoHostContract, `"GITLAB_", "GLAB_"`); strings.Contains(got, "env_prefixes") {
		t.Errorf("a repo host's own prefixes: %q", got)
	}
	got := check(RepoHostContract, `"x", "GH_", "GITHUB_", "ABOX_X_"`)
	for _, want := range []string{`env_prefixes: "x" is not a variable prefix`,
		`env_prefixes: "GH_" overlaps the core's reserved names (GH_ENTERPRISE_TOKEN)`,
		`env_prefixes: "GITHUB_" overlaps the core's reserved names (GITHUB_TOKEN)`,
		`env_prefixes: "ABOX_X_" overlaps the core's reserved names (ABOX_)`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if got := check("trigger@1", `"GITLAB_"`); !strings.Contains(got, "provides.trigger@1: env_prefixes is a harness's (agent-harness@1) or a repo host's (repo-host@1) only") {
		t.Errorf("on trigger@1: %q", got)
	}
}

// A harness's variable prefixes are reserved by its manifest, not a core list.
func TestAHarnessesEnvPrefixesAreItsManifests(t *testing.T) {
	if envIsReserved("OPENCODE_X") || envIsReserved("CLAUDE_X") {
		t.Error("the core reserves a harness's prefix by name")
	}
	cat := Catalog{"h": {ID: "h", Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Service: "s", EnvPrefixes: []string{"HH_"}}}},
		"other": {ID: "other", Agents: &Agents{Env: map[string]string{"HH_TOKEN": "x"}}}}
	if got := strings.Join(cat.checkAgentsEnv(), "\n"); !strings.Contains(got, "agents.env.HH_TOKEN starts with HH_, which the harness h reads") {
		t.Errorf("got %q", got)
	}
	// a repo host's too
	cat["gl"] = &Manifest{ID: "gl", Origin: OriginAbox, Provides: map[string]Provide{RepoHostContract: {Service: "s", EnvPrefixes: []string{"GLAB_"}}}}
	cat["other"].Agents.Env["GLAB_TOKEN"] = "x"
	if got := strings.Join(cat.checkAgentsEnv(), "\n"); !strings.Contains(got, "agents.env.GLAB_TOKEN starts with GLAB_, which the repo host gl reads (its env_prefixes)") {
		t.Errorf("got %q", got)
	}
}

// An admin kind's value: up to four extensions or one file name; a skeleton is optional (new refuses a kind without
// one).
func TestTheAdminKinds(t *testing.T) {
	for value, want := range map[string]string{
		".md": "", ".js .ts": "", "opencode.jsonc": "", "index.md": "",
		"md": "neither file extensions", ".js  .ts": "neither", ".js .js": "given twice", ".a .b .c .d .e": "neither",
		"../x.md": "neither", "dir/x.md": "neither", ".JS": "neither",
	} {
		m := &Manifest{ID: "hx", Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Service: "harness",
			Admin: &Admin{Dir: "hx", Kinds: map[string]string{"k": value}}}}}
		got := ""
		for _, p := range m.Check("hx", func(string) bool { return false }) {
			if strings.Contains(p, "admin") {
				got += p
			}
		}
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
	// its folder is its own, not one that ~/.abox holds already
	for dir, ok := range map[string]bool{"hx": true, "": false, "../hx": false, "skills": false, "state": false} {
		if err := CheckAdminDir(dir); (err == nil) != ok {
			t.Errorf("%q: %v", dir, err)
		}
	}
	for value, want := range map[string]string{".js .ts": "skeletons/k.js", "opencode.jsonc": "skeletons/opencode.jsonc"} {
		if got := (&Admin{Kinds: map[string]string{"k": value}}).Skeleton("k"); got != want {
			t.Errorf("%q: skeleton %q", value, got)
		}
	}
}
