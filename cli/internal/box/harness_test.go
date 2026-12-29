package box

import (
	"strings"
	"testing"
)

// The box's harness is the one its configuration's extensions hold; another beside it is valid, its models checked.
func TestTheHarnessIsTheOneTheConfigurationHolds(t *testing.T) {
	doc, err := ParseDoc([]byte(`{"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := ConfigFrom(doc)
	if c.Harness != "claude-code" || c.Models.Default != "anthropic/claude-sonnet-5-5" || c.ModelsKey() != "extensions.claude-code.models" {
		t.Fatalf("harness %q, default %q, key %q", c.Harness, c.Models.Default, c.ModelsKey())
	}
	if DefaultProvider([]byte(`{"extensions":{"claude-code":{"models":{"default":"anthropic/claude-opus-5-5"}}}}`)) != "anthropic" {
		t.Fatal("the default provider is not read from the claude-code harness")
	}
	// no harness is a state: a configuration naming none has none, and no place for a model
	if got := HarnessIn(nil); got != "" {
		t.Fatalf("no extensions: %q, want none", got)
	}
	bare, _ := ParseDoc([]byte(`{"extensions":{"github":{}}}`))
	if c := ConfigFrom(bare); c.Harness != "" || c.ModelsKey() != "" || c.Models.Default != "" {
		t.Fatalf("no harness: harness %q, key %q, default %q", c.Harness, c.ModelsKey(), c.Models.Default)
	}
	for _, p := range Validate(doc) {
		if strings.HasPrefix(p.Path, "extensions") {
			t.Errorf("unexpected problem: %s: %s", p.Path, p.Message)
		}
	}
	// a second harness beside the default is valid, and each harness's models are checked
	both, _ := ParseDoc([]byte(`{"extensions":{"opencode":{},"claude-code":{"models":{"default":"anthropic/x"}}}}`))
	for _, p := range Validate(both) {
		if strings.HasPrefix(p.Path, "extensions") || strings.HasPrefix(p.Path, "harness") {
			t.Errorf("two harnesses: %s: %s", p.Path, p.Message)
		}
	}
	named, _ := ParseDoc([]byte(`{"harness":"opencode","extensions":{"opencode":{"models":{"default":"deepseek/x"}},` +
		`"claude-code":{"models":{"default":"sonnet","roles":{"nope":"anthropic/x"}}}}}`))
	got := map[string]string{}
	for _, p := range Validate(named) {
		if strings.HasPrefix(p.Path, "extensions") {
			got[p.Path] = p.Message
		}
	}
	want := map[string]string{"extensions.claude-code.models.default": "must be provider/model",
		"extensions.claude-code.models.roles.nope": "is not a role (expected " + strings.Join(Roles, ", ") + ")"}
	if len(got) != len(want) || got["extensions.claude-code.models.default"] != want["extensions.claude-code.models.default"] ||
		got["extensions.claude-code.models.roles.nope"] != want["extensions.claude-code.models.roles.nope"] {
		t.Fatalf("the other harness's models: %v", got)
	}
}

// The API-key mode: a sealed provider_anthropic is one of the harness unit's keys when its models name anthropic.
func TestTheClaudeCodeHarnessLoadsTheSealedAnthropicKey(t *testing.T) {
	doc, _ := ParseDoc([]byte(`{"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`))
	keys := Keys{Has: func(name string) bool { return name == "provider_anthropic" }}
	pairs := CredentialPairs(ConfigFrom(doc), keys, "/etc/credstore.encrypted")
	if len(pairs) != 1 || pairs[0].Name != "provider_anthropic" {
		t.Fatalf("pairs: %v", pairs)
	}
}

// The root harness names the default; with none, the one harness under extensions is.
func TestTheRootHarnessNamesTheDefault(t *testing.T) {
	both, _ := ParseDoc([]byte(`{"harness":"opencode","extensions":{"claude-code":{},"opencode":{"models":{"default":"p/m"}}}}`))
	if c := ConfigFrom(both); c.Harness != "opencode" || c.Models.Default != "p/m" {
		t.Fatalf("harness %q, default %q", c.Harness, c.Models.Default)
	}
	// a key naming no harness there reads as none: the one under extensions is the default (the validation refuses it)
	gone, _ := ParseDoc([]byte(`{"harness":"claude-code","extensions":{"opencode":{}}}`))
	if got := HarnessIn(gone); got != "opencode" {
		t.Fatalf("a harness not installed: %q", got)
	}
}

// The first harness's add names it the default; removing the default drops the key; other extensions leave it alone.
func TestTheEditsKeepTheRootHarness(t *testing.T) {
	doc, _ := ParseDoc([]byte(`{"schema_version":4,"admin_user":"a","repos":[],"extensions":{"github":{}}}`))
	d := EditConfig(doc)
	if added, ok := d.EnsureExtension("docker", NewObject()); !added || !ok || field(doc, "harness") != nil {
		t.Fatalf("an extension that is no harness: %s", d.Bytes())
	}
	if added, ok := d.EnsureExtension("opencode", NewObject()); !added || !ok {
		t.Fatal("not added")
	}
	if got := strings.TrimSpace(string(FormatCompact(doc))); got != `{"schema_version":4,"admin_user":"a","harness":"opencode","repos":[],"extensions":{"github":{},"docker":{},"opencode":{}}}` {
		t.Fatalf("after the harness's add: %s", got)
	}
	d.DropExtension("docker")
	if field(doc, "harness") != "opencode" {
		t.Fatalf("another extension's removal: %s", d.Bytes())
	}
	d.DropExtension("opencode")
	if got := strings.TrimSpace(string(FormatCompact(doc))); got != `{"schema_version":4,"admin_user":"a","repos":[],"extensions":{"github":{}}}` {
		t.Fatalf("after the last harness's removal: %s", got)
	}
	// a file that names no harness keeps the one it holds as the default when another is added (claude-code sorts first)
	for name, add := range map[string]func(d *ConfigDoc){
		"EnsureExtension": func(d *ConfigDoc) { d.EnsureExtension("claude-code", NewObject()) },
		"SetExtension":    func(d *ConfigDoc) { d.SetExtension("claude-code", NewObject()) },
	} {
		unnamed, _ := ParseDoc([]byte(`{"schema_version":4,"admin_user":"a","extensions":{"opencode":{}}}`))
		add(EditConfig(unnamed))
		if got := field(unnamed, "harness"); got != "opencode" {
			t.Errorf("%s of a second harness: the default is %v, want opencode", name, got)
		}
	}
}

// A configuration as another harness reads it has that harness's models; as its default, or none, it is itself.
func TestAConfigurationForAnotherHarnessHasItsModels(t *testing.T) {
	doc, err := ParseDoc([]byte(`{"schema_version": 4, "harness": "opencode", "extensions": {
		"opencode": {"models": {"default": "alpha/m1"}}, "claude-code": {"models": {"default": "beta/m2", "small": "beta/s"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := ConfigFrom(doc)
	if c.ForHarness("opencode") != c || c.ForHarness("") != c {
		t.Error("the default's or none's is not the configuration itself")
	}
	other := c.ForHarness("claude-code")
	if other.Harness != "claude-code" || other.Models.Default != "beta/m2" || strings.Join(other.Referenced(), " ") != "beta" {
		t.Errorf("claude-code's: %s %+v %v", other.Harness, other.Models, other.Referenced())
	}
	if c.Models.Default != "alpha/m1" || strings.Join(c.Referenced(), " ") != "alpha" {
		t.Errorf("the default's changed: %+v", c.Models)
	}
	if none := c.ForHarness("absent"); none.Models.Default != "" || len(none.Referenced()) != 0 {
		t.Errorf("a harness the configuration does not hold: %+v", none.Models)
	}
}
