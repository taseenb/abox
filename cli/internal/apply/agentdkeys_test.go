package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The runner's test reads the same file: a key agentd starts reading fails there until the file has it, and here until
// apply.AgentdKeys has it.
func TestAgentdKeysAreTheSharedFixture(t *testing.T) {
	data, err := os.ReadFile("../../testdata/agentd-config-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture AgentdReads
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fixture, AgentdKeys) {
		t.Errorf("cli/testdata/agentd-config-keys.json is %+v, apply.AgentdKeys %+v", fixture, AgentdKeys)
	}
}

// What agentd reads of a document counts by value; every other key, and the layout, do not.
func TestAgentdValuesAreWhatAgentdReads(t *testing.T) {
	config := `{"schema_version": 4, "admin_user": "admin",
  "repos": [{"slug": "o/r", "base": "main", "setup": ["npm ci"], "test": ["npm test"], "timeout_min": 60, "enabled": true,
    "max_parallel_runs": 1, "settings": {"hindsight": {"bank": "o-r"}}, "dev": "npm run dev", "ports": {"web": 3000}}],
  "mentions": {"prefix": "/abox"}, "backup": {"scheduled": true},
  "providers": {"p": {"env": ["P_API_KEY"], "settings": {"baseURL": "https://p.example"}}},
  "limits": {"max_fix_loops": 2, "max_cost_per_run_usd": 2, "max_cost_per_day_usd": 15, "trail_retention_days": 30,
    "trail_max_mb": 1024, "max_parallel_runs": "auto", "max_builders_per_run": 1},
  "extensions": {"hindsight": {"ports": {"ui": 9999}},
    "opencode": {"models": {"default": "p/m", "small": "p/s", "roles": {"lead": "p/l", "triage": "p/t"}}}}}`
	capacity := `{"machine": {"cores": 16, "mem_total_bytes": 34359738368, "disk_free_bytes": 1, "ext_mem_gib": 2},
  "profile": {"run_cores": 2}, "terms": {"cpu": 7, "ram": 8, "disk": 9}, "computed": 7, "limited_by": "cpu",
  "override": 0, "slots": 7, "measured_at": "2026-11-21T00:00:00Z"}`
	for _, c := range []struct {
		name, doc string
		edit      []string // old, new: each replaced
		keys      []string
		same      bool
	}{
		{"the layout", config, []string{`"schema_version": 4,`, "\n  \"schema_version\":   4 ,", `"p/m"`, "\"p/m\"\r\n"}, AgentdKeys.Config, true},
		{"a key at the top", config, []string{`"schema_version"`, `"x": 1, "schema_version"`}, AgentdKeys.Config, true},
		{"an extension's option", config, []string{`"ui": 9999`, `"ui": 9998`}, AgentdKeys.Config, true},
		{"a repository's settings", config, []string{`"bank": "o-r"`, `"bank": "other"`}, AgentdKeys.Config, true},
		{"a repository's dev server", config, []string{`"web": 3000`, `"web": 3001`}, AgentdKeys.Config, true},
		{"a provider's settings", config, []string{`"https://p.example"`, `"https://q.example"`}, AgentdKeys.Config, true},
		{"a provider with no env", config, []string{`"providers": {`, `"providers": {"q": {"settings": {}}, `}, AgentdKeys.Config, true},
		{"the roles' order", config, []string{`"lead": "p/l", "triage": "p/t"`, `"triage": "p/t", "lead": "p/l"`}, AgentdKeys.Config, true},
		{"the admin", config, []string{`"admin_user": "admin"`, `"admin_user": "root"`}, AgentdKeys.Config, true},
		{"the backup", config, []string{`"scheduled": true`, `"scheduled": false`}, AgentdKeys.Config, true},

		{"the parallel runs", config, []string{`"max_parallel_runs": "auto"`, `"max_parallel_runs": 3`}, AgentdKeys.Config, false},
		{"a cost limit", config, []string{`"max_cost_per_day_usd": 15`, `"max_cost_per_day_usd": 20`}, AgentdKeys.Config, false},
		{"a repository's tests", config, []string{`"npm test"`, `"npm run test"`}, AgentdKeys.Config, false},
		{"a repository more", config, []string{`"repos": [`, `"repos": [{"slug": "o/s", "base": "main"}, `}, AgentdKeys.Config, false},
		{"a provider's env", config, []string{`"P_API_KEY"`, `"P_KEY"`}, AgentdKeys.Config, false},
		{"a provider with an env", config, []string{`"providers": {`, `"providers": {"q": {"env": ["Q_KEY"]}, `}, AgentdKeys.Config, false},
		{"a role", config, []string{`"lead": "p/l"`, `"lead": "p/x"`}, AgentdKeys.Config, false},
		{"the prefix", config, []string{`"/abox"`, `"/bot"`}, AgentdKeys.Config, false},
		{"the model", config, []string{`"default": "p/m"`, `"default": "p/n"`}, AgentdKeys.Config, false},
		// Every harness's models, and the harness a repository names; not an extension's other option
		{"another harness's model", config, []string{`"extensions": {`, `"extensions": {"claude-code": {"models": {"default": "a/b"}}, `}, AgentdKeys.Config, false},
		{"another harness's other option", config, []string{`"extensions": {`, `"extensions": {"claude-code": {"settings": "me"}, `}, AgentdKeys.Config, true},
		{"a repository's harness", config, []string{`"max_parallel_runs": 1,`, `"max_parallel_runs": 1, "harness": "opencode",`}, AgentdKeys.Config, false},
		{"the schema", config, []string{`"schema_version": 4`, `"schema_version": 5`}, AgentdKeys.Config, false},
		{"repos of another kind", config, []string{`"repos": [`, `"repos": {"a": [`, `3000}}],`, `3000}}]},`}, AgentdKeys.Config, false},

		{"the moment", capacity, []string{`"2026-11-21T00:00:00Z"`, `"2026-11-22T00:00:00Z"`}, AgentdKeys.Capacity, true},
		{"the extensions' memory", capacity, []string{`"ext_mem_gib": 2`, `"ext_mem_gib": 4`}, AgentdKeys.Capacity, true},
		{"the free disk and the terms", capacity, []string{`"disk_free_bytes": 1, `, ``, `"cpu": 7`, `"cpu": 6`}, AgentdKeys.Capacity, true},
		{"the slots", capacity, []string{`"slots": 7`, `"slots": 3`}, AgentdKeys.Capacity, false},
		{"the override", capacity, []string{`"override": 0`, `"override": 3`}, AgentdKeys.Capacity, false},
		{"what limits them", capacity, []string{`"limited_by": "cpu"`, `"limited_by": "ram"`}, AgentdKeys.Capacity, false},
		{"the computed slots", capacity, []string{`"computed": 7`, `"computed": 8`}, AgentdKeys.Capacity, false},
	} {
		to := strings.NewReplacer(c.edit...).Replace(c.doc)
		if to == c.doc {
			t.Fatalf("%s: %q is not in the document", c.name, c.edit[0])
		}
		before, after := agentdValues([]byte(c.doc), c.keys), agentdValues([]byte(to), c.keys)
		if len(before) == 0 || len(after) == 0 || !strings.HasPrefix(before[0], "[") || !strings.HasPrefix(after[0], "[") {
			t.Fatalf("%s: not JSON: %q", c.name, after)
		}
		if same := slices.Equal(before, after); same != c.same {
			t.Errorf("%s: the same %v, want %v\n%q\n%q", c.name, same, c.same, before, after)
		}
	}
}

