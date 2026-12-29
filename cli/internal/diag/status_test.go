package diag_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// configJSON's only model is priced, so the model line needs no catalog answer.
const configJSON = `{
  "schema_version": 4,
  "admin_user": "tester",
  "repos": [],
  "providers": {
    "deepseek": {
      "env": [
        "DEEPSEEK_API_KEY"
      ],
      "settings": {
        "baseURL": "https://api.deepseek.com"
      },
      "models": {
        "flash": {
          "modelID": "deepseek-flash",
          "cost": {
            "input": 0.15,
            "output": 0.6
          }
        }
      }
    }
  },
  "limits": {
    "max_fix_loops": 2,
    "max_cost_per_run_usd": 2,
    "max_cost_per_day_usd": 15
  },
  "extensions": {
    "docker": {},
    "hindsight": {
      "ports": {
        "ui": 9999
      }
    },
    "opencode": {
      "models": {
        "default": "deepseek/deepseek-flash"
      }
    }
  }
}`

const units = `abox-opencode.service abox-agentd.service abox-web.service`

// memoryRecord: the manifest Memory's record keeps, with its model (its cost notice).
const memoryRecord = `{"id":"hindsight","version":"1.0.0","name":"Memory","description":"Long-term memory.",` +
	`"options":{"llm":{"type":"object","description":"Its model.","required":["provider","model"],"properties":{` +
	`"provider":{"type":"string","format":"provider-id","description":"A provider."},"model":{"type":"string","description":"A model."}}}},` +
	`"models":{"llm":{"option":"llm","apis":["openai","anthropic","gemini"]}}}`

