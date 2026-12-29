package creds

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/picker"
)

func TestContextText(t *testing.T) {
	for in, want := range map[any]string{
		nil: "", 0: "", 512: "512 context", 4096: "4K context", 200000: "200K context",
		1048576: "1M context", 1000000: "1M context", 2000000: "2M context", 1500000: "1.5M context",
		json.Number("1048576"): "1M context",
	} {
		if got := picker.ContextText(in); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

// model list's table: price, context, key (sealed, sign-in), variants and notes; the notes, then the variants, go first
// on a narrow terminal.
func TestTheCatalogTable(t *testing.T) {
	c := &box.ModelCatalog{
		Providers: []box.CatalogProvider{{ID: "a", KeySealed: true}, {ID: "c", Custom: true}, {ID: "s", SignIn: true}},
		Models: []box.CatalogModel{
			{Ref: "a/long-id", Provider: "a", Aliases: []string{"short"}, Variants: []string{"low", "high"}, Context: json.Number("1048576")},
			{Ref: "c/m", Provider: "c", Cost: &box.CatalogCost{Input: 1, Output: 2}},
			{Ref: "s/opus", Provider: "s", Cost: &box.CatalogCost{Input: 4, Output: 20}, Also: []string{"s/opus-latest"}},
		},
	}
	tbl := CatalogTable(c)
	got := tbl.Render(0, plain)
	want := "MODEL      $ IN/OUT  CONTEXT  KEY      VARIANTS   NOTES\n" +
		"a/long-id  no price  1M       sealed   low, high  aliases: short\n" +
		"c/m             1/2                               custom\n" +
		"s/opus         4/20           sign-in             also: s/opus-latest\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if narrow := tbl.Render(40, plain); strings.Contains(narrow, "NOTES") || strings.Contains(narrow, "VARIANTS") || !strings.Contains(narrow, "CONTEXT") {
		t.Errorf("at 40 columns:\n%s", narrow)
	}
}

// model list's last line counts in the singular for one.
func TestTheCatalogsCount(t *testing.T) {
	one := box.CatalogModel{Ref: "a/m", Provider: "a"}
	for models, want := range map[int]string{1: "1 model of 1 provider (", 2: "2 models of 1 provider ("} {
		c := &box.ModelCatalog{Source: "bundled", Models: []box.CatalogModel{one, one}[:models]}
		var b strings.Builder
		ModelCatalog{c}.Human(&b, nil)
		if !strings.Contains(b.String(), "\n"+want) {
			t.Errorf("%d: %q", models, b.String())
		}
	}
	two := &box.ModelCatalog{Models: []box.CatalogModel{one, {Ref: "b/m", Provider: "b"}}}
	var b strings.Builder
	ModelCatalog{two}.Human(&b, nil)
	if !strings.Contains(b.String(), "\n2 models of 2 providers (") {
		t.Errorf("two providers: %q", b.String())
	}
}
