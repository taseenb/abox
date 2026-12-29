package diag_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/diag"
)

// Every role in status's order: a role with no model of its own uses the default, the variant apart, each key as
// model show says it; the keys' providers are the auth of a harness with no subscription.
func TestStatusDataHasEveryRoleAndTheKeys(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash#high",`+
		`"roles":{"reviewer":"zai/glm-5"}}}}}`, 0o644)
	got := w.collect()
	want := []diag.StatusRole{
		{Role: "default", Ref: "deepseek/deepseek-flash", Variant: "high", Key: "sealed"},
		{Role: "small", UsesDefault: true}, {Role: "abox", UsesDefault: true}, {Role: "triage", UsesDefault: true},
		{Role: "lead", UsesDefault: true}, {Role: "builder", UsesDefault: true}, {Role: "reviewer", Ref: "zai/glm-5", Key: "missing"},
		{Role: "explorer", UsesDefault: true},
	}
	if !reflect.DeepEqual(got.Models, want) {
		t.Errorf("roles: %+v", got.Models)
	}
	if a := got.Auth; a == nil || a.Mode != "keys" || !reflect.DeepEqual(a.Providers, []string{"deepseek"}) {
		t.Errorf("auth: %+v", a)
	}
	if got.Host != "box1" {
		t.Errorf("host: %q", got.Host)
	}
}

// The abox slot is a row after small, its model when it is set (unset, `abox ask` uses the default: `= default`).
func TestStatusDataShowsTheAboxSlotWhenSet(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash",`+
		`"abox":"zai/glm-5#high"}}}}`, 0o644)
	got := w.collect()
	want := []diag.StatusRole{
		{Role: "default", Ref: "deepseek/deepseek-flash", Key: "sealed"}, {Role: "small", UsesDefault: true},
		{Role: "abox", Ref: "zai/glm-5", Variant: "high", Key: "missing"}, {Role: "triage", UsesDefault: true},
		{Role: "lead", UsesDefault: true}, {Role: "builder", UsesDefault: true}, {Role: "reviewer", UsesDefault: true},
		{Role: "explorer", UsesDefault: true},
	}
	if !reflect.DeepEqual(got.Models, want) {
		t.Errorf("roles: %+v", got.Models)
	}
}

// A harness with a subscription: its sign-in (unpriced: the spend is unlimited) when no key is sealed, else the key.
func TestStatusDataSaysTheSignInOrTheKey(t *testing.T) {
	config := `{"schema_version":4,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-haiku-5-5#medium"}}}}`
	for _, c := range []struct {
		name  string
		key   bool
		mode  string
		spend *diag.StatusSpend
	}{
		{"the sign-in", false, "sign-in", &diag.StatusSpend{Mode: "unlimited", Why: "sign-in"}},
		{"an API key", true, "api-key", nil},
	} {
		w := newWorld(t)
		w.write("etc/abox/config.json", config, 0o644)
		if c.key {
			w.write("etc/credstore.encrypted/abox-provider-anthropic.cred", "sealed", 0o600)
		}
		got := w.collect()
		if got.Auth == nil || got.Auth.Mode != c.mode || !reflect.DeepEqual(got.Auth.Providers, []string{"anthropic"}) {
			t.Errorf("%s: auth %+v", c.name, got.Auth)
		}
		if !reflect.DeepEqual(got.Spend, c.spend) {
			t.Errorf("%s: spend %+v", c.name, got.Spend)
		}
	}
}

// The installed extensions by name, the harness first; a failed apply's by its id, marked.
func TestStatusDataListsTheExtensions(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.root+`/home/abox"},"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","status":"installed"},`+
		`"hindsight":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","manifest":`+memoryRecord+`},`+
		`"mise":{"v":3,"origin":"abox","version":"1.0.0","status":"failed"},`+
		`"opencode":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","manifest":{"id":"opencode","version":"1.0.0","name":"OpenCode","description":"x"}}}}`, 0o644)
	want := []diag.StatusExt{{ID: "opencode", Name: "OpenCode", Harness: true}, {ID: "docker", Name: "docker"},
		{ID: "hindsight", Name: "Memory"}, {ID: "mise", Name: "mise", Failed: true}}
	if got := w.collect().Extensions; !reflect.DeepEqual(got, want) {
		t.Errorf("extensions: %+v", got)
	}
}