type world struct {
	t     *testing.T
	root  string
	paths box.Paths
	sess  sys.Session
	run   *systest.FakeRunner
	env   map[string]string
	now   time.Time
	down  map[string]bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join(root, "etc", "abox"),
		filepath.Join(root, "etc", "systemd", "system"),
		filepath.Join(root, "etc", "credstore.encrypted"),
		filepath.Join(root, "home", "abox", ".local", "state", "abox"),
		filepath.Join(root, "home", "tester", ".abox"),
		filepath.Join(root, "opt", "abox"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, lines := box.CheckConfig("config", []byte(configJSON)); lines != nil {
		t.Fatalf("the test's configuration is not valid: %v", lines)
	}
	w := &world{
		t:    t,
		root: root,
		env:  map[string]string{"ABOX_ROOT": root, "ABOX_TEST_HOSTNAME": "box1"},
		now:  time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC),
		down: map[string]bool{},
		run:  &systest.FakeRunner{},
	}
	instance := fmt.Sprintf(`{"schema":"abox/instance@1","schema_version":1,`+
		`"install_id":"00000000-0000-4000-8000-000000000001",`+
		`"account":{"name":"abox","uid":1001,"group":"abox","home":"%s/home/abox"},`+
		`"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","status":"installed"},"hindsight":{"v":3,"origin":"abox","version":"1.0.0","status":"installed",`+
		`"manifest":`+memoryRecord+`}}}`, root)
	w.write("etc/abox/instance.json", instance, 0o644)
	w.write("home/tester/.abox/config.json", configJSON, 0o600)
	w.write("etc/abox/config.json", configJSON, 0o644)
	w.write("etc/credstore.encrypted/abox-provider-deepseek.cred", "sealed", 0o600)
	for _, unit := range strings.Fields(units) {
		w.write("etc/systemd/system/"+unit, "[Unit]\n", 0o644)
	}
	w.sess = sys.Session{
		Getenv: func(key string) string { return w.env[key] },
		Now:    func() time.Time { return w.now },
		FS:     sys.OSFS{NoSync: true},
		Runner: w.run,
		HTTP:   sys.StubViaRunner{},
	}
	paths, err := box.PathsFromEnv(w.sess.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.paths = paths
	w.run.On("systemctl").Responds(func(c sys.Cmd) sys.Result {
		unit := c.Args[len(c.Args)-1]
		switch c.Args[0] {
		case "show":
			return systest.ShowStates(c, func(unit string) (string, string) {
				if w.down[unit] {
					return "inactive", "enabled"
				}
				return "active", "enabled"
			})
		case "is-active":
			if w.down[unit] {
				return sys.Result{ExitCode: 3, Stdout: []byte("inactive\n")}
			}
			return sys.Result{Stdout: []byte("active\n")}
		case "is-enabled":
			return sys.Result{Stdout: []byte("enabled\n")}
		}
		return sys.Result{}
	})
	w.run.On(sys.StubHTTPProgram).Prints("200\nok")
	w.run.On("docker", "info").Exits(0)
	w.run.On("docker", "exec").Exits(0)
	return w
}

func (w *world) write(rel, body string, mode os.FileMode) {
	w.t.Helper()
	path := filepath.Join(w.root, rel)
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) writeStatus(body string) {
	w.t.Helper()
	path := filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json")
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// report: the details, status's lines as `status -v` prints them under DETAILS.
func (w *world) report() diag.Status {
	data := diag.Collect(context.Background(), w.sess, w.paths, false, filepath.Join(w.root, "home", "tester", ".abox", "config.json"))
	return diag.Status{Text: diag.Details(data, nil), InvalidManifest: data.Manifest.State == "invalid"}
}

func (w *world) ago(d time.Duration) string { return w.now.Add(-d).Format(time.RFC3339) }

func (w *world) ahead(d time.Duration) string { return w.now.Add(d).Format(time.RFC3339) }

func TestReportTheInstalledBox(t *testing.T) {
	w := newWorld(t)
	got := w.report()
	if got.InvalidManifest {
		t.Fatal("a valid manifest was reported invalid")
	}
	want := fmt.Sprintf(`  Account:    abox       uid 1001, home %[1]s/home/abox
  Tools:      %[1]s/opt/abox
  Manifest:   %[1]s/etc/abox/instance.json
  Config:     %[1]s/home/tester/.abox/config.json (valid)
  Deployed:   %[1]s/etc/abox/config.json
  Model:      deepseek/deepseek-flash (key sealed)

  abox-opencode.service      active     enabled
  abox-agentd.service        active     enabled
  abox-web.service           active     enabled

  Memory:   Memory costs are not included in the totals.
  Agentd:   no status yet
`, w.root)
	if got.Text != want {
		t.Errorf("status differs:\n--- got\n%s\n--- want\n%s", got.Text, want)
	}
}

func TestReportTheDaemonStates(t *testing.T) {
	w := newWorld(t)
	server := `"server":{"url":"http://127.0.0.1:49380","version":"2.4.0","pid":123}`
	hb := w.ago(5 * time.Second)
	cases := []struct {
		name   string
		status string
		want   []string
		absent []string
	}{
		{"idle", `{"state":"idle","heartbeat":"` + w.ago(90*time.Second) + `","updated_at":"` + w.ago(90*time.Second) + `"}`,
			[]string{"  Agentd:   idle — last poll 1m ago\n"}, nil},
		{"working", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","started_at":"` + w.ago(time.Hour) +
			`","session_id":"ses_test","change":"o/r#34"}],"heartbeat":"` + hb + `","updated_at":"` + hb + `",` + server + `}`,
			[]string{"  Agentd:   working — building o/r#8 for 1h00m (heartbeat 5s ago)\n",
				"  Session:  ses_test (PR #34)\n",
				"  Server:   http://127.0.0.1:49380 (opencode 2.4.0, pid 123)\n"},
			[]string{"Warning:"}},
		{"working, its agents' last activity", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","started_at":"` + w.ago(time.Hour) +
			`","last_activity_at":"` + w.ago(2*time.Minute) + `"}],"heartbeat":"` + hb + `"}`,
			[]string{"  Agentd:   working — building o/r#8 for 1h00m, last activity 2m ago (heartbeat 5s ago)\n"}, nil},
		{"working without a phase or a start", `{"state":"running","runs":[{"source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + hb + `"}`,
			[]string{"  Agentd:   working — running o/r#8 for  (heartbeat 5s ago)\n"}, nil},
		{"working with a rejected token", `{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + hb +
			`","error":"GitHub rejected the token: sudo abox auth set github_token"}`,
			[]string{"  Warning:  GitHub rejected the token: sudo abox auth set github_token\n"}, nil},
		{"paused", `{"state":"paused","heartbeat":"` + hb + `","updated_at":"` + hb + `"}`,
			[]string{"  Agentd:   paused (status written 5s ago)\n"}, []string{"Warning:"}},
		{"the last run blocked", `{"state":"idle","last_outcome":{"run_id":"r1","source":"github","thread":"o/r#8","repo":"o/r","outcome":"blocked","reason":"tests failed","at":"` +
			hb + `"},"heartbeat":"` + hb + `","updated_at":"` + hb + `"}`,
			[]string{"  Agentd:   idle — last poll 5s ago\n", "  Last run: o/r#8 blocked — tests failed (5s ago)\n"}, nil},
		{"the last run delivered", `{"state":"idle","last_outcome":{"run_id":"r1","source":"github","thread":"o/r#8","repo":"o/r","outcome":"delivered","at":"` +
			hb + `"},"heartbeat":"` + hb + `","updated_at":"` + hb + `"}`,
			[]string{"  Last run: o/r#8 delivered (5s ago)\n"}, []string{"BLOCKED"}},
		{"two runs, the queue and the slots", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","started_at":"` + w.ago(time.Hour) +
			`","session_id":"ses_a","cost_usd":0.5},{"phase":"triaging","source":"github","thread":"o/s#2","repo":"o/s","started_at":"` + w.ago(time.Minute) +
			`"}],"queue":[{"source":"github","thread":"o/r#9","repo":"o/r","queued_at":"` + hb + `"}],"capacity":{"slots":7,"computed":7,"limited_by":"cpu","override":null,"headroom_refusal":null},` +
			`"heartbeat":"` + hb + `","spend_today_usd":0.5,"spend_day":"2026-11-13","budget_day_usd":15,"budget_run_usd":2}`,
			[]string{"  Agentd:   working — building o/r#8 for 1h00m (heartbeat 5s ago)\n", "  Session:  ses_a\n",
				"  Agentd:   working — triaging o/s#2 for 1m (heartbeat 5s ago)\n", "  Queue:    1 waiting: o/r#9\n",
				"  Parallel: 2 of 7 in use (limited by cpu)\n", "  Spend:    today $0.50 / $15.00; 2 runs in flight\n"}, []string{"this run"}},
		{"a project's run, queued thread and last run", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","project":"shop","started_at":"` + w.ago(time.Hour) +
			`"},{"phase":"waiting","source":"github","thread":"o/site#2","repo":"o/site","project":"shop","waiting":{"reason":"the project is busy","since":"` + w.ago(time.Minute) + `"}}],` +
			`"queue":[{"source":"github","thread":"o/r#9","repo":"o/r","project":"shop","queued_at":"` + hb + `"},{"source":"github","thread":"o/x#1","repo":"o/x","queued_at":"` + hb + `"}],` +
			`"last_outcome":{"run_id":"r1","source":"github","thread":"o/site#3","repo":"o/site","project":"shop","outcome":"delivered","at":"` + hb + `"},"heartbeat":"` + hb + `"}`,
			[]string{"  Agentd:   working — building o/r#8 (shop) for 1h00m (heartbeat 5s ago)\n",
				"  Agentd:   waiting — o/site#2 (shop): the project is busy (for 1m)\n",
				"  Last run: o/site#3 (shop) delivered (5s ago)\n", "  Queue:    2 waiting: o/r#9 (shop), o/x#1\n"}, nil},
		{"an override of the slots", `{"state":"idle","capacity":{"slots":3,"computed":7,"limited_by":"cpu","override":3,"headroom_refusal":null},"heartbeat":"` + hb + `"}`,
			[]string{"  Parallel: 0 of 3 in use (set by limits.max_parallel_runs, while the box's cpu allows 7)\n"}, nil},
		{"no capacity file", `{"state":"idle","capacity":{"slots":1,"computed":null,"limited_by":null,"override":null,"problem":"/etc/abox/capacity.json does not exist (run sudo abox config sync)","headroom_refusal":null},"heartbeat":"` + hb + `"}`,
			[]string{"  Parallel: 0 of 1 in use (one job at a time: /etc/abox/capacity.json does not exist (run sudo abox config sync))\n"}, nil},
		{"error", `{"state":"error","error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"` + hb +
			`","updated_at":"` + hb + `"}`,
			[]string{"  Agentd:   ERROR — GitHub rejected the token: sudo abox auth set github_token (5s ago)\n"}, nil},
		{"another state", `{"state":"booting","heartbeat":"` + hb + `","updated_at":"` + hb + `"}`,
			[]string{"  Agentd:   booting (5s ago)\n"}, nil},
		{"the rate limit", fmt.Sprintf(`{"state":"idle","heartbeat":%q,"updated_at":%q,"rate_limited_until":%q,`+
			`"rate_limit_attempts":2,"rate_limit_scope":"issue discovery","repo_host":{"name":"github","state":"rate-limited"}}`, hb, hb, w.ahead(5*time.Minute)),
			[]string{"  github:   rate limited, so discovery is paused until " + w.ahead(5*time.Minute) + " (attempt 2, issue discovery)\n"}, nil},
		{"the rate limit that has passed", fmt.Sprintf(`{"state":"idle","heartbeat":%q,"updated_at":%q,"rate_limited_until":%q}`,
			hb, hb, w.ago(time.Minute)),
			nil, []string{"GitHub:"}},
		{"one model", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + hb +
			`","models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}`,
			[]string{"  Model:    deepseek/deepseek-flash\n"}, []string{"Models:"}},
		{"the role models", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + hb +
			`","models":{"triage":"deepseek/deepseek-pro","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}`,
			[]string{"  Models:   triager deepseek/deepseek-pro, lead deepseek/deepseek-flash, builder deepseek/deepseek-flash, reviewer deepseek/deepseek-flash\n"}, nil},
		{"a key this abox does not know", `{"state":"idle","heartbeat":"` + hb + `","model":"deepseek/deepseek-flash"}`,
			[]string{"  Warning:  status.json: unknown key \"model\" (agentd and abox differ in version? sudo abox doctor)\n"}, nil},
		{"the spend", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","cost_usd":0.0318}],"heartbeat":"` + hb +
			`","budget_run_usd":2,"spend_today_usd":0.42,"spend_day":"2026-11-13","budget_day_usd":15}`,
			[]string{"  Spend:    today $0.42 / $15.00; this run $0.03 / $2.00\n"}, nil},
		{"yesterday's spend", `{"state":"idle","heartbeat":"` + hb + `","spend_today_usd":9.5,"spend_day":"2026-11-12","budget_day_usd":15}`,
			[]string{"  Spend:    today $0.00 / $15.00\n"}, nil},
		{"no limit", `{"state":"idle","heartbeat":"` + hb + `","spend_today_usd":0.42,"spend_day":"2026-11-13","budget_day_usd":0}`,
			[]string{"  Spend:    today $0.42 / no limit\n"}, nil},
		{"an unpriced model", `{"state":"idle","heartbeat":"` + hb + `","spend_today_usd":0,"spend_day":"2026-11-13","budget_day_usd":15,"unpriced_models":["acme/fast"]}`,
			[]string{"  Unpriced: acme/fast: its cost shows as $0 and no cost limit applies to it\n"}, nil},
		{"two unpriced models", `{"state":"idle","heartbeat":"` + hb + `","unpriced_models":["acme/fast","acme/slow"]}`,
			[]string{"  Unpriced: acme/fast, acme/slow: their cost shows as $0 and no cost limit applies to them\n"}, nil},
		{"a source's section", `{"state":"idle","heartbeat":"` + hb + `","sources":{"github":{"state":"ok","auth":"app","login":"abox-test[bot]","repos":{}}},` +
			`"repo_host":{"name":"github","auth":"app","state":"ok"}}`,
			[]string{"  github:   acting as abox-test[bot] (app)\n  Sources:  github ok\n  Repo host: github (app) ok\n"}, []string{"not served"}},
		{"a repository the source cannot serve", `{"state":"idle","heartbeat":"` + hb +
			`","sources":{"github":{"state":"ok","auth":"app","login":"abox-test[bot]","repos":{"o/r":"not-installed","o/s":"suspended"}}}}`,
			[]string{"  github:   o/r is not served (not-installed). Run sudo abox ext status github to see why\n",
				"  github:   o/s is not served (suspended). Run sudo abox ext status github to see why\n"}, nil},
		{"a source with no login has no section", `{"state":"idle","heartbeat":"` + hb + `","sources":{"inbox":{"state":"ok"}}}`,
			[]string{"  Sources:  inbox ok\n"}, []string{"inbox:", "acting as"}},
		{"a daemon with no sources writes no section", `{"state":"idle","heartbeat":"` + hb + `"}`, nil, []string{"GitHub:", "Sources:", "Repo host:"}},
		{"a waiting run", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","slot":0,"started_at":"` + w.ago(time.Hour) +
			`","session_id":"ses_a"},{"phase":"waiting","source":"github","thread":"o/r#9","repo":"o/r","slot":null,"started_at":"` + w.ago(time.Hour) +
			`","waiting":{"reason":"run #8 is changing ` + "`src`" + `","since":"` + w.ago(10*time.Minute) + `","blocker":8}}],` +
			`"capacity":{"slots":2,"computed":2,"limited_by":"cpu","override":null,"headroom_refusal":null},"heartbeat":"` + hb + `"}`,
			[]string{"  Agentd:   working — building o/r#8 for 1h00m (heartbeat 5s ago)\n",
				"  Agentd:   waiting — o/r#9: run #8 is changing `src` (for 10m)\n",
				"  Parallel: 1 of 2 in use (limited by cpu)\n"}, []string{"working — waiting"}},
		{"a stale heartbeat", `{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + w.ago(20*time.Minute) + `","updated_at":"` + hb + `"}`,
			[]string{"  Agentd:   working — building o/r#8 for  (heartbeat 20m ago)\n",
				"  Warning:  the status heartbeat is stale (20m). Check abox-agentd.service\n"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w.writeStatus(c.status)
			got := w.report().Text
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in:\n%s", want, got)
				}
			}
			for _, absent := range c.absent {
				if strings.Contains(got, absent) {
					t.Errorf("printed %q in:\n%s", absent, got)
				}
			}
		})
	}
	if err := os.Remove(filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json")); err != nil {
		t.Fatal(err)
	}
	if got := w.report().Text; !strings.Contains(got, "  Agentd:   no status yet\n") {
		t.Errorf("no status file: %s", got)
	}
}

