package ext

import (
	"encoding/json"
	"strings"
	"testing"
)

// The reference's whole manifest and its entry pass validation as written.
func TestTheReferencesManifestValidates(t *testing.T) {
	files := map[string][]byte{
		"extension.json":          []byte(referenceExample),
		"main.ts":                 []byte(referenceEntry),
		"skills/my-tool/SKILL.md": []byte("---\nname: my-tool\ndescription: Use my-tool.\n---\n"),
		"web/index.html":          []byte("<!doctype html>\n<title>My tool</title>\n"),
		"icon.png":                PlaceholderIcon(),
	}
	if v := ValidateOutside(FilesReader("/x/my-tool", files), "/x/my-tool", []string{"docker"}); !v.OK {
		t.Errorf("the reference's manifest: %q", v.Problems)
	}
}

// references/manifest.md names every schema key that has a description.
func TestManifestReferenceNamesEverySchemaKey(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(Schema("0.44.0"), &doc); err != nil {
		t.Fatal(err)
	}
	var keys []string
	var walk func(at string, s map[string]any)
	walk = func(at string, s map[string]any) {
		if _, ok := s["description"]; ok && at != "" {
			keys = append(keys, at)
		}
		props, _ := s["properties"].(map[string]any)
		for k, v := range props {
			if sub, ok := v.(map[string]any); ok {
				walk(join(at, k), sub)
			}
		}
		if items, ok := s["items"].(map[string]any); ok {
			walk(at+"[]", items)
		}
		pats, _ := s["patternProperties"].(map[string]any)
		for _, v := range pats {
			if sub, ok := v.(map[string]any); ok {
				walk(at+".NAME", sub)
			}
		}
	}
	walk("", doc)
	defs := doc["$defs"].(map[string]any)
	walk("option", defs["option"].(map[string]any))
	if len(keys) < 50 {
		t.Fatalf("only %d keys walked", len(keys))
	}
	ref := string(ManifestReference("0.44.0"))
	for _, k := range keys {
		if !strings.Contains(ref, "`"+k+"`") {
			t.Errorf("references/manifest.md does not name %s", k)
		}
	}
}

// A json.RawMessage key (an inline content) is typed as the schema leaves it, any JSON value, not as Go's
// bytes.
func TestTheReferenceTypesInlineContent(t *testing.T) {
	ref := string(ManifestReference("0.44.0"))
	for _, key := range []string{"files[].content", "harness.NAME.plugins[].config.content"} {
		if !strings.Contains(ref, "| `"+key+"` | any JSON value |") {
			t.Errorf("%s is not typed any JSON value", key)
		}
	}
	if strings.Contains(ref, "uint8") {
		t.Error("the reference names Go's uint8")
	}
}
