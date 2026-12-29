package box

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

func docOf(t *testing.T, text string) any {
	t.Helper()
	doc, err := ParseDoc([]byte(text))
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return doc
}

// handTable is the hand-written key table (the paths Validate's unknown-key check knows).
func handTable(p []any) []string {
	at := func(i int, s string) bool { return i < len(p) && p[i] == s }
	n := len(p)
	switch {
	case n == 0:
		return []string{"schema_version", "admin_user", "repos", "projects", "people", "bindings", "mentions", "providers", "limits",
			"extensions", "backup", "harness"}
	case n == 1 && at(0, "mentions"):
		return []string{"prefix"}
	case n == 1 && at(0, "backup"):
		return []string{"scheduled"}
	case n == 2 && at(0, "repos"):
		return []string{"slug", "base", "setup", "test", "timeout_min", "enabled", "max_parallel_runs", "harness", "new_thread_hint",
			"handoff_tokens", "plan_first", "plan_folder", "keep_plan"}
	case n == 2 && at(0, "projects"):
		return []string{"name", "repos", "max_parallel_runs", "timeout_min", "harness", "people", "handoff_tokens", "plan_first"}
	case n == 2 && at(0, "people"), n == 4 && at(0, "projects") && at(2, "people"):
		return []string{"name", "ids"}
	case n == 2 && at(0, "bindings"):
		return []string{"source", "channel", "repo", "project"}
	case n == 2 && at(0, "providers"):
		return []string{"settings", "models", "env"}
	case n == 3 && at(0, "providers") && at(2, "settings"):
		return []string{"baseURL"}
	case n == 4 && at(0, "providers") && at(2, "models"):
		return []string{"modelID", "name", "limit", "cost"}
	case n == 5 && at(0, "providers") && at(2, "models") && at(4, "limit"):
		return []string{"context", "input", "output"}
	case n == 5 && at(0, "providers") && at(2, "models") && at(4, "cost"):
		return []string{"input", "output", "cache"}
	case n == 6 && at(0, "providers") && at(2, "models") && at(4, "cost") && at(5, "cache"):
		return []string{"read", "write"}
	case n == 1 && at(0, "limits"):
		return LimitKeys
	}
	return nil
}

// paths: every path of the document, objects, lists and values.
func paths(doc any, prefix []any, out *[][]any) {
	*out = append(*out, append([]any(nil), prefix...))
	switch x := doc.(type) {
	case *Object:
		for _, k := range x.keys {
			paths(x.values[k], append(append([]any(nil), prefix...), k), out)
		}
	case []any:
		for i, e := range x {
			paths(e, append(append([]any(nil), prefix...), i), out)
		}
	}
}

func sorted(keys []string) []string {
	if keys == nil {
		return nil
	}
	out := append([]string(nil), keys...)
	sort.Strings(out)
	return out
}

// The key table is Config's tags: at every path, in any document shape, the keys are the hand-written table's.
func TestTheConfigIsItsKeyTable(t *testing.T) {
	var all [][]any
	for _, c := range LoadVectors(t) {
		paths(docOf(t, string(c.Doc)), nil, &all)
	}
	all = append(all,
		[]any{"repos", "a"}, []any{"repos", 0, "setup"}, []any{"providers", 0}, []any{"providers", 0, "settings"},
		[]any{"providers", "p", "models", 3}, []any{"providers", "p", "models", "m", "cost", "cache"},
		[]any{"providers", "p", "models", "m", "cost", "cache", "read"}, []any{"extensions", "opencode", "models", "roles"},
		[]any{0}, []any{"limits", "max_parallel_runs"}, []any{"extensions"},
		[]any{"extensions", "docker"}, []any{"extensions", "docker", "x"}, []any{"providers", 1}, []any{"nope"}, []any{"nope", "x"})
	seen := map[string]bool{}
	for _, p := range all {
		got, want := sorted(keysAt(p)), sorted(handTable(p))
		if !slices.Equal(got, want) || (got == nil) != (want == nil) {
			t.Errorf("%v: the type's keys %q, the table's %q", p, got, want)
		}
		seen[dotted(p)] = true
	}
	if len(seen) < 100 {
		t.Fatalf("only %d paths", len(seen))
	}
}