// agentd with no repo host found says `waiting` and its `warnings`, printed once each.
func TestReportAgentdWaitingAndItsWarnings(t *testing.T) {
	w := newWorld(t)
	recorded, err := os.ReadFile(filepath.Join("testdata", "agentd-waiting-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.writeStatus(strings.TrimSpace(strings.ReplaceAll(string(recorded), "2026-11-22T23:56:50.183Z", w.ago(5*time.Second))))
	got := w.report().Text
	for _, want := range []string{
		"  Agentd:   waiting for repo-host@1 — starts no work (heartbeat 5s ago)\n",
		"  Warning:  agentd: no repo host is found (repo-host@1): agentd waits for one, and starts no work\n",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("%q is not printed once in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "idle") || strings.Contains(got, "Agentd:   waiting (") {
		t.Errorf("another state's line:\n%s", got)
	}
	w.writeStatus(`{"state":"idle","heartbeat":"` + w.ago(5*time.Second) + `","updated_at":"` + w.ago(5*time.Second) +
		`","warnings":["no event source is found (trigger@1): agentd discovers no work"]}`)
	if got := w.report().Text; !strings.Contains(got, "  Agentd:   idle — last poll 5s ago\n  Warning:  agentd: no event source is found (trigger@1): agentd discovers no work\n") {
		t.Errorf("an idle agentd's warning:\n%s", got)
	}
	w.writeStatus(`{"state":"idle","heartbeat":"` + w.ago(5*time.Second) + `"}`)
	if got := w.report().Text; strings.Contains(got, "Warning:") || strings.Contains(got, "waiting for") {
		t.Errorf("a status without them:\n%s", got)
	}
}

// status.json's sources and repo_host, each with its state; a status without them prints neither line.
func TestReportTheSourcesAndTheRepoHost(t *testing.T) {
	w := newWorld(t)
	hb := w.ago(5 * time.Second)
	for _, c := range []struct {
		name, fields string
		want, absent []string
	}{
		{"both", `"sources":{"github":{"state":"ok","auth":"app","login":"abox-test[bot]","repos":{}}},"repo_host":{"name":"github","auth":"app","state":"ok"}`,
			[]string{"  Sources:  github ok\n  Repo host: github (app) ok\n"}, nil},
		{"neither", "", nil, []string{"Sources:", "Repo host:"}},
		{"in name order, each with its state", `"sources":{"zulip":{"state":"error"},"github":{"state":"rate-limited","auth":"app"}},` +
			`"repo_host":{"name":"github","state":"error"}`,
			[]string{"  Sources:  github rate-limited, zulip error\n", "  Repo host: github error\n"}, nil},
		{"a refused credential's hint after its state", `"sources":{"github":{"state":"ok","auth":"app"},"inbox":{"state":"error","error":"the inbox rejected its key: sudo abox ext config inbox"}},` +
			`"repo_host":{"name":"github","state":"ok"}`,
			[]string{"  Sources:  github ok, inbox error (the inbox rejected its key: sudo abox ext config inbox)\n"}, nil},
	} {
		doc := `{"state":"idle","heartbeat":"` + hb + `"`
		if c.fields != "" {
			doc += "," + c.fields
		}
		w.writeStatus(doc + "}")
		got := w.report().Text
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in:\n%s", c.name, want, got)
			}
		}
		for _, absent := range c.absent {
			if strings.Contains(got, absent) {
				t.Errorf("%s: printed %q in:\n%s", c.name, absent, got)
			}
		}
	}
}

// The daemon writes `model_problem` as a string (runner/src/state.ts); the status prints it, once.
func TestReportTheModelProblem(t *testing.T) {
	w := newWorld(t)
	problem := "no model is configured: sudo abox model set default PROVIDER/MODEL"
	w.writeStatus(`{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"` + w.ago(time.Second) +
		`","model_problem":"` + problem + `"}`)
	got := w.report().Text
	want := "  Model:      the daemon reports that it cannot use the model (" + problem + "). See sudo abox doctor\n"
	if strings.Count(got, want) != 1 {
		t.Errorf("the model problem line: count %d in:\n%s", strings.Count(got, want), got)
	}
	if !strings.Contains(got, "  Model:      deepseek/deepseek-flash (key sealed)\n") {
		t.Errorf("the default model line was lost:\n%s", got)
	}
}

func TestReportTheInvalidManifest(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"not-abox/instance@1"}`, 0o644)
	got := w.report()
	if !got.InvalidManifest {
		t.Fatalf("an invalid manifest was not reported: %s", got.Text)
	}
	want := fmt.Sprintf("  Installed:  INVALID manifest %s/etc/abox/instance.json\n", w.root)
	if got.Text != want {
		t.Errorf("invalid manifest report:\n--- got\n%s\n--- want\n%s", got.Text, want)
	}
}

func TestReportWithoutAManifest(t *testing.T) {
	w := newWorld(t)
	if err := os.Remove(filepath.Join(w.root, "etc", "abox", "instance.json")); err != nil {
		t.Fatal(err)
	}
	got := w.report()
	if got.InvalidManifest {
		t.Fatal("a missing manifest is not an invalid one")
	}
	if !strings.Contains(got.Text, "  Installed:  no (missing "+w.root+"/etc/abox/instance.json)\n") {
		t.Errorf("missing manifest: %s", got.Text)
	}
	if strings.Contains(got.Text, "Account:") {
		t.Errorf("a missing manifest printed an account:\n%s", got.Text)
	}
}

// The service account's home is closed to the admin: that is "needs root", not "the daemon has not run".
func TestReportTheUnreadableState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can always search the home")
	}
	w := newWorld(t)
	home := filepath.Join(w.root, "home", "abox")
	if err := os.Chmod(home, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o755) })
	got := w.report().Text
	if !strings.Contains(got, "  Agentd:   run state needs root: sudo abox status\n") {
		t.Errorf("a closed home: %s", got)
	}
	if strings.Contains(got, "no status yet") {
		t.Errorf("a closed home read as 'no status yet':\n%s", got)
	}
}

func TestReportThePhaseOneBox(t *testing.T) {
	w := newWorld(t)
	for _, unit := range strings.Fields(units) {
		if err := os.Remove(filepath.Join(w.root, "etc", "systemd", "system", unit)); err != nil {
			t.Fatal(err)
		}
	}
	got := w.report().Text
	if !strings.Contains(got, "\n  Phase:      the foundation only (no runtimes, secrets or units yet)\n  Units:      none installed yet\n") {
		t.Errorf("phase 1: %s", got)
	}
}

func TestReportTheModelAndMemoryLines(t *testing.T) {
	t.Run("not set", func(t *testing.T) {
		w := newWorld(t)
		w.write("etc/abox/config.json", strings.Replace(configJSON, `"default": "deepseek/deepseek-flash"`, `"default": ""`, 1), 0o644)
		got := w.report().Text
		if !strings.Contains(got, "  Model:      not set (sudo abox model set default <provider/model>)\n") {
			t.Errorf("no model: %s", got)
		}
	})
	t.Run("no key", func(t *testing.T) {
		w := newWorld(t)
		if err := os.Remove(filepath.Join(w.root, "etc", "credstore.encrypted", "abox-provider-deepseek.cred")); err != nil {
			t.Fatal(err)
		}
		got := w.report().Text
		if !strings.Contains(got, "  Model:      deepseek/deepseek-flash (NO KEY: sudo abox provider login deepseek)\n") {
			t.Errorf("no key: %s", got)
		}
	})
	t.Run("Memory not installed", func(t *testing.T) {
		w := newWorld(t)
		w.write("etc/abox/instance.json", fmt.Sprintf(`{"schema":"abox/instance@1","schema_version":1,`+
			`"account":{"name":"abox","uid":1001,"group":"abox","home":"%s/home/abox"}}`, w.root), 0o644)
		got := w.report().Text
		for _, absent := range []string{"Memory:", "abox-hindsight"} {
			if strings.Contains(got, absent) {
				t.Errorf("Memory not installed printed %q:\n%s", absent, got)
			}
		}
	})
}

// An unreadable status file is not "no status yet": its existence is a stat, which needs no read permission.
func TestReportAnUnreadableStatusFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	w := newWorld(t)
	w.writeStatus(`{"state":"idle","heartbeat":"` + w.ago(time.Second) + `"}`)
	path := filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	got := w.report().Text
	if !strings.Contains(got, "  Agentd:   unknown ( ago)\n") {
		t.Errorf("an unreadable status file:\n%s", got)
	}
	if strings.Contains(got, "no status yet") {
		t.Errorf("an unreadable status file read as 'no status yet':\n%s", got)
	}
}

// Root follows no link to the status file: a link there leaves the state unknown, not "no status yet".
func TestReportAsRootFollowsNoLinkButSeesTheFile(t *testing.T) {
	state := func(w *world) string { return filepath.Join(w.root, "home", "abox", ".local", "state", "abox") }
	asRoot := func(w *world) string {
		return diag.Details(diag.Collect(context.Background(), w.sess, w.paths, true, filepath.Join(w.root, "home", "tester", ".abox", "config.json")), nil)
	}
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "status.json"), []byte(`{"state":"idle"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := newWorld(t)
	w.writeStatus(`{"state":"idle","heartbeat":"` + w.ago(time.Second) + `"}`)
	if got := asRoot(w); !strings.Contains(got, "  Agentd:   idle") {
		t.Fatalf("root's plain read:\n%s", got)
	}

	w = newWorld(t)
	if err := os.Symlink(filepath.Join(elsewhere, "status.json"), filepath.Join(state(w), "status.json")); err != nil {
		t.Fatal(err)
	}
	if got := asRoot(w); !strings.Contains(got, "  Agentd:   unknown ( ago)\n") {
		t.Errorf("a status.json that is a link:\n%s", got)
	}

	w = newWorld(t)
	if err := os.RemoveAll(state(w)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, state(w)); err != nil {
		t.Fatal(err)
	}
	if got := asRoot(w); !strings.Contains(got, "  Agentd:   unknown ( ago)\n") {
		t.Errorf("a state directory linked out of the home:\n%s", got)
	}

	w = newWorld(t)
	if err := os.Symlink(filepath.Join(elsewhere, "nothing"), filepath.Join(state(w), "status.json")); err != nil {
		t.Fatal(err)
	}
	if got := asRoot(w); !strings.Contains(got, "  Agentd:   no status yet\n") {
		t.Errorf("a link to nothing:\n%s", got)
	}
}

func TestReportTheUnitStates(t *testing.T) {
	w := newWorld(t)
	w.down["abox-web.service"] = true
	got := w.report().Text
	if !strings.Contains(got, "  abox-web.service           inactive   enabled\n") {
		t.Errorf("an inactive unit:\n%s", got)
	}
}

// Status asks systemd once for its units; a unit systemd says nothing of reads inactive and unknown.
func TestStatusAsksSystemdOnceForItsUnits(t *testing.T) {
	w := newWorld(t)
	w.down["abox-agentd.service"] = true
	got := w.report().Text
	var systemctl []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "systemctl ") {
			systemctl = append(systemctl, c)
		}
	}
	if want := []string{"systemctl show -p ActiveState -p UnitFileState abox-opencode.service abox-agentd.service abox-web.service"}; !slices.Equal(systemctl, want) {
		t.Errorf("systemctl calls %q, want %q", systemctl, want)
	}
	for _, line := range []string{"  abox-opencode.service      active     enabled\n", "  abox-agentd.service        inactive   enabled\n"} {
		if !strings.Contains(got, line) {
			t.Errorf("no line %q in:\n%s", line, got)
		}
	}
	w = newWorld(t)
	w.run = &systest.FakeRunner{}
	w.run.On("systemctl", "show").Prints("ActiveState=\nUnitFileState=\n\nActiveState=\nUnitFileState=\n\nActiveState=\nUnitFileState=\n")
	w.run.On(sys.StubHTTPProgram).Prints("200\nok")
	w.sess.Runner = w.run
	if got := w.report().Text; !strings.Contains(got, "  abox-web.service           inactive   unknown\n") {
		t.Errorf("a unit systemd says nothing of:\n%s", got)
	}
}

