package ext

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func treeOf(o Init, id, version string) (map[string][]byte, error) {
	files, err := o.Files(id, version)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range files {
		out[f.Path] = f.Data
	}
	return out, nil
}

func initTree(id, version string) map[string][]byte {
	tree, err := treeOf(Init{}, id, version)
	if err != nil {
		panic(err) // the plain variant is the binary's own
	}
	return tree
}

// ABOX_GOLDEN_UPDATE=1 rewrites initExample (InitExample's manifest), committed for the runner's schema test.
const initExample = "../../testdata/ext-init-example.json"

func TestInitFilesAreAValidExtension(t *testing.T) {
	want := []string{"extension.json", "icon.png", "main.ts"}
	files, err := Init{}.Files("hello", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
		if f.Exec {
			t.Errorf("%s: exec %v", f.Path, f.Exec)
		}
		if bytes.Contains(f.Data, []byte("__")) {
			t.Errorf("%s holds a token left unrendered", f.Path)
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("files %q, want %q", got, want)
	}
	tree := initTree("hello", "1.2.3")
	m, problems := LoadOutside(FilesReader("/src/hello", tree), "/src/hello", nil)
	if problems != nil {
		t.Fatal(problems)
	}
	if m.Entry != "main.ts" || m.Ops["hello"].Run != nil || strings.Contains(string(tree["extension.json"]), "$schema") {
		t.Errorf("the entry %q, ops.hello's run %q, the manifest:\n%s", m.Entry, m.Ops["hello"].Run, tree["extension.json"])
	}
	// --typecheck: the schema beside the manifest is Schema(version), named by $schema, and the entry's types are its
	// manifest's (ext types --for DIR)
	typed, _ := treeOf(Init{Typecheck: true}, "hello", "1.2.3")
	own, err := Parse(typed["extension.json"], ".")
	if err != nil {
		t.Fatal(err)
	}
	types, err := EntryTypesFor(own)
	if err != nil || !bytes.Equal(typed[SchemaFile], Schema("1.2.3")) || !bytes.Equal(typed[EntryTypesFile], types) {
		t.Errorf("the schema or the entry's types beside the manifest are not the binary's and the manifest's (%v)", err)
	}
	if !bytes.Contains(typed[EntryTypesFile], []byte("hello: Op<HelloArgs, Options>;")) {
		t.Error("the entry's types do not type ops.hello")
	}
	var schema struct {
		Schema string `json:"$schema"`
	}
	if err := json.Unmarshal(typed["extension.json"], &schema); err != nil || schema.Schema != "./"+SchemaFile {
		t.Errorf("$schema %q (%v)", schema.Schema, err)
	}
	if provides, _ := treeOf(Init{Provides: "trigger@1"}, "hello", "1.2.3"); !strings.Contains(string(provides["README.md"]), "abox 1.2.3") {
		t.Error("the README does not name abox's version")
	}
	if tree, _ := treeOf(Init{Compose: true}, "git-lfs", "1"); !strings.Contains(string(tree["extension.json"]), `"EXT_GIT_LFS_URL"`) {
		t.Errorf("git-lfs's variable: %s", tree["extension.json"])
	}
}

// Each variant validates for several ids and renders every token; TypeScript files come with the ts part.
func TestInitVariantsAreValidExtensions(t *testing.T) {
	for _, o := range []Init{{}, {Service: true}, {Compose: true}, InitExample, {Service: true, Compose: true},
		{Page: true}, {Skill: true}, {Typecheck: true}, {Provides: "trigger@1"}, {Provides: "repo-host@1"}} {
		for _, id := range []string{"hello", "my-tool", "x1", "git-lfs", "node-tools", "abcdefghijklmnopqrstuvwxyz012345"} {
			tree, err := treeOf(o, id, "1.2.3")
			if err != nil {
				t.Fatal(err)
			}
			for p, data := range tree {
				if !strings.HasPrefix(p, "contracts/") && bytes.Contains(data, []byte("__")) {
					t.Errorf("%+v %s: %s holds a token left unrendered", o, id, p)
				}
			}
			v := ValidateOutside(FilesReader("/src/"+id, tree), "/src/"+id, []string{"docker", "hindsight", "mise"})
			if o.Compose && len(id) > 24 {
				// the convention's service is services.ID; a service name has at most 24 characters
				if v.OK || !strings.Contains(strings.Join(v.Problems, "\n"), "is not a service name") {
					t.Errorf("%+v %s: %+v", o, id, v)
				}
				continue
			}
			if !v.OK || v.ID != id || v.Version != "0.1.0" {
				t.Errorf("%+v %s: %+v", o, id, v)
			}
		}
		tree, _ := treeOf(o, "hello", "1.2.3")
		ts := o.Typecheck || o.Provides != ""
		if _, ok := tree["tsconfig.json"]; ok != ts || (tree["package.json"] != nil) != ts {
			t.Errorf("%+v: tsconfig.json and package.json %v, want %v", o, ok, ts)
		}
		if ts && !strings.Contains(string(tree["tsconfig.json"]), `"main.ts", "abox-ext.d.ts"`) {
			t.Errorf("%+v: tsconfig does not include the entry and its types:\n%s", o, tree["tsconfig.json"])
		}
		for dir, on := range map[string]bool{"services/": o.Provides != ""} {
			if included := strings.Contains(string(tree["tsconfig.json"]), `"`+dir+`**/*.ts"`); included != on {
				t.Errorf("%+v: tsconfig includes %s %v, want %v", o, dir, included, on)
			}
		}
		if _, ok := tree[ComposeFile]; ok != o.Compose {
			t.Errorf("%+v: %s %v", o, ComposeFile, ok)
		}
	}
}

// The contract variants declare an own service with state folder /var/lib/ID, their tests and the registry's copies.
func TestInitProvidesAContract(t *testing.T) {
	for _, o := range []Init{{Provides: "trigger@1"}, {Provides: "repo-host@1"}} {
		tree, _ := treeOf(o, "hello", "1.2.3")
		m, problems := LoadOutside(FilesReader("/src/hello", tree), "/src/hello", nil)
		if problems != nil {
			t.Fatal(problems)
		}
		k := o.Provides
		files := []string{"test/run.ts", InitListen, InitServe, InitHostError, InitCheck, "contracts/" + k + "/contract.json", "contracts/" + k + "/fake.ts",
			"contracts/" + k + "/check.ts", "contracts/" + k + "/types.ts", "main.ts", "README.md"}
		// the handlers' types, and the types repo-host@1's types.ts imports from trigger@1
		want := []string{"contracts/trigger@1/types.ts", "contracts/" + k + "/types.ts"}
		slices.Sort(want)
		if !slices.Equal(InitTypes(k), slices.Compact(want)) {
			t.Errorf("%+v: types %q, want %q", o, InitTypes(k), slices.Compact(want))
		}
		for _, f := range files {
			if tree[f] == nil {
				t.Errorf("%+v: no %s", o, f)
			}
		}
		if !strings.Contains(string(tree["package.json"]), `"test": "node --test test/*.test.ts"`) {
			t.Errorf("%+v: package.json %s", o, tree["package.json"])
		}
		if _, ok := m.Provides[o.Provides]; !ok {
			t.Errorf("%+v: provides %+v", o, m.Provides)
		}
		own := map[string][]string{
			"trigger@1":   {"source", "{{node}} {{ext.dir}}/services/source.ts {{provides.trigger@1}} /var/lib/hello"},
			"repo-host@1": {"host", "{{node}} {{ext.dir}}/services/host.ts {{provides.repo-host@1}} /var/lib/hello {{options.remote_base}}"},
		}
		run := own[o.Provides]
		if s := m.Services[run[0]]; m.Provides[o.Provides].Service != run[0] || strings.Join(s.Run, " ") != run[1] ||
			s.Account() != AsOwn || m.StateDir() != "/var/lib/hello" {
			t.Errorf("provides: %+v %+v %q", m.Provides, s, m.StateDir())
		}
		if opt, ok := m.Options["remote_base"]; ok != (o.Provides == "repo-host@1") || ok && opt.Format != "http-url" {
			t.Errorf("%+v: the option remote_base %v %+v", o, ok, opt)
		}
	}
}

func TestInitRefusesWhatHasNoTemplate(t *testing.T) {
	for o, want := range map[Init]string{
		{Provides: "a/b@1"}:                    `--provides: contract name "a/b@1"`,
		{Provides: "Memory@1"}:                 `--provides: contract name "Memory@1"`,
		{Provides: "memory@1"}:                 "--provides memory@1 has no template. --provides takes repo-host@1 or trigger@1",
		{Provides: "trigger@2"}:                "--provides trigger@2 has no template",
		{Provides: "trigger@1"}:                "",
		{Provides: "repo-host@1"}:              "",
		{Provides: "trigger@1", Compose: true}: "--provides trigger@1 cannot be used with --compose. A template's provider",
		{}:                                     "",
	} {
		err := o.Check()
		if _, files := o.Files("hello", "1"); (err == nil) != (files == nil) || want == "" && err != nil ||
			want != "" && (err == nil || !strings.HasPrefix(err.Error(), want)) {
			t.Errorf("%+v: %v, want %q", o, err, want)
		}
	}
}

// The templates' contract copies (types.ts too), listen.ts and serve.ts equal the registry's (go:embed reaches only below this module).
// ABOX_GOLDEN_UPDATE=1 recopies; then re-record internal/cmds/extcmd's goldens.
func TestTheInitTemplatesHoldTheRegistrysContracts(t *testing.T) {
	if got := InitContracts(); !slices.Equal(got, []string{"repo-host@1", "trigger@1"}) {
		t.Fatalf("templates: %q", got)
	}
	held := []string{InitListen, InitServe, InitHostError, InitCheck}
	for _, k := range InitContracts() {
		for _, name := range []string{"types.ts", "fake.ts", "check.ts"} {
			held = append(held, "contracts/"+k+"/"+name)
		}
	}
	// every registry contract's contract.json: the contracts a client knows (BinaryContracts)
	registry, err := filepath.Glob(filepath.Join("..", "..", "..", "contracts", "*@*", "contract.json"))
	if err != nil || len(registry) < 4 {
		t.Fatalf("the registry: %q %v", registry, err)
	}
	for _, file := range registry {
		held = append(held, "contracts/"+filepath.Base(filepath.Dir(file))+"/contract.json")
	}
	copies, _ := filepath.Glob(filepath.Join("authoring", "contracts", "*@*", "contract.json"))
	if len(copies) != len(registry) {
		t.Errorf("authoring/contracts holds %d contract.json, the registry %d: copy the missing one (ABOX_GOLDEN_UPDATE=1 copies a changed one)", len(copies), len(registry))
	}
	for _, k := range []string{"trigger@1", "repo-host@1", "memory@1", "agent-harness@1", "run-state@1"} {
		if _, err := BinaryContracts()(k); err != nil {
			t.Errorf("the binary's %s: %v", k, err)
		}
	}
	if _, err := BinaryContracts()("trigger@2"); err == nil || !strings.Contains(err.Error(), "trigger@2 is not one of abox's contracts") {
		t.Errorf("trigger@2: %v", err)
	}
	for _, rel := range held {
		copied := filepath.Join("authoring", filepath.FromSlash(rel))
		registry, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
			if err := os.WriteFile(copied, registry, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if got, _ := os.ReadFile(copied); !bytes.Equal(got, registry) {
			t.Errorf("%s is not %s: ABOX_GOLDEN_UPDATE=1 go test ./internal/ext/ -run InitTemplates copies it", copied, rel)
		}
	}
	for _, k := range InitContracts() {
		if _, err := initContract(k); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Stat(authoring, path.Join(initProvides, k, "tree")); err != nil {
			t.Errorf("%s has no provider: %v", k, err)
		}
	}
}

func TestInitExampleIsCommitted(t *testing.T) {
	tree, err := treeOf(InitExample, "example", "0.0.0")
	if err != nil {
		t.Fatal(err)
	}
	got := tree["extension.json"]
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(initExample, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(initExample)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s is not ext init's manifest for example (ABOX_GOLDEN_UPDATE=1 writes it): %v", initExample, err)
	}
}

func TestIdWords(t *testing.T) {
	for id, want := range map[string]string{"hello": "Hello", "my-tool": "My tool", "x1": "X1"} {
		if got := idWords(id); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}

// `abox ext types` declares the page kit's global abox too, from web/kit/abox.d.ts.
func TestEntryTypesHoldThePageKit(t *testing.T) {
	kit, err := os.ReadFile("../../../web/kit/abox.d.ts")
	if err != nil {
		t.Fatal(err)
	}
	if types := EntryTypes(); !bytes.HasSuffix(types, kit) || !bytes.Contains(types, []byte(`declare module "abox:ext"`)) {
		t.Errorf("the entry's types do not end with web/kit/abox.d.ts:\n%s", types)
	}
	// so page.ts declares no abox of its own
	tree, _ := treeOf(Init{Page: true, Typecheck: true}, "hello", "1.2.3")
	if !strings.Contains(string(tree["tsconfig.json"]), `"page.ts"`) || strings.Contains(string(tree["page.ts"]), "declare const abox") {
		t.Errorf("tsconfig:\n%s\npage.ts:\n%s", tree["tsconfig.json"], tree["page.ts"])
	}
}

// The page kit's stub reaches an outside author with `abox ext init --page`: it writes test/kit/ (from the client's
// authoring/kit/, which scripts/dev/kit.mjs writes), byte copies of web/kit/stub.js and stub.d.ts with the kit's abox.js
// beside it, and a page test on them. test/ is the author's tooling: it never ships.
func TestTheStubShipsWithThePageTemplate(t *testing.T) {
	source := map[string]string{"abox.js": "web/public/kit/abox.js", "stub.js": "web/kit/stub.js", "stub.d.ts": "web/kit/stub.d.ts"}
	if !slices.Equal(slices.Sorted(maps.Keys(source)), PageTestKit) {
		t.Fatalf("PageTestKit is %q, the test knows %q", PageTestKit, slices.Sorted(maps.Keys(source)))
	}
	files, err := Init{Page: true}.Files("hello", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	written := map[string][]byte{}
	for _, f := range files {
		written[f.Path] = f.Data
	}
	for name, src := range source {
		want, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(src)))
		if err != nil {
			t.Fatal(err)
		}
		if !AuthorTooling("test/kit/" + name) {
			t.Errorf("test/kit/%s would ship: it is the author's tooling", name)
		}
		if !bytes.Equal(written["test/kit/"+name], want) {
			t.Errorf("ext init --page's test/kit/%s is not %s: run node scripts/dev/kit.mjs", name, src)
		}
	}
	if _, ok := written["test/page.test.tsx"]; !ok {
		t.Error("ext init --page writes no test/page.test.tsx")
	}
}
