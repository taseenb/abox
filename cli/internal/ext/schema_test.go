package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// schemaFile is the committed copy of the schema for this tree's VERSION (the runner's test reads it with ajv);
// ABOX_GOLDEN_UPDATE=1 rewrites it.
const schemaFile = "../../testdata/extension.schema.json"

func treeVersion(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestSchema(t *testing.T) {
	got := Schema(treeVersion(t))
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(schemaFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is not ext.Schema(VERSION): ABOX_GOLDEN_UPDATE=1 go test ./internal/ext -run TestSchema writes it", schemaFile)
	}
	var doc map[string]any
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"$schema": SchemaDraft, "$id": "urn:abox:extension:1.2.3", "x-abox-version": "1.2.3"} {
		var d map[string]any
		_ = json.Unmarshal(Schema("1.2.3"), &d)
		if d[k] != want {
			t.Errorf("%s = %v, want %s", k, d[k], want)
		}
	}
	if bytes.Contains(got, []byte("\\u003c")) {
		t.Error("the schema escapes < (the descriptions say <id>)")
	}
}

func TestSchemaCoversTheManifest(t *testing.T) {
	g := schemaWalk()
	if len(g.missing) > 0 {
		t.Errorf("paths without a text in schemaText: %v", g.missing)
	}
	var unused []string
	for k := range schemaText {
		if !g.used[k] {
			unused = append(unused, k)
		}
	}
	walked := map[string]bool{}
	for _, p := range g.walked {
		walked[p] = true
	}
	for k := range schemaRules {
		if !walked[k] {
			unused = append(unused, k)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		t.Errorf("texts or rules for paths the walk never meets: %v", unused)
	}
	var doc struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal(Schema("0.0.0"), &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"$schema", "format", "id", "version", "abox", "name", "description", "icon", "notice", "requires", "options", "packages", "files",
		"credentials", "models", "capabilities", "services", "provides", "consumes", "checks", "resources", "data", "agents", "repo",
		"harness", "web", "ops", "commands", "setup"} {
		if doc.Properties[key] == nil {
			t.Errorf("the schema has no %q", key)
		}
	}
	if len(doc.Properties) != 29 {
		t.Errorf("the schema has %d top-level keys, want the manifest's 29", len(doc.Properties))
	}
	if fmt.Sprint(doc.Required) != "[id version name description icon]" {
		t.Errorf("required = %v", doc.Required)
	}
}

func TestSchemaModeIsCheck(t *testing.T) {
	for n := 0; n < 10000; n++ {
		s := fmt.Sprintf("%04d", n)
		mode, err := ParseMode(s)
		check := err == nil && mode&0o002 == 0
		if modePattern.MatchString(s) != check {
			t.Fatalf("mode %s: the schema says %v, Check %v", s, modePattern.MatchString(s), check)
		}
	}
	for _, s := range []string{"644", "00644", "0x64", "+644", "0_64", ""} {
		if _, err := ParseMode(s); err == nil || modePattern.MatchString(s) {
			t.Errorf("mode %q: both must refuse it", s)
		}
	}
}

func TestSchemaCasesCheckRefuses(t *testing.T) {
	// a case is a manifest with one fault, and what Check says of it
	var cases map[string]struct {
		Why      string          `json:"why"`
		Manifest json.RawMessage `json:"manifest"`
	}
	data, err := os.ReadFile("testdata/schema-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases: %v", len(cases), err)
	}
	all := func(string) bool { return true }
	for name, c := range cases {
		var said []string
		if m, err := Parse(c.Manifest, "schema-case"); err != nil {
			said = []string{err.Error()}
		} else {
			said = m.Check("schema-case", all)
		}
		if c.Why == "" || !strings.Contains(strings.Join(said, "\n"), c.Why) {
			t.Errorf("%s: Check says %q, want %q", name, said, c.Why)
		}
	}
}

func TestParseAcceptsSchemaKey(t *testing.T) {
	data, err := os.ReadFile("testdata/ext-test/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	with := bytes.Replace(data, []byte("{\n"), []byte("{\n  \"$schema\": \"./extension.schema.json\",\n"), 1)
	all := func(string) bool { return true }
	a, err := Parse(data, "ext-test")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse(with, "ext-test")
	if err != nil {
		t.Fatalf("a manifest with $schema: %v", err)
	}
	if b.Schema != "./extension.schema.json" {
		t.Errorf("Schema = %q", b.Schema)
	}
	if pa, pb := a.Check("ext-test", all), b.Check("ext-test", all); fmt.Sprint(pa) != fmt.Sprint(pb) || len(pa) != 0 {
		t.Errorf("without $schema %v, with %v", pa, pb)
	}
	if _, err := Parse([]byte(`{"$schema": 1}`), "x"); err == nil {
		t.Error("a $schema that is not a string is refused")
	}
}