func TestReportThePausedBoxsRuns(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/STANDBY", "", 0o644)
	hb := w.ago(5 * time.Second)
	w.writeStatus(`{"state":"paused","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","slot":0,"started_at":"` + w.ago(time.Hour) +
		`","last_activity_at":"` + w.ago(3*time.Minute) + `","session_id":"ses_a","cost_usd":0.25}],"queue":[{"source":"github","thread":"o/s#2","repo":"o/s","queued_at":"` + hb + `"}],` +
		`"capacity":{"slots":2,"computed":2,"limited_by":"cpu","override":null,"headroom_refusal":null},"heartbeat":"` + hb +
		`","spend_today_usd":0.5,"spend_day":"2026-11-13","budget_day_usd":15,"budget_run_usd":2}`)
	got := w.report().Text
	for _, want := range []string{
		"  Agentd:   STANDBY (" + w.root + "/etc/abox/STANDBY)\n",
		"  Agentd:   still working, not polled — building o/r#8 for 1h00m, last activity 3m ago\n",
		"  Session:  ses_a\n",
		"  Queue:    1 waiting: o/s#2\n",
		"  Parallel: 1 of 2 in use (limited by cpu)\n",
		"  Spend:    today $0.50 / $15.00; this run $0.25 / $2.00\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestReportNamesEachRunsID(t *testing.T) {
	w := newWorld(t)
	hb := w.ago(5 * time.Second)
	runs := `"runs":[{"run_id":"20261118094012345-abcdef12","phase":"building","source":"github","thread":"o/r#8","repo":"o/r","slot":0,"started_at":"` +
		w.ago(time.Hour) + `","session_id":"ses_a","change":"o/r#34"},{"run_id":"20261118095000000-0123abcd","phase":"waiting",` +
		`"source":"github","thread":"o/r#9","repo":"o/r","slot":null,"started_at":"` + w.ago(time.Hour) + `","waiting":{"reason":"run #8 is changing src","since":"` +
		w.ago(10*time.Minute) + `","blocker":8}},{"phase":"triaging","source":"github","thread":"o/s#2","repo":"o/s","started_at":"` + w.ago(time.Minute) + `"}]`
	want := []string{
		"  Run:      20261118094012345-abcdef12\n  Session:  ses_a (PR #34)\n",
		"  Agentd:   waiting — o/r#9: run #8 is changing src (for 10m)\n  Run:      20261118095000000-0123abcd\n",
	}
	check := func(name, got, line string) {
		t.Helper()
		for _, want := range append([]string{line}, want...) {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, got)
			}
		}
		if strings.Count(got, "  Run:  ") != 2 {
			t.Errorf("%s: a Run line for a run without an id, or one missing:\n%s", name, got)
		}
	}
	w.writeStatus(`{"state":"running",` + runs + `,"heartbeat":"` + hb + `"}`)
	check("working", w.report().Text,
		"  Agentd:   working — building o/r#8 for 1h00m (heartbeat 5s ago)\n  Run:      20261118094012345-abcdef12\n")
	w.write("etc/abox/STANDBY", "", 0o644)
	w.writeStatus(`{"state":"paused",` + runs + `,"heartbeat":"` + hb + `"}`)
	check("paused", w.report().Text,
		"  Agentd:   still working, not polled — building o/r#8 for 1h00m\n  Run:      20261118094012345-abcdef12\n")
}

