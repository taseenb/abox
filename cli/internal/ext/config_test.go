package ext

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestCheckConfig(t *testing.T) {
	cat := loadTestCatalog(t)
	for _, c := range []struct {
		name, config string
		want         []string // each in the problems, in order; none = valid
	}{
		{"no extensions", `{"schema_version":4}`, nil},
		{"empty", `{"extensions":{}}`, nil},
		{"one with its defaults", `{"extensions":{"ext-test":{}}}`, nil},
		{"with what it requires", `{"extensions":{"ext-dep":{},"ext-test":{"level":"high"}}}`, nil},
		{"an unknown id", `{"extensions":{"nope":{}}}`, []string{"extensions.nope: no such extension. The catalog has ext-dep, ext-test"}},
		{"a wrong option", `{"extensions":{"ext-test":{"level":"mid","colour":"red"}}}`,
			[]string{`extensions.ext-test: unknown option "colour"`, `extensions.ext-test.level: "mid" is not one of "high", "low"`}},
		{"an option of the wrong type", `{"extensions":{"ext-test":{"verbose":"yes","ports":{"api":"x"}}}}`,
			[]string{`extensions.ext-test.ports.api: "x" is not a number`}},
		{"without what it requires", `{"extensions":{"ext-dep":{}}}`, []string{"ext-test"}},
	} {
		doc, err := box.ParseDoc([]byte(c.config))
		if err != nil {
			t.Fatal(err)
		}
		got := CheckConfig(cat, box.ConfigFrom(doc))
		if len(c.want) == 0 {
			if got != nil {
				t.Errorf("%s: %q", c.name, got)
			}
			continue
		}
		joined := strings.Join(got, "\n")
		at := 0
		for _, w := range c.want {
			i := strings.Index(joined[at:], w)
			if i < 0 {
				t.Errorf("%s: want %q (in order) in:\n%s", c.name, w, joined)
				break
			}
			at += i + len(w)
		}
	}
}

// Memory options: a provider id, a model, an http(s) base URL, the reasoning words, the UI's port 1-65535; an option
// it does not have is refused.
func TestMemoryOptionsAreChecked(t *testing.T) {
	cat, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	if problems != nil {
		t.Fatalf("the shipped catalog has problems:\n%s", strings.Join(problems, "\n"))
	}
	for _, c := range []struct {
		name, hindsight string
		want            []string
	}{
		{"defaults", `{}`, nil},
		{"its own model", `{"llm":{"provider":"openrouter","model":"x/y","base_url":"https://openrouter.ai/api/v1","reasoning":"low"},"ports":{"ui":19999}}`, nil},
		{"a provider id in capitals", `{"llm":{"provider":"OpenAI","model":"m"}}`,
			[]string{`extensions.hindsight.llm.provider: "OpenAI" is not a provider id (lower-case letters, digits, . and -)`}},
		{"no model", `{"llm":{"provider":"openai"}}`, []string{"extensions.hindsight.llm.model: is required"}},
		{"an empty model", `{"llm":{"provider":"openai","model":" "}}`, []string{`extensions.hindsight.llm.model: " " is not a non-empty string`}},
		{"a base URL that is not http", `{"llm":{"provider":"x","model":"m","base_url":"ftp://h"}}`,
			[]string{`extensions.hindsight.llm.base_url: "ftp://h" is not an http(s) URL`}},
		// a key in the URL is refused, never echoed; a query stays allowed
		{"a base URL with a user and password", `{"llm":{"provider":"x","model":"m","base_url":"https://u:sk-1@h/v1"}}`,
			[]string{`extensions.hindsight.llm.base_url: has a user or password in it. Remove it, and seal the provider's key instead`}},
		{"a base URL with a query", `{"llm":{"provider":"x","model":"m","base_url":"https://h/v1?api-version=2024&u=a@b"}}`, nil},
		{"a reasoning word", `{"llm":{"provider":"x","model":"m","reasoning":"max"}}`, []string{`extensions.hindsight.llm.reasoning: "max" is not one of`}},
		{"a port out of range", `{"ports":{"ui":70000}}`, []string{"extensions.hindsight.ports.ui: 70000 is not an integer port 1-65535"}},
		{"a port with a fraction", `{"ports":{"ui":80.5}}`, []string{"extensions.hindsight.ports.ui: 80.5 is not an integer port 1-65535"}},
		{"an option it does not have", `{"ports":{"db":5432,"ui":9999}}`, []string{`extensions.hindsight.ports: unknown option "db"`}},
		{"the API's port", `{"ports":{"api":18888}}`, nil},
		{"the API's port out of range", `{"ports":{"api":0}}`, []string{"extensions.hindsight.ports.api: 0 is not an integer port 1-65535"}},
	} {
		doc, err := box.ParseDoc([]byte(`{"extensions":{"docker":{},"hindsight":` + c.hindsight + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(CheckConfig(cat, box.ConfigFrom(doc)), "\n")
		if len(c.want) == 0 && got != "" {
			t.Errorf("%s: %s", c.name, got)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: want %q in:\n%s", c.name, w, got)
			}
		}
	}
}
