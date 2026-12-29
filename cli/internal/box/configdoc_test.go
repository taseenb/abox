package box

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// three admin files: key orders differ, numbers as written (2.0, 1e1, 60.0), one with none of the edited blocks
var configDocFixtures = []string{
	`{"schema_version": 4, "admin_user": "a", "repos": [{"slug": "o/r", "base": "main", "timeout_min": 60.0}], "limits": {"max_fix_loops": 2.0, "max_cost_per_day_usd": 15}, "extensions": {"github": {"auth": "gh"}, "opencode": {"models": {"default": "p/m", "roles": {"plan": "p/x"}}}}}`,
	`{"extensions": {"docker": {}, "github": {"auth": "app"}, "opencode": {"models": {"roles": {"plan": "p/x", "build": "p/y"}, "small": "p/s"}}}, "limits": {"max_cost_per_day_usd": 10.0}, "repos": [{"base": "dev", "slug": "O/R"}], "admin_user": "b", "schema_version": 4}`,
	`{"admin_user": "c", "schema_version": 4}`,
}

var errNotEdited = errors.New("refused")

type configDocEdit struct {
	name string
	edit func(doc any) error
}

func refusedUnless(ok bool) error {
	if ok {
		return nil
	}
	return errNotEdited
}

func configDocEdits() []configDocEdit {
	str := func(s string) *string { return &s }
	entry := func(slug string) *Object { return DefaultRepo(slug, "main", []string{"make"}) }
	github := func() *Object { o := NewObject(); o.Set("auth", "app"); return o }
	return []configDocEdit{
		{"SetModel", func(doc any) error { return refusedUnless(EditConfig(doc).SetModel("q/n")) }},
		{"SetModel empty", func(doc any) error { return refusedUnless(EditConfig(doc).SetModel("")) }},
		{"SetSmallModel", func(doc any) error { return refusedUnless(EditConfig(doc).SetSmallModel("q/s")) }},
		{"SetAboxModel", func(doc any) error { return refusedUnless(EditConfig(doc).SetAboxModel("q/a")) }},
		{"SetAboxModel empty", func(doc any) error { return refusedUnless(EditConfig(doc).SetAboxModel("")) }},
		{"SetRole", func(doc any) error { return refusedUnless(EditConfig(doc).SetRole("build", "q/b")) }},
		{"DropRole plan", func(doc any) error { return refusedUnless(EditConfig(doc).DropRole("plan")) }},
		{"SetLimit", func(doc any) error {
			d := EditConfig(doc)
			return refusedUnless(d.SetLimit("max_fix_loops", json.Number("3")) && d.SetLimit("max_parallel_runs", "auto"))
		}},
		{"DropLimit", func(doc any) error { return refusedUnless(EditConfig(doc).DropLimit("max_cost_per_day_usd")) }},
		{"SetExtension", func(doc any) error { return refusedUnless(EditConfig(doc).SetExtension("github", github())) }},
		{"EnsureExtension", func(doc any) error {
			_, ok := EditConfig(doc).EnsureExtension("docker", NewObject())
			return refusedUnless(ok)
		}},
		{"DropExtension", func(doc any) error { return refusedUnless(EditConfig(doc).DropExtension("github")) }},
		{"ExtensionEntry auth", func(doc any) error {
			e, _ := EditConfig(doc).ExtensionEntry("github")
			o, ok := e.(*Object)
			if ok {
				o.Set("auth", "app")
			}
			return refusedUnless(ok)
		}},
		{"AddRepo", func(doc any) error { return refusedUnless(EditConfig(doc).AddRepo(entry("o/r"))) }},
		{"AddRepo new", func(doc any) error { return refusedUnless(EditConfig(doc).AddRepo(entry("n/w"))) }},
		{"AppendRepo", func(doc any) error { return refusedUnless(EditConfig(doc).AppendRepo(entry("o/r"))) }},
		{"DropRepo", func(doc any) error {
			found, ok := EditConfig(doc).DropRepo("o/r")
			return refusedUnless(ok && found)
		}},
		{"SetRepoFields", func(doc any) error {
			found, ok := EditConfig(doc).SetRepoFields("o/r", RepoFields{Base: str("dev")})
			return refusedUnless(ok && found)
		}},
	}
}