func (w *world) collect() *diag.StatusData {
	return diag.Collect(context.Background(), w.sess, w.paths, false, filepath.Join(w.root, "home", "tester", ".abox", "config.json"))
}

func TestStatusDataIsTheReportAsData(t *testing.T) {
	w := newWorld(t)
	hb := w.ago(5 * time.Second)
	w.writeStatus(`{"state":"running","runs":[{"run_id":"r1","phase":"building","step":"build","slot":1,"source":"github","thread":"o/r#8","repo":"o/r",` +
		`"started_at":"` + w.ago(time.Hour) + `","session_id":"ses_a","cost_usd":0.5,"agents":[{"agent":"lead","state":"active"}]}],` +
		`"queue":[{"source":"github","thread":"o/r#9","repo":"o/r","queued_at":"` + hb + `"}],"capacity":{"slots":7,"computed":7,"limited_by":"cpu"},` +
		`"heartbeat":"` + hb + `","spend_today_usd":0.5,"spend_day":"2026-11-13","budget_day_usd":15,"budget_run_usd":2,` +
		`"models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}`)
	data := w.collect()
	if got, want := diag.Details(data, nil), w.report().Text; got != want {
		t.Fatalf("the details of Collect are not the report:\n%s\n--- want\n%s", got, want)
	}
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(string(out), w.root, "<root>")
	got = strings.Replace(got, `"version": "`+buildinfo.Version+`"`, `"version": "<version>"`, 1) + "\n"
	golden := filepath.Join("..", "..", "testdata", "golden", "diag", "status-json", "working.json")
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("status --json differs from %s:\n%s", golden, got)
	}
	var daemon struct {
		Runs []struct {
			Agents []struct{ Agent string } `json:"agents"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data.Daemon, &daemon); err != nil || len(daemon.Runs) != 1 || daemon.Runs[0].Agents[0].Agent != "lead" {
		t.Errorf("the daemon's runs did not pass whole: %+v %v", daemon, err)
	}
}

func TestStatusDataSaysWhatTheStatusFileIs(t *testing.T) {
	w := newWorld(t)
	if got := w.collect(); got.StatusFile != "missing" || got.Daemon != nil {
		t.Errorf("no file: %q %s", got.StatusFile, got.Daemon)
	}
	w.writeStatus(`{"state":`)
	if got := w.collect(); got.StatusFile != "unreadable" || got.Daemon != nil {
		t.Errorf("not JSON: %q %s", got.StatusFile, got.Daemon)
	} else if text := diag.Details(got, nil); !strings.Contains(text, "  Agentd:   unknown (") {
		t.Errorf("not JSON reads as an unknown state:\n%s", text)
	}
	w.writeStatus(`{"state":"idle"}`)
	if got := w.collect(); got.StatusFile != "ok" || string(got.Daemon) != "{\"state\":\"idle\"}\n" {
		t.Errorf("a file: %q %q", got.StatusFile, got.Daemon)
	}
	if os.Geteuid() != 0 {
		_ = os.Remove(filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json"))
		home := filepath.Join(w.root, "home", "abox")
		if err := os.Chmod(home, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(home, 0o755) })
		if got := w.collect(); got.StatusFile != "needs-root" {
			t.Errorf("a closed home: %q", got.StatusFile)
		}
	}
	w.write("etc/abox/instance.json", `{"schema":"other"}`, 0o644)
	if got := w.collect(); got.Manifest.State != "invalid" || got.Account != nil || got.Phase != 0 || !diag.Render(got, nil).InvalidManifest {
		t.Errorf("an invalid manifest: %+v", got)
	}
}

// The owed restarts: one line, the server first, and the runs they wait for; a refused reload in agentd's words.
func TestReportTheOwedRestarts(t *testing.T) {
	w := newWorld(t)
	runs := `{"state":"running","heartbeat":"` + w.ago(5*time.Second) + `","runs":[` +
		`{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","started_at":"` + w.ago(time.Hour) + `"},` +
		`{"phase":"triaging","source":"github","thread":"o/s#3","repo":"o/s","started_at":"` + w.ago(time.Hour) + `"},` +
		`{"phase":"waiting","source":"github","thread":"o/t#4","repo":"o/t"}]`
	w.writeStatus(runs + `}`)
	if got := w.report().Text; strings.Contains(got, "restart owed") || strings.Contains(got, "reload refused") {
		t.Errorf("owed with no owed file:\n%s", got)
	}
	w.write("etc/abox/restart-owed", `{"units":[{"unit":"abox-opencode.service","reason":"provider deepseek's new key","at":"`+w.ago(time.Hour)+`"},`+
		`{"unit":"docker.service","as":"agents","reason":"extension docker: its unit changed","at":"`+w.ago(time.Minute)+`"}]}`+"\n", 0o644)
	got := w.report().Text
	for _, want := range []string{
		"  Restart:  restart owed: abox-opencode.service, docker (agents) (2 runs running); new runs wait\n" +
			"            abox-opencode.service: provider deepseek's new key (1h00m ago)\n" +
			"            docker (agents): extension docker: its unit changed (1m ago)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	data, err := json.Marshal(diag.Collect(context.Background(), w.sess, w.paths, false, ""))
	if err != nil || !strings.Contains(string(data), `"restart_owed":{"units":[{"unit":"abox-opencode.service","name":"abox-opencode.service",`+
		`"reason":"provider deepseek's new key","at":"`+w.ago(time.Hour)+`"},{"unit":"docker.service","as":"agents","name":"docker (agents)",`+
		`"reason":"extension docker: its unit changed","at":"`+w.ago(time.Minute)+`"}],"runs":2}`) {
		t.Errorf("%s %v", data, err)
	}
	w.writeStatus(runs + `,"reload":{"at":"` + w.ago(time.Second) + `","digest":"sha256:0","error":"reload refused: /etc/abox/capacity.json is not valid JSON"}}`)
	if got := w.report().Text; !strings.Contains(got, "  Warning:  agentd: reload refused: /etc/abox/capacity.json is not valid JSON\n") {
		t.Errorf("the refused reload not said:\n%s", got)
	}
}

// The server line names the box's harness and no pid it does not have.
func TestTheServerLineNamesTheHarness(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`, 0o644)
	if err := os.MkdirAll(filepath.Join(w.root, "opt/abox/extensions/claude-code"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.write("opt/abox/extensions/claude-code/extension.json", `{"id":"claude-code","version":"1.0.0","name":"Claude","description":"x","icon":"icon.png"}`, 0o644)
	w.write("opt/abox/extensions/claude-code/icon.png", string(ext.PlaceholderIcon()), 0o644)
	w.writeStatus(`{"state":"idle","heartbeat":"` + w.ago(5*time.Second) + `","server":{"url":"unix:/run/abox-svc/agent-harness-1/claude-code.sock","version":"2.1.331","pid":0}}`)
	got := w.report().Text
	if want := "  Server:   unix:/run/abox-svc/agent-harness-1/claude-code.sock (Claude 2.1.331)\n"; !strings.Contains(got, want) {
		t.Fatalf("missing %q in:\n%s", want, got)
	}
}

// With Claude, a box with no Anthropic key runs on the Claude sign-in, said (no owners asked).
func TestStatusSaysTheClaudeSignIn(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}}}`, 0o644)
	got := w.report().Text
	if want := "  Model:      anthropic/claude-sonnet-5-5 (sign-in)\n"; !strings.Contains(got, want) {
		t.Errorf("missing %q in:\n%s", want, got)
	}
}

// No harness is a state: a box whose configuration names none says so, "harness": "" in JSON and a Harness
// row that reads none; a box with no deployed configuration says nothing of a harness.
func TestStatusOfABoxWithNoHarnessSaysNone(t *testing.T) {
	w := newWorld(t)
	if err := os.Remove(filepath.Join(w.root, "etc/abox/config.json")); err != nil {
		t.Fatal(err)
	}
	if data, err := json.Marshal(w.collect()); err != nil || strings.Contains(string(data), `"harness"`) {
		t.Errorf("no deployed configuration: %s %v", data, err)
	}
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"github":{}}}`, 0o644)
	d := w.collect()
	if data, err := json.Marshal(d); err != nil || !strings.Contains(string(data), `"harness":""`) {
		t.Errorf("the JSON: %s %v", data, err)
	}
	if got := diag.Render(d, nil).Text; !strings.Contains(got, "  Harness     none\n") || strings.Contains(got, "OpenCode") {
		t.Errorf("the text:\n%s", got)
	}
}