// agentd's plan line follows what it reads: a read key reloads it, naming the key; another key changes no unit.
func TestThePlanReloadsTheDaemonForWhatItReads(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	checksPass(f)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	for _, u := range []string{serverUnit, agentUnit} {
		writeFile(t, filepath.Join(w.b.P.Systemd, u), "unit\n")
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	none := []string{"abox-opencode.service: no change", "abox-agentd.service: no change"}
	for _, c := range []struct {
		name, from, to string
		want           []string
	}{
		{"nothing", `"extensions": {`, `"extensions": {`, none},
		{"the backup", `"extensions": {`, `"backup": {"scheduled": true}, "extensions": {`, none},
		{"a cost limit", `"max_cost_per_day_usd": 15`, `"max_cost_per_day_usd": 20`,
			[]string{none[0], "abox-agentd.service: reload (limits.max_cost_per_day_usd)"}},
		{"the parallel runs", `"max_fix_loops": 2,`, `"max_fix_loops": 2, "max_parallel_runs": 3,`,
			[]string{none[0], "abox-agentd.service: reload (limits.max_parallel_runs)"}},
	} {
		data := strings.Replace(string(deployed), c.from, c.to, 1)
		if !strings.Contains(data, c.to) {
			t.Fatalf("%s: %q is not in the configuration", c.name, c.from)
		}
		if err := os.WriteFile(source, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		p := w.b.PlanFor(source)
		if got := unitLines(p); !p.Valid || !slices.Equal(got, c.want) {
			t.Errorf("%s: valid %v, units %q, want %q %v", c.name, p.Valid, got, c.want, p.Problems)
		}
	}
}

func unitLines(p *Plan) []string {
	var out []string
	for _, u := range p.Units {
		out = append(out, u.Line())
	}
	return out
}

// A key under HARNESS is named by the harness whose value changed, each harness the documents hold.
func TestAgentdKeyChangesNameEachHarness(t *testing.T) {
	old := `{"schema_version": 4, "repos": [{"slug": "o/r", "base": "main"}],
  "extensions": {"opencode": {"models": {"default": "p/m"}}, "claude-code": {"models": {"default": "a/b"}}}}`
	for _, c := range []struct {
		name, from, to string
		want           []string
	}{
		{"the other harness's model", `"a/b"`, `"a/c"`, []string{"extensions.claude-code.models"}},
		{"the default's model", `"p/m"`, `"p/n"`, []string{"extensions.opencode.models"}},
		{"a harness removed", `, "claude-code": {"models": {"default": "a/b"}}`, ``, []string{"extensions.claude-code.models"}},
		{"a repository's harness", `"base": "main"`, `"base": "main", "harness": "claude-code"`, []string{"repos[].harness"}},
	} {
		now := strings.Replace(old, c.from, c.to, 1)
		if now == old {
			t.Fatalf("%s: %q is not in the document", c.name, c.from)
		}
		if got := agentdKeyChanges([]byte(old), []byte(now)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// ABOX_HARNESSES names each installed harness by its id and its alias, the default first.
func TestHarnessPairsNameTheAlias(t *testing.T) {
	if got := harnessPairs([]string{"opencode", "claude-code"}); got != "opencode:opencode,claude-code:claude" {
		t.Errorf("got %q", got)
	}
	if got := harnessPairs(nil); got != "" {
		t.Errorf("none: got %q", got)
	}
}
