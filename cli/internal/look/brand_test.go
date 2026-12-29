package look

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// tokens.json is generated from the brand's source (brand/tokens.json's "look", by node brand/build.mjs): an edit of
// either alone fails here. brand/brand.test.mjs holds the same rule byte for byte.
func TestTheTokensAreTheBrands(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "brand", "tokens.json"))
	if err != nil {
		t.Fatalf("the brand's source: %v", err)
	}
	var brand struct {
		Look any `json:"look"`
	}
	if err := json.Unmarshal(data, &brand); err != nil {
		t.Fatalf("brand/tokens.json: %v", err)
	}
	var embedded any
	if err := json.Unmarshal(tokensJSON, &embedded); err != nil {
		t.Fatalf("tokens.json: %v", err)
	}
	if !reflect.DeepEqual(brand.Look, embedded) {
		t.Fatal("cli/internal/look/tokens.json is not brand/tokens.json's look: edit brand/tokens.json, then run node brand/build.mjs")
	}
}

// art.json is generated from brand/text/art.json and the roles' names in brand/roles.json: an edit of either alone
// fails here.
func TestTheArtIsTheBrands(t *testing.T) {
	read := func(name string, v any) {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "brand", name))
		if err != nil {
			t.Fatalf("the brand's source: %v", err)
		}
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("brand/%s: %v", name, err)
		}
	}
	var source struct {
		Badge Badge `json:"badge"`
	}
	var roles struct {
		Roles []ArtRole `json:"roles"`
	}
	read(filepath.Join("text", "art.json"), &source)
	read("roles.json", &roles)
	art, err := LoadArt()
	if err != nil {
		t.Fatal(err)
	}
	want := Art{Badge: source.Badge, Roles: roles.Roles}
	if !reflect.DeepEqual(*art, want) {
		t.Fatal("cli/internal/look/art.json is not brand/text/art.json with brand/roles.json's names: run node brand/build.mjs")
	}
}

// ParseArt refuses what the terminal cannot draw: an older version, a role missing, a badge of another
// size.
func TestParseArtRefusesWhatTheTerminalCannotDraw(t *testing.T) {
	t.Parallel()
	var good map[string]any
	if err := json.Unmarshal(artJSON, &good); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseArt(artJSON); err != nil {
		t.Fatalf("the embedded art: %v", err)
	}
	for _, c := range []struct {
		name, want string
		edit       func(map[string]any)
	}{
		{"version 1", "version 1", func(a map[string]any) { a["v"] = 1 }},
		{"a role missing", "3 roles", func(a map[string]any) { a["roles"] = a["roles"].([]any)[1:] }},
		{"a badge of two rows", "2 rows", func(a map[string]any) {
			a["badge"].(map[string]any)["rows"] = []any{" ╱▔▔▔╲ ", " ╲▁▁▁╱ "}
		}},
		{"a badge row of 6 columns", "badge row 2 is 6 columns", func(a map[string]any) {
			a["badge"].(map[string]any)["rows"] = []any{" ╱▔▔▔╲ ", "▕ ▐█▌▏", " ╲▁▁▁╱ "}
		}},
	} {
		raw, _ := json.Marshal(good)
		var bad map[string]any
		_ = json.Unmarshal(raw, &bad)
		c.edit(bad)
		raw, _ = json.Marshal(bad)
		if _, err := ParseArt(raw); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}

// RoleName is roles.json's name for each role, the one every place a person reads a role prints; another agent keeps
// its id.
func TestRoleNameIsTheBrands(t *testing.T) {
	art, err := LoadArt()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range art.Roles {
		if got := RoleName(r.Role); got != r.Name {
			t.Errorf("RoleName(%q) = %q, want %q", r.Role, got, r.Name)
		}
	}
	if got := RoleName("triage"); got != "triager" {
		t.Errorf("RoleName(triage) = %q, want triager (brand/roles.json)", got)
	}
	if got := RoleName("explorer"); got != "explorer" {
		t.Errorf("RoleName(explorer) = %q, want the id", got)
	}
}
