package ext

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The release's install.json: Memory asked about, github added by every install.
func TestTheReleasesInstallChoices(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "extensions")
	cat, problems := Load(sys.OSFS{NoSync: true}, dir, OriginAbox)
	if problems != nil {
		t.Fatal(problems)
	}
	in, problems := ReadInstalls(sys.OSFS{NoSync: true}, dir, cat)
	if problems != nil {
		t.Fatal(problems)
	}
	if q := in.Question("hindsight"); q != "Enable Memory (long-term memory for the agents, about 2 GB)?" || in.Default("hindsight") {
		t.Errorf("hindsight: %q", q)
	}
	if !in.Default("github") || in.Question("github") != "" || in.Default("docker") || in.Question("mise") != "" {
		t.Errorf("the choices: %+v", in)
	}
	// the installer's harnesses, in their names' order; opencode is the fallback of an install that asks nothing and names
	// none, and each has a line for the install's question
	if !slices.Equal(in.Harnesses(), []string{"claude-code", "opencode"}) || in.DefaultHarness() != "opencode" || in.Default("opencode") {
		t.Errorf("the harness choice: %+v", in.Harness)
	}
	for _, id := range in.Harnesses() {
		if in.HarnessAbout(id) == "" {
			t.Errorf("%s has no line for the install's question", id)
		}
	}
}

func TestInstallChoicesRefused(t *testing.T) {
	cat := Catalog{"hello": {ID: "hello", Origin: OriginAbox}, "outside": {ID: "outside", Origin: OriginOutside}}
	cases := []struct{ name, file, want string }{
		{"not in the catalog", `{"ghost": {"default": true}}`, "install.json: ghost: not one of the release's extensions"},
		{"an outside extension", `{"outside": {"default": true}}`, "install.json: outside: not one of the release's extensions"},
		{"both", `{"hello": {"ask": "Add it?", "default": true}}`, "hello: ask or default, not both"},
		{"neither", `{"hello": {}}`, "hello: ask is empty"},
		{"an empty question", `{"hello": {"ask": " "}}`, "hello: ask is empty"},
		{"a question on two lines", `{"hello": {"ask": "Add it?\nReally?"}}`, "hello: ask is not one line of text"},
		{"a question too long", `{"hello": {"ask": "` + strings.Repeat("a", 161) + `"}}`, "hello: ask has 161 characters (160 at most)"},
		{"an unknown key", `{"hello": {"defualt": true}}`, `install.json:1:12: hello.defualt: unknown key. Did you mean "default"?`},
		{"a type", `{"hello": {"default": "yes"}}`, "hello.default: "},
		{"a harness not in the catalog", `{"harness": {"choices": ["ghost"], "default": "ghost"}}`, "harness.choices: ghost is not one of the release's extensions"},
		{"a harness that provides none", `{"harness": {"choices": ["hello"], "default": "hello"}}`, "harness.choices: hello provides no agent-harness@1"},
		{"a default not chosen", `{"harness": {"choices": [], "default": "hello"}}`, "harness.default hello is not one of harness.choices"},
		{"a line on no choice", `{"harness": {"choices": [], "about": {"hello": "Hi"}}}`, "harness.about.hello: not one of harness.choices"},
		{"an empty line", `{"harness": {"choices": ["hello"], "about": {"hello": " "}}}`, "harness.about.hello is empty"},
		{"a line on two lines", `{"harness": {"choices": ["hello"], "about": {"hello": "Hi\nthere"}}}`, "harness.about.hello is not one line of text"},
		{"a line too long", `{"harness": {"choices": ["hello"], "about": {"hello": "` + strings.Repeat("a", 161) + `"}}}`, "harness.about.hello has 161 characters (160 at most)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, problems := ReadInstalls(FilesReader("/x", map[string][]byte{InstallFile: []byte(c.file)}), "/x", cat)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in %q", c.want, problems)
			}
		})
	}
	if in, problems := ReadInstalls(FilesReader("/x", map[string][]byte{}), "/x", cat); problems != nil || len(in.Exts) != 0 {
		t.Errorf("no install.json: %v %q", in, problems)
	}
}