func applyConfigDocEdits(t *testing.T, edits []configDocEdit) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, e := range edits {
		for _, src := range configDocFixtures {
			doc, err := ParseDoc([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if err := e.edit(doc); err != nil {
				out[e.name] = append(out[e.name], err.Error())
				continue
			}
			out[e.name] = append(out[e.name], string(Format(doc)))
		}
	}
	return out
}

// Each edit, applied to the three fixtures, gives the bytes the old helpers gave (the golden was recorded from them).
func TestConfigDocEditsKeepTheBytes(t *testing.T) {
	const golden = "testdata/configdoc-edits.json"
	data, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	got := applyConfigDocEdits(t, configDocEdits())
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		data, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(golden, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if len(got) != len(want) {
		t.Errorf("%d edits, the golden has %d", len(got), len(want))
	}
	for name, w := range want {
		for i := range w {
			if i >= len(got[name]) || got[name][i] != w[i] {
				t.Errorf("%s, fixture %d:\n got %v\nwant %s", name, i, got[name], w[i])
			}
		}
	}
}

// A document that is not an object takes no edit.
func TestAConfigDocThatIsNotAnObjectRefusesItsEdits(t *testing.T) {
	for _, src := range []string{`[1]`, `"x"`, `null`} {
		doc, _ := ParseDoc([]byte(src))
		d := EditConfig(doc)
		if d.IsObject() || d.SetModel("a/b") || d.SetLimit("max_fix_loops", 1) || d.AppendRepo(NewObject()) {
			t.Errorf("%s was edited", src)
		}
		if _, ok := d.Extensions(); ok {
			t.Errorf("%s has extensions", src)
		}
	}
}

func TestNewConfigDocIsTheInstallSkeleton(t *testing.T) {
	want := `{
  "schema_version": 4,
  "admin_user": "tester",
  "harness": "opencode",
  "repos": [],
  "mentions": {
    "prefix": "/abox"
  },
  "providers": {
    "x": {}
  },
  "limits": {
    "max_fix_loops": 2,
    "max_cost_per_run_usd": 2,
    "max_cost_per_day_usd": 15
  },
  "extensions": {
    "opencode": {
      "models": {
        "default": "c/d",
        "small": "e/f"
      }
    }
  }
}
`
	got := string(NewConfigDoc("tester", SeededFor(`{"model":"a/b","providers":{"x":{}},"roles":{"lead":"a/b"}}`, "c/d", "e/f", "opencode")).Bytes())
	if got != want {
		t.Errorf("%s", got)
	}
}

// OfHarness's model edits act on that harness's models, the default's untouched; a harness the document
// does not hold has no place for a model, and no edit adds it.
func TestAConfigDocEditsAnotherHarnesssModels(t *testing.T) {
	src := `{"harness": "opencode", "extensions": {"opencode": {"models": {"default": "acme/big"}}, "claude-code": {}}}`
	doc, err := ParseDoc([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	d := EditConfig(doc)
	claude := d.OfHarness("claude-code")
	if got := claude.ModelsHarness(); got != "claude-code" {
		t.Fatalf("ModelsHarness: %q", got)
	}
	if !claude.SetModel("anthropic/claude-sonnet-5-5") || !claude.SetSmallModel("anthropic/claude-haiku-5-5") ||
		!claude.SetRole("reviewer", "anthropic/claude-opus-5-5") || !claude.DropRole("reviewer") {
		t.Fatal("an edit of Claude's models failed")
	}
	cfg := ConfigFrom(d.Doc())
	if got := cfg.ForHarness("claude-code").Models; got.Default != "anthropic/claude-sonnet-5-5" || got.Small != "anthropic/claude-haiku-5-5" || len(got.Roles) != 0 {
		t.Errorf("Claude's models: %+v", got)
	}
	if cfg.Harness != "opencode" || cfg.Models.Default != "acme/big" || cfg.Models.Small != "" {
		t.Errorf("the default's models changed: %s %+v", cfg.Harness, cfg.Models)
	}
	if got := d.OfHarness("").ModelsHarness(); got != "opencode" {
		t.Errorf("no harness given: %q", got)
	}

	one, _ := ParseDoc([]byte(`{"extensions": {"opencode": {}}}`))
	absent := EditConfig(one).OfHarness("claude-code")
	if absent.ModelsHarness() != "" || absent.SetModel("anthropic/claude-sonnet-5-5") || absent.SetRole("lead", "a/b") {
		t.Error("a harness the document does not hold took a model")
	}
	if strings.Contains(string(Format(one)), "claude-code") {
		t.Errorf("an edit added the harness: %s", Format(one))
	}
}
