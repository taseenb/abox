package ext

import (
	"github.com/taseenb/abox/cli/internal/box"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheGuardRailsKeepAboxsOwn(t *testing.T) {
	set := func(keys []string, v any) func(m map[string]any) {
		return func(m map[string]any) {
			at := m
			for _, k := range keys[:len(keys)-1] {
				if at[k] == nil {
					at[k] = map[string]any{}
				}
				at = at[k].(map[string]any)
			}
			at[keys[len(keys)-1]] = v
		}
	}
	file := func(i int, target string) func(m map[string]any) {
		return func(m map[string]any) { m["files"].([]any)[i].(map[string]any)["target"] = target }
	}
	env := func(name string) func(m map[string]any) { return set([]string{"agents", "env", name}, "x") }
	skillAs := func(name string) func(dir string) {
		return func(dir string) {
			skills := filepath.Join(dir, "skills")
			_ = os.Rename(filepath.Join(skills, "ext-test"), filepath.Join(skills, name))
			_ = os.WriteFile(filepath.Join(skills, name, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: d\n---\n"), 0o644)
		}
	}
	skillFile := func(data string) func(dir string) {
		return func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, "skills", "ext-test", "SKILL.md"), []byte(data), 0o644)
		}
	}
	cases := []struct {
		name    string
		id      string
		edit    func(m map[string]any)
		payload func(dir string)
		want    string
	}{
		{"an id over abox's units", "admin", nil, nil, `id "admin": its unit names (abox-admin…) overlap with the names of abox's own units. Choose another id`},
		{"an id over a unit of abox's", "web", nil, nil, `id "web": its unit names (abox-web…) overlap with the names of abox's own`},
		// the core's units: an extension of their name would share their units' names
		{"the core's agentd", "agentd", nil, nil, `id "agentd": its unit names (abox-agentd…) overlap with the names of abox's own`},
		{"an id over the transient units", "run", nil, nil, `id "run": its unit names (abox-run…) overlap with the names of abox's own`},
		{"an id inside the transient units", "hook-x", nil, nil, `id "hook-x": its unit names (abox-hook-x…) overlap with the names of abox's own`},
		{"an id inside the op units", "op-github", nil, nil, `id "op-github": its unit names (abox-op-github…) overlap with the names of abox's own`},
		{"an id over the export checks", "exports", nil, nil, `id "exports": its unit names (abox-exports…) overlap with the names of abox's own`},
		{"an id over the command checks", "check", nil, nil, `id "check": its unit names (abox-check…) overlap with the names of abox's own`},
		{"an id over the credential probes", "probe", nil, nil, `id "probe": its unit names (abox-probe…) overlap with the names of abox's own`},
		{"an id over abox's credentials", "secrets", nil, nil, `id "secrets": its credential names (secrets_…) overlap with the names of abox's own credentials. Choose another id`},
		{"an id inside the providers' keys", "provider-x", nil, nil, `id "provider-x": its credential names (provider_x_…) overlap with the names of abox's own`},
		{"an agents' service abox removes", "dev-x", nil, nil,
			`services.agent: an extension whose id starts with dev- cannot have an agents' service, because abox removes the dev-*.service user units at every apply`},
		{"abox's instance record", "", file(0, "/etc/abox/instance.json"), nil,
			`files[0].target: "/etc/abox/instance.json" is not under /etc/abox/ext/ext-test/ or /opt/abox/tools/ext-test/`},
		{"abox's binary", "", file(0, "/opt/abox/bin/abox"), nil, `files[0].target: "/opt/abox/bin/abox" is not under`},
		{"a login link", "", file(0, "/etc/abox/web/grants/x"), nil, `files[0].target: "/etc/abox/web/grants/x" is not under`},
		{"abox's state", "", file(0, "/var/lib/abox/x"), nil, `files[0].target: "/var/lib/abox/x" is not under`},
		{"another extension's folder", "", file(0, "/etc/abox/ext/docker/x"), nil, `files[0].target: "/etc/abox/ext/docker/x" is not under`},
		{"the namespace itself", "", file(0, "/opt/abox/tools/ext-test"), nil, `files[0].target: "/opt/abox/tools/ext-test" is not under`},
		{"OpenCode's own configuration", "", file(1, "~/.config/opencode/opencode.json"), nil, `"~/.config/opencode/opencode.json" is the harness opencode's (its reserved_home)`},
		{"the shell's startup file", "", file(1, "~/.bashrc"), nil, `files[1].target: "~/.bashrc" is abox's own`},
		{"a user unit by hand", "", file(1, "~/.config/systemd/user/x.service"), nil, `files[1].target: "~/.config/systemd/user/x.service" is abox's own`},
		{"the agents' path in abox's", "", set([]string{"agents", "path"}, []any{"~/.local/share/abox/bin"}), nil,
			`agents.path: "~/.local/share/abox/bin" is abox's own`},
		{"the agents' path in abox's tree", "", set([]string{"agents", "path"}, []any{"/opt/abox/bin"}), nil,
			`agents.path: "/opt/abox/bin" is not under /etc/abox/ext/ext-test/ or /opt/abox/tools/ext-test/`},
		{"an agents' dir of abox's", "", set([]string{"agents", "dirs"}, []any{".config/opencode"}), nil, `"~/.config/opencode" is the harness opencode's (its reserved_home)`},
		{"a check reading a harness's file", "", set([]string{"checks"}, []any{map[string]any{"command": []any{"/usr/bin/true"}, "reads": []any{"~/.local/share/opencode/auth.json"}}}), nil,
			`"~/.local/share/opencode/auth.json" is the harness opencode's (its reserved_home)`},
		{"an agents' dir around abox's", "", set([]string{"agents", "dirs"}, []any{".local"}), nil, `agents.dirs: "~/.local" is abox's own`},
		{"another extension's token", "", set([]string{"credentials"}, map[string]any{"github_token": map[string]any{"generate": "hex32"}}), nil,
			`credentials: "github_token" is not named after the extension (ext_test_NAME)`},
		{"a provider's key", "", set([]string{"credentials"}, map[string]any{"provider_openai": map[string]any{"generate": "hex32"}}), nil,
			`credentials: "provider_openai" is not named after the extension (ext_test_NAME)`},
		{"abox's state as data", "", set([]string{"data", "dirs"}, []any{"/var/lib/abox"}), nil, `data.dirs: "/var/lib/abox" is abox's own`},
		{"inside abox's state", "", set([]string{"data", "dirs"}, []any{"/var/lib/abox/upgrades"}), nil, `data.dirs: "/var/lib/abox/upgrades" is abox's own`},
		{"the web's state", "", set([]string{"data", "dirs"}, []any{"/var/lib/abox-web"}), nil, `data.dirs: "/var/lib/abox-web" is abox's own`},
		{"the final backups", "", set([]string{"data", "dirs"}, []any{"/var/backups/abox"}), nil, `data.dirs: "/var/backups/abox" is abox's own`},
		{"the agents' working trees", "", set([]string{"data", "dirs"}, []any{"~/workspace"}), nil, `data.dirs: "~/workspace" is abox's own`},
		{"around abox's in the home", "", set([]string{"data", "dirs"}, []any{"~/.config"}), nil, `data.dirs: "~/.config" is abox's own`},
		{"a proxy", "", env("HTTPS_PROXY"), nil, `agents.env: HTTPS_PROXY is reserved, because it would reach the harness server`},
		{"a CA", "", env("NODE_EXTRA_CA_CERTS"), nil, `agents.env: NODE_EXTRA_CA_CERTS is reserved`},
		{"a CA file", "", env("SSL_CERT_FILE"), nil, `agents.env: SSL_CERT_FILE is reserved`},
		{"a shell's startup", "", env("BASH_ENV"), nil, `agents.env: BASH_ENV is reserved`},
		{"git's", "", env("GIT_SSH_COMMAND"), nil, `agents.env: GIT_SSH_COMMAND is reserved`},
		{"bun's", "", env("BUN_INSTALL"), nil, `agents.env: BUN_INSTALL is reserved`},
		{"an XDG folder", "", env("XDG_CONFIG_HOME"), nil, `agents.env: XDG_CONFIG_HOME is reserved`},
		// a skill is its folder's skills/NAME/SKILL.md, no key
		{"a skill's folder not a skill name", "", nil, skillAs("BAD NAME"), `skills/BAD NAME: "BAD NAME" is not a skill name`},
		{"a skill without its SKILL.md", "", nil, func(dir string) { _ = os.Remove(filepath.Join(dir, "skills", "ext-test", "SKILL.md")) },
			`skills/ext-test: a skill needs its SKILL.md`},
		{"a file for a skill", "", nil, func(dir string) { _ = os.WriteFile(filepath.Join(dir, "skills", "notes.md"), []byte("x\n"), 0o644) },
			`skills/notes.md: "notes.md" is not a skill name`},
		{"the old key", "", set([]string{"harness", "opencode", "skills"}, []any{"opencode/skills/ext-test/SKILL.md"}), nil, `skills: unknown key`},
		{"a skill without front matter", "", nil, skillFile("# no front matter\n"), `extension ext-test: skills/ext-test/SKILL.md: line 1: front matter must open with ---`},
		{"a skill named otherwise", "", nil, skillFile("---\nname: other\ndescription: d\n---\n"), `skills/ext-test/SKILL.md: line 2: name must be ext-test`},
		{"a skill over the totals", "", nil, skillFile("---\nname: ext-test\ndescription: d\n---\n" + strings.Repeat("x", 8<<20)),
			`skills/ext-test: more than 4096 files or 8 MiB`},
		{"a skill with a link", "", nil, func(dir string) {
			_ = os.Symlink("/etc/shadow", filepath.Join(dir, "skills", "ext-test", "shadow"))
		}, `skills/ext-test/shadow: only plain files and directories`},
		{"a skill holding a key", "", nil, skillFile("---\nname: ext-test\ndescription: d\n---\nghp_" + strings.Repeat("a", 36) + "\n"),
			`skills/ext-test/SKILL.md: line 5: looks like a credential`},
		{"a health command", "", set([]string{"health"}, map[string]any{"command": []any{"true"}}), nil, `health: unknown key`},
		{"OpenCode agents", "", set([]string{"harness", "opencode", "agents"}, []any{"files/agent.json"}), nil, `agents: unknown key`},
		{"a generated folder", "", set([]string{"harness", "opencode", "generated"}, "/etc/abox/x"), nil, `generated: unknown key`},
		{"a control character in a default", "", set([]string{"options", "greeting", "default"}, "a\nb"), nil,
			`options.greeting: default: a control character is not allowed`},
		{"a control character in an enum", "", set([]string{"options", "level", "enum"}, []any{"low", "hi\x1bgh"}), nil,
			`options.level: enum: a control character is not allowed`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id := c.id
			if id == "" {
				id = "ext-test"
			}
			problems := mutatedAs(t, id, c.edit, c.payload)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
}

// A skill's files have no size limit (references may be long pages); the secret scan skips abox's own skills, whose
// vendored references hold example keys.
func TestTheSecretScanReadsOutsideSkills(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ext-test")
	copyTree(t, filepath.Join("testdata", "ext-test"), dir)
	refs := filepath.Join(dir, "skills", "ext-test", "references")
	_ = os.MkdirAll(refs, 0o755)
	_ = os.WriteFile(filepath.Join(refs, "long.md"), []byte(strings.Repeat("a long page\n", 40<<10)), 0o644)
	if _, problems := Load(osReader(), root, OriginOutside); problems != nil {
		t.Fatalf("a long reference: %q", problems)
	}
	_ = os.WriteFile(filepath.Join(refs, "keys.md"), []byte("export KEY=ghp_"+strings.Repeat("a", 36)+"\n"), 0o644)
	want := []string{"extension ext-test: skills/ext-test/references/keys.md: line 1: looks like a credential: keep secrets out of these files"}
	if _, problems := Load(osReader(), root, OriginOutside); !reflect.DeepEqual(problems, want) {
		t.Fatalf("outside: %q", problems)
	}
	if _, problems := Load(osReader(), root, OriginAbox); problems != nil {
		t.Fatalf("abox's own: %q", problems)
	}
}

// abox's own skills are checked by the tree's tests and ext validate; outside skills at each load.
func TestAboxsOwnSkillsAreCheckedByValidate(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ext-test")
	copyTree(t, filepath.Join("testdata", "ext-test"), dir)
	_ = os.WriteFile(filepath.Join(dir, "skills", "ext-test", "SKILL.md"), []byte("# no front matter\n"), 0o644)
	want := "extension ext-test: skills/ext-test/SKILL.md: line 1: front matter must open with ---"
	if _, problems := Load(osReader(), root, OriginAbox); problems != nil {
		t.Errorf("abox's own, loaded: %q", problems)
	}
	if _, problems := Load(osReader(), root, OriginOutside); !strings.Contains(strings.Join(problems, "\n"), want) {
		t.Errorf("an outside one, loaded: %q", problems)
	}
	if v := Validate(osReader(), dir); v.OK || !strings.Contains(strings.Join(v.Problems, "\n"), want) {
		t.Errorf("validated: %+v", v)
	}
}

func TestTwoExtensionsDeclareNothingTwice(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"a home file", func(m map[string]any) {
			m["files"] = []any{map[string]any{"source": "x", "target": "~/.config/ext-test/agent.json", "mode": "0644"}}
		}, `extension ext-test: files: "~/.config/ext-test/agent.json" is declared by ext-dep too`},
		{"a skill", func(map[string]any) {}, `extension ext-test: skills: "ext-test" is declared by ext-dep too`},
		{"a data dir around another's", func(m map[string]any) { m["data"] = map[string]any{"dirs": []any{"/var/lib/ext-test/x"}} },
			`extension ext-test: data.dirs: "/var/lib/ext-test" is around ext-dep's "/var/lib/ext-test/x"`},
		{"the same data dir", func(m map[string]any) { m["data"] = map[string]any{"dirs": []any{"/var/lib/ext-test"}} },
			`extension ext-test: data.dirs: "/var/lib/ext-test" is declared by ext-dep too`},
	} {
		t.Run(c.name, func(t *testing.T) {
			problems := twoExtensions(t, c.edit)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
}

// Unit names follow the id, so two extensions meet only where an id and service make the other's: a-b with c and a with
// b-c.
func TestTwoExtensionsWriteNoUnitTwice(t *testing.T) {
	agents := map[string]Service{"c": {Run: []string{"/bin/true"}, As: AsAgents}}
	system := map[string]Service{"b-c": {Run: []string{"/bin/true"}}}
	cat := Catalog{"a-b": {ID: "a-b", Services: agents}, "a": {ID: "a", Services: map[string]Service{"b-c": agents["c"]}},
		"x-y": {ID: "x-y", Services: map[string]Service{"z": system["b-c"]}}, "x": {ID: "x", Services: map[string]Service{"y-z": system["b-c"]}}}
	got := strings.Join(cat.checkDeclared(), "\n")
	for _, want := range []string{`extension a-b: services: "a-b-c.service" is declared by a too`,
		`extension x-y: services: "abox-x-y-z.service" is declared by x too`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

func twoExtensions(t *testing.T, edit func(m map[string]any)) []string {
	t.Helper()
	root := t.TempDir()
	for _, id := range []string{"ext-test", "ext-dep"} {
		copyTree(t, filepath.Join("testdata", id), filepath.Join(root, id))
	}
	dep := filepath.Join(root, "ext-dep")
	for _, rel := range []string{"x", "skills/ext-test/SKILL.md"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dep, rel)), 0o755)
		_ = os.WriteFile(filepath.Join(dep, rel), []byte("---\nname: ext-test\ndescription: d\n---\n"), 0o644)
	}
	editManifest(t, dep, edit)
	_, problems := Load(osReader(), root, OriginOutside)
	return problems
}

// Every transient unit named after a variable part has its prefix reserved, so no id namespace covers another's
// transient units.
func TestEveryTransientUnitPrefixIsReserved(t *testing.T) {
	format := regexp.MustCompile(`"(abox-[a-z]+-)(%s|"\s*\+)`)
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range format.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "abox-mark-" && !slices.Contains(box.CoreUnitPrefixes, m[1]) { // the export check's mark, not a unit
				t.Errorf("%s: the unit prefix %s is not in box.CoreUnitPrefixes", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// agents.path may name the extension's own npm package folder (at or below its `to`), nowhere else under /opt/abox.
func TestTheAgentsPathMayNameItsPackagesFolder(t *testing.T) {
	pkg := func(path string) func(m map[string]any) {
		return func(m map[string]any) {
			m["packages"] = map[string]any{"npm": []any{map[string]any{"name": "ext-test-cli", "version": "1.0.0",
				"integrity": map[string]any{"any": "sha512-" + strings.Repeat("A", 86) + "=="}, "to": "/opt/abox/ext-test/"}}}
			m["agents"] = map[string]any{"path": []any{path}}
		}
	}
	if problems := strings.Join(mutatedAs(t, "ext-test", pkg("/opt/abox/ext-test/bin"), nil), "\n"); strings.Contains(problems, "agents.path") {
		t.Errorf("the package's folder refused:\n%s", problems)
	}
	if problems := strings.Join(mutatedAs(t, "ext-test", pkg("/opt/abox/ext-testx/bin"), nil), "\n"); !strings.Contains(problems, `agents.path: "/opt/abox/ext-testx/bin" is not under`) {
		t.Errorf("another folder taken:\n%s", problems)
	}
}