// plainOf: a value as plain Go without what reads as absent (null, "", empty objects and lists).
func plainOf(v any) any {
	switch x := v.(type) {
	case *Object:
		m := map[string]any{}
		for _, k := range x.keys {
			if p := plainOf(x.values[k]); p != nil {
				m[k] = p
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	case []any:
		var out []any
		for _, e := range x {
			if p := plainOf(e); p != nil {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return x
	case int:
		return json.Number(strings.TrimSpace(string(FormatCompact(x))))
	}
	return v
}

var (
	numberType       = reflect.TypeOf(Number(""))
	parallelRunsType = reflect.TypeOf(ParallelRuns{})
)

// typedPlain: a Config's value as plainOf gives the document, read through reflection (unexported fields included).
func typedPlain(v reflect.Value) any {
	switch {
	case v.Type() == numberType:
		if v.String() == "" {
			return nil
		}
		return json.Number(v.String())
	case v.Type() == parallelRunsType:
		if text := v.Field(0).String(); text != "" {
			return text
		}
		return typedPlain(v.Field(1))
	case v.Kind() == reflect.Slice && isNamed(v.Type().Elem()):
		m := map[string]any{}
		for i := range v.Len() {
			if p := typedPlain(v.Index(i).Field(1)); p != nil {
				m[v.Index(i).Field(0).String()] = p
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	case v.Kind() == reflect.Slice:
		var out []any
		for i := range v.Len() {
			if p := typedPlain(v.Index(i)); p != nil {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case v.Kind() == reflect.Struct:
		m := map[string]any{}
		for i := range v.NumField() {
			if tag := configTag(v.Type().Field(i)); tag != "" {
				if p := typedPlain(v.Field(i)); p != nil {
					m[tag] = p
				}
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	case v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface:
		if v.IsNil() {
			return nil
		}
		if v.Kind() == reflect.Interface {
			return plainOf(v.Elem().Interface())
		}
		return typedPlain(v.Elem())
	case v.Kind() == reflect.String:
		if v.String() == "" {
			return nil
		}
		return v.String()
	case v.Kind() == reflect.Bool:
		return v.Bool()
	}
	panic("typedPlain: a " + v.Type().String())
}

// Each accepted vector reads whole: every value it gives is in the Config, as written, and nothing else is.
func TestConfigFromReadsTheVectors(t *testing.T) {
	accepted := 0
	for _, c := range LoadVectors(t) {
		if c.CLI == nil || len(*c.CLI) > 0 {
			continue
		}
		accepted++
		doc := docOf(t, string(c.Doc))
		got, want := typedPlain(reflect.ValueOf(*ConfigFrom(doc))), plainOf(doc)
		if !reflect.DeepEqual(got, want) {
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(want)
			t.Errorf("%s:\n typed %s\n  doc  %s", c.Name, g, w)
		}
	}
	if accepted < 50 {
		t.Fatalf("only %d accepted vectors", accepted)
	}
}

// The defaults are the methods', once: an absent key reads as the runner's default.
func TestTheConfigsDefaults(t *testing.T) {
	empty := ConfigFrom(docOf(t, `{"repos": [{"slug": "o/r"}], "limits": {}}`))
	if !empty.BackupScheduled() || !empty.Repos[0].Enabled() ||
		empty.Limits.BuildersPerRun() != 1 || empty.ExtensionsInvalid {
		t.Errorf("the defaults: %+v", empty)
	}
	for _, c := range []struct {
		doc  string
		read func(*Config) any
		want any
	}{
		{`{"backup": {"scheduled": false}}`, func(c *Config) any { return c.BackupScheduled() }, false},
		{`{"backup": {"scheduled": null}}`, func(c *Config) any { return c.BackupScheduled() }, true},
		{`{"repos": [{"slug": "o/r", "enabled": false}, "o/s", {"slug": "o/t"}]}`, func(c *Config) any {
			return strings.Join(c.EnabledRepoSlugs(), " ") + "|" + strings.Join(c.RepoSlugs(), " ")
		}, "o/t|o/r o/t"},
		{`{"limits": {"max_builders_per_run": 2.0}}`, func(c *Config) any { return c.Limits.BuildersPerRun() }, 2},
		{`{"limits": {"max_builders_per_run": 7}}`, func(c *Config) any { return c.Limits.BuildersPerRun() }, 1},
		{`{"limits": {"max_builders_per_run": 1.5}}`, func(c *Config) any { return c.Limits.BuildersPerRun() }, 1},
		{`{"limits": {"trail_max_mb": 2.0}}`, func(c *Config) any { return c.Limits.TrailMaxMB }, Number("2.0")},
		{`{"limits": {"max_parallel_runs": "auto"}}`, func(c *Config) any { return c.Limits.MaxParallelRuns }, ParallelRuns{text: "auto"}},
		{`{"limits": {"max_parallel_runs": 3}}`, func(c *Config) any { return c.Limits.MaxParallelRuns }, ParallelRuns{n: "3"}},
		{`{"extensions": []}`, func(c *Config) any { return c.ExtensionsInvalid }, true},
		{`{"extensions": false}`, func(c *Config) any { return c.ExtensionsInvalid }, true},
		{`{"extensions": null}`, func(c *Config) any { return c.ExtensionsInvalid }, false},
		// a key of the wrong type reads as absent
		{`{"extensions": {"opencode": {"models": {"default": 5, "roles": {"lead": 5, "triage": "p/t"}}}}}`, func(c *Config) any {
			return c.Models.Default + "|" + c.Models.Roles[0].ID + "|" + strings.Repeat("x", len(c.Models.Roles))
		}, "|triage|x"},
		{`{"repos": [{"slug": "o/r", "setup": ["a", 1], "test": ["b"]}]}`, func(c *Config) any {
			return c.Repos[0].Setup == nil && slices.Equal(c.Repos[0].Test, []string{"b"})
		}, true},
		{`[1]`, func(c *Config) any { return reflect.DeepEqual(*c, Config{}) }, true},
	} {
		if got := c.read(ConfigFrom(docOf(t, c.doc))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v, want %#v", c.doc, got, c.want)
		}
	}
}

// The objects of any keys keep the file's order: the providers, a provider's models, the roles and the extensions.
func TestTheNamedObjectsKeepTheFileOrder(t *testing.T) {
	c := ConfigFrom(docOf(t, `{"providers": {"z": {"models": {"y": {}, "b": {}}}, "a": {}}, "extensions": {"mise": {}, "docker": null,
  "opencode": {"models": {"roles": {"reviewer": "p/r", "lead": "p/l", "builder": "p/b"}}}}}`))
	ids := func(n int, id func(int) string) string {
		var out []string
		for i := range n {
			out = append(out, id(i))
		}
		return strings.Join(out, " ")
	}
	for _, got := range []struct{ got, want string }{
		{ids(len(c.Providers), func(i int) string { return c.Providers[i].ID }), "z a"},
		{ids(len(c.Providers[0].Value.Models), func(i int) string { return c.Providers[0].Value.Models[i].ID }), "y b"},
		{ids(len(c.Models.Roles), func(i int) string { return c.Models.Roles[i].ID }), "reviewer lead builder"},
		{ids(len(c.Extensions), func(i int) string { return c.Extensions[i].ID }), "mise docker opencode"},
	} {
		if got.got != got.want {
			t.Errorf("%q, want %q", got.got, got.want)
		}
	}
}

// Strict errors carry their key, except a root that is no object.
func TestEveryProblemHasAKey(t *testing.T) {
	problems := 0
	for _, c := range LoadVectors(t) {
		if c.CLI == nil {
			continue
		}
		for _, p := range *c.CLI {
			problems++
			if p.Path == "" && p.Message != "config root must be an object" {
				t.Errorf("%s: %q has no key", c.Name, p.Message)
			}
		}
	}
	if problems < 200 {
		t.Fatalf("only %d problems", problems)
	}
}

// configPath: a key path of cli/testdata/agentd-config-keys.json (NAME[] each item, * each key) is one of Config's.
func configPath(path string) bool {
	t := configType
	for _, part := range strings.Split(path, ".") {
		switch {
		case t.Kind() == reflect.Interface:
			// an extension's options: any key (agentd reads the active harness's models)
		case part == "*" || (t.Kind() == reflect.Slice && isNamed(t.Elem())):
			if t.Kind() != reflect.Slice || !isNamed(t.Elem()) {
				return false
			}
			t = t.Elem().Field(1).Type
		default:
			name, list := strings.CutSuffix(part, "[]")
			if t.Kind() != reflect.Struct {
				return false
			}
			f, ok := fieldOfTag(t, name)
			if !ok {
				return false
			}
			t = f.Type
			if list {
				if t.Kind() != reflect.Slice || isNamed(t.Elem()) {
					return false
				}
				t = t.Elem()
			}
		}
	}
	return true
}

// What agentd reads is a path of Config: the runner reads the schema the Go type is.
func TestAgentdReadsOnlyConfigKeys(t *testing.T) {
	data, err := os.ReadFile("../../testdata/agentd-config-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Config []string `json:"config"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Config) < 15 {
		t.Fatalf("only %d keys", len(fixture.Config))
	}
	for _, key := range fixture.Config {
		if !configPath(key) {
			t.Errorf("agentd reads %s, which is not a path of box.Config", key)
		}
	}
	for _, key := range []string{"repos[].nope", "providers.*.nope", "opencode.model", "repos.slug", "limits[]"} {
		if configPath(key) {
			t.Errorf("%s is not a path of box.Config, but reads as one", key)
		}
	}
}

// The model choice is the harness's option models (`abox model set`); old opencode keys are refused with their place.
func TestTheModelsAreTheActiveHarnesssOption(t *testing.T) {
	c := ConfigFrom(docOf(t, `{"extensions": {"opencode": {"models": {"default": "p/d", "roles": {"builder": "p/b"}}}}}`))
	if c.Models.Default != "p/d" || len(c.Models.Roles) != 1 || c.Models.Roles[0] != (Named[string]{"builder", "p/b"}) {
		t.Errorf("read %+v", c.Models)
	}
	// no harness: a model has no place, so no edit makes one
	bare := docOf(t, `{"schema_version": 4, "admin_user": "a", "repos": [], "limits": {}, "extensions": {"github": {}}}`)
	if d := EditConfig(bare); d.SetRole("builder", "p/x") || d.SetModel("p/d") || d.SetSmallModel("p/s") || d.SetAboxModel("p/a") {
		t.Fatalf("edited with no harness: %s", d.Bytes())
	} else if string(d.Bytes()) != string(Format(docOf(t, `{"schema_version": 4, "admin_user": "a", "repos": [], "limits": {}, "extensions": {"github": {}}}`))) {
		t.Fatalf("no harness: the document changed: %s", d.Bytes())
	}
	doc := docOf(t, `{"schema_version": 4, "admin_user": "a", "repos": [], "limits": {}, "extensions": {"opencode": {}}}`)
	d := EditConfig(doc)
	if !d.SetRole("builder", "p/x") || !d.SetModel("p/d") {
		t.Fatal("not edited")
	}
	if got := ConfigFrom(d.Doc()).Models; got.Default != "p/d" || got.Roles[0].Value != "p/x" {
		t.Errorf("written %s", d.Bytes())
	}
	if p := Validate(d.Doc()); len(p) != 0 {
		t.Errorf("the written document: %v", p)
	}
	old := docOf(t, `{"schema_version": 4, "admin_user": "a", "repos": [], "limits": {}, "opencode": {"model": "p/d"}}`)
	if got := Validate(old); !reflect.DeepEqual(got, []Problem{{"opencode", "unknown key"}}) {
		t.Errorf("a harness's name as a top-level key: %v", got)
	}
}