// What the agents do, from agentd's unit, the kill switch and status.json; the runs and their slots; the day's spend.
func TestStatusDataSaysTheAgentsTheRunsAndTheSpend(t *testing.T) {
	w := newWorld(t)
	hb := w.ago(5 * time.Second)
	cases := []struct {
		name   string
		status string
		setup  func()
		agents *diag.StatusAgents
		runs   *diag.StatusRuns
		spend  *diag.StatusSpend
	}{
		{"no status yet", "", nil, &diag.StatusAgents{State: "no-status"}, nil, nil},
		{"idle", `{"state":"idle","heartbeat":"` + hb + `","capacity":{"slots":1,"computed":1,"limited_by":"ram"},` +
			`"spend_today_usd":0.42,"spend_day":"2026-11-13","budget_day_usd":15}`, nil,
			&diag.StatusAgents{State: "idle"}, &diag.StatusRuns{Slots: 1, LimitedBy: "ram"},
			&diag.StatusSpend{Mode: "limited", TodayUSD: "0.42", LimitUSD: "15"}},
		{"working", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","cost_usd":0.0318},` +
			`{"phase":"waiting","source":"github","thread":"o/r#9","repo":"o/r"}],"queue":[{"thread":"o/s#1"}],` +
			`"capacity":{"slots":3,"computed":7,"limited_by":"cpu","override":3},"heartbeat":"` + hb + `",` +
			`"spend_today_usd":0.42,"spend_day":"2026-11-13","budget_day_usd":0,"budget_run_usd":2}`, nil,
			&diag.StatusAgents{State: "working", Doing: []string{"building o/r#8", "o/r#9 waits"}},
			&diag.StatusRuns{Running: 1, Queued: 1, Slots: 3, LimitedBy: "cpu", SetBy: "limits.max_parallel_runs"},
			&diag.StatusSpend{Mode: "no-limit", TodayUSD: "0.42", RunUSD: "0.0318", RunLimitUSD: "2"}},
		{"two runs, one slot for want of a file", `{"state":"running","runs":[{"phase":"building","thread":"o/r#8"},{"phase":"triaging","thread":"o/s#2"}],` +
			`"capacity":{"slots":1,"problem":"no capacity file"},"spend_today_usd":1,"spend_day":"2026-11-13","budget_day_usd":15}`, nil,
			&diag.StatusAgents{State: "working", Doing: []string{"building o/r#8", "triaging o/s#2"}},
			&diag.StatusRuns{Running: 2, Slots: 1, Problem: "no capacity file"},
			&diag.StatusSpend{Mode: "limited", TodayUSD: "1", LimitUSD: "15", InFlight: 2}},
		{"the default model unpriced by the harness", `{"state":"idle","spend_today_usd":0,"spend_day":"2026-11-13","budget_day_usd":15,` +
			`"unpriced_models":["deepseek/deepseek-flash"]}`, nil,
			&diag.StatusAgents{State: "idle"}, &diag.StatusRuns{}, &diag.StatusSpend{Mode: "unlimited", Why: "unpriced"}},
		{"waiting for a provider", `{"state":"waiting","waiting":"repo-host@1"}`, nil,
			&diag.StatusAgents{State: "waiting", Detail: "repo-host@1"}, &diag.StatusRuns{}, nil},
		{"an error", `{"state":"error","error":"the token was refused"}`, nil,
			&diag.StatusAgents{State: "error", Detail: "the token was refused"}, &diag.StatusRuns{}, nil},
		{"paused", `{"state":"paused","runs":[{"phase":"building","thread":"o/r#8"}]}`, func() { w.write("etc/abox/STANDBY", "", 0o644) },
			&diag.StatusAgents{State: "standby", Doing: []string{"building o/r#8"}}, &diag.StatusRuns{Running: 1}, nil},
		{"agentd not running", `{"state":"idle"}`, func() { w.down["abox-agentd.service"] = true },
			&diag.StatusAgents{State: "not-running", Detail: "inactive"}, &diag.StatusRuns{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(filepath.Join(w.root, "etc", "abox", "STANDBY"))
			_ = os.Remove(filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json"))
			delete(w.down, "abox-agentd.service")
			if c.status != "" {
				w.writeStatus(c.status)
			}
			if c.setup != nil {
				c.setup()
			}
			got := w.collect()
			for what, pair := range map[string][2]any{"agents": {got.Agents, c.agents}, "runs": {got.Runs, c.runs}, "spend": {got.Spend, c.spend}} {
				if !reflect.DeepEqual(pair[0], pair[1]) {
					g, _ := json.Marshal(pair[0])
					x, _ := json.Marshal(pair[1])
					t.Errorf("%s: %s, want %s", what, g, x)
				}
			}
		})
	}
}

// A model with no price makes the spend unlimited: no cap counts it.
func TestStatusDataAnUnpricedDefaultIsUnlimited(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":4,"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"models":{"flash":{"modelID":"deepseek-flash"}}}},`+
		`"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}}`, 0o644)
	w.writeStatus(`{"state":"idle","spend_today_usd":0,"spend_day":"2026-11-13","budget_day_usd":15}`)
	if got := w.collect().Spend; !reflect.DeepEqual(got, &diag.StatusSpend{Mode: "unlimited", Why: "no-price"}) {
		t.Errorf("spend: %+v", got)
	}
}
