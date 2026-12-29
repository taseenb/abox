package box_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const readsFile = "../../testdata/config-reads.json"

const readsAbout = "What the configuration's readers answer for the documents they can still read wrong: the cases of " +
	"config-vectors.json that are valid, have unknown keys, values of the wrong type or absent sections (readsKept), and " +
	"the extra documents of configreads_test.go; box's helpers against tests/fixtures/opencode's catalog, with a key for " +
	"every provider, and ext's against the shipped extensions. The validator's own refusals are config-vectors.json's. " +
	"Each different answer is there once, with the documents that give it. " +
	"A moved row is a bug. ABOX_GOLDEN_UPDATE=1 rewrites it."

// readsKept: the vectors the readers can still get wrong; the rest are the validator's refusals of a well-typed value.
func readsKept(name string) bool {
	for _, w := range []string{"valid", "unknown", "absent", "null", "empty", "a string", "a number", "an array",
		"an object", "false", "a boolean", "root:", "every"} {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// answer is the rows that some documents have in common. The first answer has all its rows, each other one those that
// differ from the first.
type answer struct {
	Of      []string                   `json:"of"`
	Rows    map[string]json.RawMessage `json:"rows"`
	Without []string                   `json:"without,omitempty"` // rows of the first that these documents don't have
}

// The readers of the configuration answer what they answered when the golden was recorded.
func TestTheConfigReadsGolden(t *testing.T) {
	names, got := configReads(t)
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		writeReads(t, names, got)
		return
	}
	data, err := os.ReadFile(readsFile)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Answers []answer `json:"answers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	recorded := map[string]bool{}
	for _, a := range file.Answers {
		want := map[string]string{}
		for _, rows := range []map[string]json.RawMessage{file.Answers[0].Rows, a.Rows} {
			for row, value := range rows {
				want[row] = string(value)
			}
		}
		for _, row := range a.Without {
			delete(want, row)
		}
		for _, name := range a.Of {
			recorded[name] = true
			for _, row := range differing(want, got[name]) {
				t.Errorf("%s: %s\n got %s\nwant %s", name, row, got[name][row], want[row])
			}
		}
	}
	for _, name := range names {
		if !recorded[name] {
			t.Errorf("%s: not recorded (ABOX_GOLDEN_UPDATE=1 records it)", name)
		}
	}
}

// differing is the rows whose values are not the same in a and b, sorted.
func differing(a, b map[string]string) []string {
	var out []string
	for row, value := range a {
		if other, ok := b[row]; !ok || other != value {
			out = append(out, row)
		}
	}
	for row := range b {
		if _, ok := a[row]; !ok {
			out = append(out, row)
		}
	}
	slices.Sort(out)
	return out
}

func writeReads(t *testing.T, names []string, reads map[string]map[string]string) {
	t.Helper()
	var answers []answer
	first := reads[names[0]]
	seen := map[string]int{}
	for _, name := range names {
		a := answer{Rows: map[string]json.RawMessage{}}
		rows := differing(first, reads[name])
		if name == names[0] {
			rows = slices.Sorted(maps.Keys(first))
		}
		for _, row := range rows {
			if value, ok := reads[name][row]; ok {
				a.Rows[row] = json.RawMessage(value)
			} else {
				a.Without = append(a.Without, row)
			}
		}
		key := string(compact(t, a))
		if name == names[0] {
			key = string(compact(t, answer{Rows: map[string]json.RawMessage{}})) // a document that differs in nothing
		}
		if at, ok := seen[key]; ok {
			answers[at].Of = append(answers[at].Of, name)
			continue
		}
		a.Of = []string{name}
		seen[key] = len(answers)
		answers = append(answers, a)
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "{\n  \"about\": %s,\n  \"answers\": [", compact(t, readsAbout))
	for i, a := range answers {
		if i > 0 {
			out.WriteByte(',')
		}
		fmt.Fprintf(&out, "\n    {\n      \"of\": %s,\n      \"rows\": {", compact(t, a.Of))
		for j, row := range slices.Sorted(maps.Keys(a.Rows)) {
			if j > 0 {
				out.WriteByte(',')
			}
			fmt.Fprintf(&out, "\n        %s: %s", compact(t, row), a.Rows[row])
		}
		out.WriteString("\n      }")
		if a.Without != nil {
			fmt.Fprintf(&out, ",\n      \"without\": %s", compact(t, a.Without))
		}
		out.WriteString("\n    }")
	}
	out.WriteString("\n  ]\n}\n")
	if err := os.WriteFile(readsFile, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// extraReads reach what the vectors do not (catalog, variants, prices, numbers as written, order, disabled, App mode).
var extraReads = []vector{
	{Name: "extra: the catalog's providers", Doc: json.RawMessage(`{
	  "schema_version": 4,
	  "admin_user": "admin",
	  "repos": [
	    {
	      "slug": "o/a",
	      "base": "main",
	      "enabled": false,
	      "timeout_min": 90,
	      "max_parallel_runs": 2
	    },
	    {
	      "slug": "o/b",
	      "base": "dev",
	      "setup": [
	        "make"
	      ],
	      "test": [
	        "make test"
	      ]
	    }
	  ],
	  "mentions": {
	    "prefix": "/bot"
	  },
	  "backup": {
	    "scheduled": false
	  },
	  "providers": {
	    "zai": {
	      "env": [
	        "ZAI_KEY"
	      ]
	    },
	    "deepseek": {
	      "models": {
	        "fast": {
	          "modelID": "deepseek-flash"
	        }
	      }
	    }
	  },
	  "limits": {
	    "max_fix_loops": 2.0,
	    "max_cost_per_run_usd": 2.5,
	    "max_cost_per_day_usd": 15,
	    "trail_max_mb": 512.0,
	    "max_parallel_runs": 3,
	    "max_builders_per_run": 2
	  },
	  "extensions": {
	    "github": {
	      "auth": "app"
	    },
	    "hindsight": {
	      "llm": {
	        "provider": "zai",
	        "model": "glm-5.3-flash",
	        "reasoning": "low"
	      }
	    },
	    "opencode": {
	      "models": {
	        "default": "deepseek/deepseek-flash#high",
	        "small": "groq/openai/gpt-oss-20b",
	        "roles": {
	          "reviewer": "anthropic/claude-haiku-5-5",
	          "lead": "deepseek/deepseek-flash#max",
	          "triage": "google/gemma-4-31b-it",
	          "builder": "groq/allam-2-7b#bogus"
	        }
	      }
	    }
	  }
	}`)},
	{Name: "extra: a priced block over a catalog model", Doc: json.RawMessage(`{
	  "schema_version": 4,
	  "admin_user": "admin",
	  "repos": [],
	  "providers": {
	    "deepseek": {
	      "models": {
	        "fast": {
	          "modelID": "deepseek-flash",
	          "limit": {
	            "context": 64000
	          },
	          "cost": {
	            "input": 2.0,
	            "output": 3,
	            "cache": {
	              "read": 0.5
	            }
	          }
	        }
	      }
	    }
	  },
	  "limits": {
	    "max_fix_loops": 0,
	    "max_cost_per_run_usd": 0,
	    "max_cost_per_day_usd": 0,
	    "max_parallel_runs": "auto"
	  },
	  "extensions": {
	    "github": {},
	    "docker": {},
	    "opencode": {
	      "models": {
	        "default": "deepseek/fast#low",
	        "small": "moonshotai/kimi-k2.6"
	      }
	    }
	  }
	}`)},
}

type read struct {
	name  string
	value any
}

// configReads is every document's name, in order, and its rows: the reader, and its answer as JSON.
func configReads(t *testing.T) ([]string, map[string]map[string]string) {
	t.Helper()
	cat := box.FixtureCatalog(t)
	extensions, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), ext.OriginAbox)
	if problems != nil {
		t.Fatalf("the shipped catalog: %v", problems)
	}
	keys := box.Keys{Has: func(string) bool { return true }}
	var kept []vector
	for _, c := range loadVectors(t) {
		if readsKept(c.Name) {
			kept = append(kept, c)
		}
	}
	var names []string
	out := map[string]map[string]string{}
	for _, c := range append(kept, extraReads...) {
		doc, err := box.ParseDoc(c.Doc)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if out[c.Name] != nil {
			t.Fatalf("two documents are named %q", c.Name)
		}
		names, out[c.Name] = append(names, c.Name), map[string]string{}
		for _, r := range readsOf(doc, cat, keys, extensions) {
			out[c.Name][r.name] = string(compact(t, r.value))
		}
	}
	return names, out
}

func compact(t *testing.T, v any) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// raw is a document's value as written (box.FormatCompact).
type raw []byte

func (r raw) MarshalJSON() ([]byte, error) { return bytes.TrimSuffix(r, []byte("\n")), nil }

func errText(err error) any {
	if err == nil {
		return nil
	}
	return err.Error()
}

// readsOf: every configuration reader, in order (left out: ModelRefusal, apply.ModelProviders, ExportDoc).
func readsOf(doc any, cat box.Catalog, keys box.Keys, extensions ext.Catalog) []read {
	cfg := box.ConfigFrom(doc)
	reads := []read{
		{"Referenced", cfg.Referenced()},
		{"DefaultProviderID", cfg.DefaultProviderID()},
	}
	var configured []string
	for _, m := range cfg.ModelsConfigured() {
		configured = append(configured, m.Kind+" "+m.Ref)
	}
	reads = append(reads, read{"ModelsConfigured", configured},
		read{"RepoSlugs", cfg.RepoSlugs()},
		read{"EnabledRepoSlugs", cfg.EnabledRepoSlugs()},
		read{"BackupScheduled", cfg.BackupScheduled()},
		read{"BuildersPerRun", cfg.Limits.BuildersPerRun()})
	if cfg.Projects != nil { // a row only where a document has projects, so the older rows stay as they were
		var projects []string
		for _, p := range cfg.Projects {
			projects = append(projects, fmt.Sprintf("%s %s max_parallel_runs=%s timeout=%s", p.Name, strings.Join(p.Repos, ","),
				p.MaxParallelRuns, p.TimeoutMin()))
		}
		in, _ := cfg.ProjectOf("o/r")
		reads = append(reads, read{"Projects", projects}, read{"ProjectOf(o/r)", in.Name})
	}
	if l := box.FieldOf(doc, "limits"); box.FieldOf(l, "stall_min") != nil || box.FieldOf(l, "stall_nudge") != nil || box.FieldOf(l, "max_run_min") != nil {
		reads = append(reads, read{"StallWindowMin", cfg.Limits.StallWindowMin()}, read{"StallNudge", cfg.Limits.StallNudge()}) // These rows only
	}
	n, ok := cfg.Limits.MaxParallelRuns.Override()
	reads = append(reads, read{"ParallelRunsOverride", []any{n, ok}})
	found, ok := box.EditConfig(cloneDoc(doc)).DropRepo("o/r")
	reads = append(reads, read{"WithoutRepo(o/r)", []any{found, ok}})
	lines, warnings := box.EnvBody(cfg, cat, keys)
	reads = append(reads, read{"EnvBody", []any{lines, warnings}},
		read{"CredentialPairs", box.CredentialPairs(cfg, keys, "/creds")})

	// every key of providers, as written: a block the type leaves out (not an object) is still asked about
	ids := cfg.Referenced()
	if providers, ok := box.FieldOf(doc, "providers").(*box.Object); ok {
		for _, id := range providers.Keys() {
			if !contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	for _, id := range ids {
		names, err := box.ProviderEnvNames(cfg, cat, id)
		url, pkg := box.Endpoint(cfg, cat, id)
		explicit := box.SelectModel(cfg, cat, box.ModelSpec{Who: "Memory", Option: "extensions.hindsight.llm",
			Explicit: &box.ModelOption{Provider: id, Model: "m"}})
		reads = append(reads, read{"provider " + id, map[string]any{
			"ProviderUsers":    cfg.ProviderUsers(id),
			"ProviderModelIDs": cfg.ProviderModelIDs(id),
			"ProviderEnvNames": []any{names, errText(err)},
			"Endpoint":         []string{url, pkg},
			"ProbeStyleOpenAI": box.ProbeStyleOpenAI(cfg, cat, id),
			"SelectModel(m)":   raw(explicit.JSON()),
		}})
	}
	var refs []string
	for _, m := range cfg.ModelsConfigured() {
		if contains(refs, m.Ref) {
			continue
		}
		refs = append(refs, m.Ref)
		info := box.LookupModel(cfg, cat, m.Ref)
		reads = append(reads, read{"model " + m.Ref, map[string]any{
			"LookupModel":  raw(info.JSON()),
			"CheckVariant": box.CheckVariant(cfg, cat, m.Ref, info),
		}})
	}
	reads = append(reads, read{"SelectModel", raw(box.SelectModel(cfg, cat, box.ModelSpec{Who: "Memory", Option: "extensions.hindsight.llm"}).JSON())})

	desired, problems := ext.DesiredOf(extensions, cfg)
	reads = append(reads, read{"ext.DesiredOf", []any{desired, problems}})
	options := map[string]any{}
	for _, id := range extensions.IDs() {
		options[id] = ext.ConfiguredOptions(extensions[id], cfg)
	}
	return append(reads, read{"ext.ConfiguredOptions", options})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// cloneDoc: a copy a writer may change.
func cloneDoc(doc any) any {
	if doc == nil {
		return nil
	}
	c, err := box.ParseDoc(box.Format(doc))
	if err != nil {
		panic(err)
	}
	return c
}
