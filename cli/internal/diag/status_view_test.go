package diag_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// claudeBox: a box on Claude with its six roles set and five extensions installed.
func claudeBox(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"claude-code":{"models":{`+
		`"default":"anthropic/claude-haiku-5-5#medium","small":"anthropic/claude-haiku-5-5#low","roles":{`+
		`"triage":"anthropic/claude-sonnet-5-5","lead":"anthropic/claude-opus-5-5","builder":"anthropic/claude-opus-5-5#high",`+
		`"reviewer":"anthropic/claude-opus-5-5#high"}}}}}`, 0o644)
	record := func(id, name, status string) string {
		return `"` + id + `":{"v":3,"origin":"abox","version":"1.0.0","status":"` + status + `","manifest":{"id":"` + id +
			`","version":"1.0.0","name":"` + name + `","description":"x"}}`
	}
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.root+`/home/abox"},"extensions":{`+strings.Join([]string{record("claude-code", "Claude", "installed"),
		record("github", "GitHub", "installed"), record("hindsight", "Memory", "installed"), record("docker", "Docker", "installed"),
		record("mise", "mise", "installed")}, ",")+`}}`, 0o644)
	if err := os.MkdirAll(filepath.Join(w.root, "opt/abox/extensions/claude-code"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.write("opt/abox/extensions/claude-code/extension.json", `{"id":"claude-code","version":"1.0.0","name":"Claude","description":"x","icon":"icon.png"}`, 0o644)
	w.write("opt/abox/extensions/claude-code/icon.png", string(ext.PlaceholderIcon()), 0o644)
	for _, unit := range strings.Fields(units) {
		_ = os.Remove(filepath.Join(w.root, "etc/systemd/system", unit))
	}
	for _, unit := range []string{"abox-claude-code.service", "abox-agentd.service", "abox-web.service"} {
		w.write("etc/systemd/system/"+unit, "[Unit]\n", 0o644)
	}
	return w
}

// fromClient: the data as a client renders it, box-1 the default box reached at its address.
func fromClient(d *diag.StatusData) (*diag.StatusData, *render.Renderer) {
	d.Client = &diag.StatusClient{Version: "1.2.3", Boxes: "/Users/t/.config/abox/boxes.json", Config: "/Users/t/.abox/config.json",
		Default: "box-1", Box: "box-1", Dest: "someone@192.0.2.10", Chosen: "the default box", Machine: "Mac", Home: "/Users/t"}
	r := render.New(false, nil)
	r.Box, r.BoxIsDefault = "box-1", true
	return d, r
}

// A client's view of a paused box on the Claude sign-in: this machine, then the box; a skill the store lists with no
// folder, then the sync owed, last.
func TestStatusFromAClientOfAPausedSignedInBox(t *testing.T) {
	w := claudeBox(t)
	w.write("etc/abox/STANDBY", "", 0o644)
	w.writeStatus(`{"state":"paused","capacity":{"slots":1,"computed":1,"limited_by":"ram"},"heartbeat":"` + w.ago(5*time.Second) +
		`","spend_today_usd":0,"spend_day":"2026-11-13","budget_day_usd":15}`)
	d, r := fromClient(w.collect())
	d.Version = "1.2.3"
	d.Sync = &diag.StatusSync{SkillsMissing: []string{"abox-sample-skill"}, Owed: []configsync.Owed{{What: "config", Where: "on the box"}}}
	want := `abox 1.2.3 on this Mac · box box-1 (default)

THIS MACHINE
  Client      abox 1.2.3
  Boxes       ~/.config/abox/boxes.json · default: box-1
  Config      ~/.abox/config.json

BOX  box-1 · someone@192.0.2.10 · abox 1.2.3
  Harness     Claude · signed in (subscription)
  Agents      ● standby                    end it: abox standby off
  Runs        0 running · 1 slot (limited by RAM)
  Spend       unlimited · the harness reports no cost on a sign-in
  Models      default   anthropic/claude-haiku-5-5   medium
              small     anthropic/claude-haiku-5-5   low
              abox      = default
              triage    anthropic/claude-sonnet-5-5
              lead      anthropic/claude-opus-5-5
              builder   anthropic/claude-opus-5-5    high
              reviewer  anthropic/claude-opus-5-5    high
              explorer  = default
  Extensions  Claude · Docker · GitHub · Memory · mise
  Config      ~/.abox/config.json on the box (valid)

! Skill abox-sample-skill is listed but missing on the box. Run abox skills remove abox-sample-skill to remove it
! Config changed on the box. Run abox config sync
More detail: abox status -v · checks: abox doctor
`
	if got := diag.Render(d, r).Text; got != want {
		t.Errorf("the client's view:\n%s\n--- want\n%s", got, want)
	}
}

// On the box itself: no THIS MACHINE, the box by its hostname; a working box on an API key, its roles on the default.
func TestStatusOnTheBoxWorkingOnAnAPIKey(t *testing.T) {
	w := claudeBox(t)
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"claude-code":{"models":{"default":"anthropic/claude-opus-5-5#high"}}}}`, 0o644)
	w.write("etc/credstore.encrypted/abox-provider-anthropic.cred", "sealed", 0o600)
	w.writeStatus(`{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","cost_usd":0.0318}],` +
		`"queue":[{"thread":"o/r#9"}],"capacity":{"slots":2,"computed":2,"limited_by":"cpu"},"heartbeat":"` + w.ago(5*time.Second) +
		`","spend_today_usd":0.42,"spend_day":"2026-11-13","budget_day_usd":15,"budget_run_usd":2}`)
	d := w.collect()
	d.Version = "1.2.3"
	want := `BOX  box1 (this machine) · abox 1.2.3
  Harness     Claude · API key
  Agents      ● working: building o/r#8
  Runs        1 running · 1 queued · 2 slots (limited by CPU)
  Spend       today $0.42 of $15.00 · this run $0.03 of $2.00
  Models      default   anthropic/claude-opus-5-5  high
              small     = default
              abox      = default
              triage    = default
              lead      = default
              builder   = default
              reviewer  = default
              explorer  = default
  Extensions  Claude · Docker · GitHub · Memory · mise
  Config      ~/.abox/config.json (valid)

More detail: sudo abox status -v · checks: sudo abox doctor
`
	if got := diag.Render(d, nil).Text; got != want {
		t.Errorf("the box's view:\n%s\n--- want\n%s", got, want)
	}
	// -v: the details follow under DETAILS, today's lines whole
	r := render.New(false, nil)
	r.Verbose = true
	got := diag.Render(d, r).Text
	details := "\nDETAILS\n" + diag.Details(d, nil) + "\nChecks: sudo abox doctor\n"
	if !strings.HasSuffix(got, details) || !strings.Contains(details, "  Agentd:   working — building o/r#8") ||
		!strings.Contains(details, "  abox-claude-code.service   active     enabled\n") || strings.Contains(got, "More detail") {
		t.Errorf("-v:\n%s", got)
	}
}

// The agents' row says what they do and the command that changes it; a problem row brings Next.
func TestStatusSaysWhatTheAgentsDo(t *testing.T) {
	w := newWorld(t)
	hb := w.ago(5 * time.Second)
	for _, c := range []struct {
		name, status string
		down         bool
		want         []string
		next         bool
	}{
		{"idle", `{"state":"idle","heartbeat":"` + hb + `"}`, false, []string{"  Agents      ● idle\n"}, false},
		{"two runs", `{"state":"running","runs":[{"phase":"building","thread":"o/r#8"},{"phase":"waiting","thread":"o/r#9"}],"heartbeat":"` + hb + `"}`,
			false, []string{"  Agents      ● working: building o/r#8 · o/r#9 waits\n"}, false},
		{"not running", `{"state":"idle","heartbeat":"` + hb + `"}`, true,
			[]string{"  Agents      ✗ not running (inactive)     start: sudo abox doctor --fix\n"}, true},
		{"an error", `{"state":"error","error":"the token was refused: sudo abox auth set github_token","heartbeat":"` + hb + `"}`, false,
			[]string{"  Agents      ✗ error\n", "\n✗ agentd: the token was refused: sudo abox auth set github_token\n"}, true},
		{"waiting for a provider", `{"state":"waiting","waiting":"repo-host@1","heartbeat":"` + hb + `"}`, false,
			[]string{"  Agents      ● waiting for repo-host@1: starts no work\n"}, false},
		{"a stale heartbeat", `{"state":"running","runs":[{"phase":"building","thread":"o/r#8"}],"heartbeat":"` + w.ago(20*time.Minute) + `"}`, false,
			[]string{"\n! The status heartbeat is stale (20m). Run sudo abox doctor to check it\n"}, false},
		{"a run's rejected credential", `{"state":"running","runs":[{"phase":"delivering","thread":"o/r#8"}],"error":"the token was refused",` +
			`"sources":{"github":{"state":"ok","login":"bot","repos":{"o/s":"suspended"}}},"heartbeat":"` + hb + `"}`, false,
			[]string{"\n! the token was refused\n! github: o/s is not served (suspended). Run sudo abox ext status github to see why\n"}, false},
		{"no status yet", "", false, []string{"  Agents      ● no status yet\n"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json"))
			if c.status != "" {
				w.writeStatus(c.status)
			}
			w.down["abox-agentd.service"] = c.down
			got := diag.Render(w.collect(), nil).Text
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in:\n%s", want, got)
				}
			}
			if strings.Contains(got, "\nNext: sudo abox doctor\n") != c.next {
				t.Errorf("Next %v:\n%s", c.next, got)
			}
		})
	}
}

// The spend: unlimited when the default model is unpriced (each reason said), no limit without the day's cap.
func TestStatusSaysTheSpend(t *testing.T) {
	for _, c := range []struct {
		spend *diag.StatusSpend
		want  string
	}{
		{&diag.StatusSpend{Mode: "unlimited", Why: "no-price"}, "  Spend       unlimited · deepseek/deepseek-flash has no price\n"},
		{&diag.StatusSpend{Mode: "unlimited", Why: "unpriced"}, "  Spend       unlimited · the harness reports no cost for deepseek/deepseek-flash\n"},
		{&diag.StatusSpend{Mode: "no-limit", TodayUSD: "0.42"}, "  Spend       today $0.42 · no limit · 2 runs in flight\n"},
		{&diag.StatusSpend{Mode: "limited", TodayUSD: "1", LimitUSD: "15", InFlight: 2}, "  Spend       today $1.00 of $15.00 · 2 runs in flight\n"},
	} {
		d := &diag.StatusData{Version: "1.2.3", Manifest: diag.StatusManifest{State: "ok"}, Phase: 2, Deployed: diag.StatusFile{State: "present"},
			Model: &diag.StatusModel{Ref: "deepseek/deepseek-flash", Provider: "deepseek", KeySealed: true}, StatusFile: "ok"}
		switch c.spend.Why {
		case "no-price":
			d.Model.Notes = []string{"warning: deepseek/deepseek-flash has no price; its cost counts as $0 and the cost limits do not apply."}
		case "unpriced":
			d.Daemon = json.RawMessage(`{"state":"idle","unpriced_models":["deepseek/deepseek-flash"]}`)
		default:
			d.Daemon = json.RawMessage(`{"state":"running","runs":[{"phase":"building"},{"phase":"triaging"}],"spend_today_usd":` + c.spend.TodayUSD +
				`,"budget_day_usd":` + map[string]string{"": "0"}[c.spend.LimitUSD] + c.spend.LimitUSD + `}`)
		}
		if got := diag.Render(d, nil).Text; !strings.Contains(got, c.want) {
			t.Errorf("missing %q in:\n%s", c.want, got)
		}
	}
}

// A failed extension is marked in the row and named with its command; no default model or key is a problem; Next.
func TestStatusSaysTheProblems(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox","uid":1001,"group":"abox","home":"`+
		w.root+`/home/abox"},"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","status":"installed"},`+
		`"mise":{"v":3,"origin":"abox","version":"1.0.0","status":"failed"}}}`, 0o644)
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"opencode":{"models":{"default":"zai/glm-5","roles":{"lead":"deepseek/deepseek-flash"}}}}}`, 0o644)
	w.down["abox-web.service"] = true
	got := diag.Render(w.collect(), nil).Text
	for _, want := range []string{
		"  Harness     opencode · no key\n",
		"  Extensions  docker · ✗ mise\n",
		"\n✗ No key for provider zai, which the default model uses. Run sudo abox provider login zai\n" +
			"✗ abox-web.service is inactive. Run sudo abox doctor --fix to repair it\n" +
			"✗ Extension mise failed to apply. Run sudo abox ext status mise to see why\n" +
			"Next: sudo abox doctor\nMore detail: sudo abox status -v\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"opencode":{}}}`, 0o644)
	if got := diag.Render(w.collect(), nil).Text; !strings.Contains(got, "  Models      default   not set\n") ||
		!strings.Contains(got, "✗ No default model is set. Run sudo abox model set default <provider/model>\n") {
		t.Errorf("no default model:\n%s", got)
	}
}

// The layout fits 80 columns, and 60, coloured or not; a colour is only on a terminal (the paint).
func TestStatusFitsTheTerminal(t *testing.T) {
	w := claudeBox(t)
	w.writeStatus(`{"state":"running","runs":[{"phase":"building","thread":"o/a-repository-with-a-long-name#8"},{"phase":"triaging","thread":"o/r#9"}],` +
		`"capacity":{"slots":2,"computed":2,"limited_by":"cpu"},"heartbeat":"` + w.ago(time.Second) + `"}`)
	w.write("etc/abox/STANDBY", "", 0o644)
	for _, width := range []int{60, 80} {
		for _, p := range []ui.Paint{{Plain: true}, {Level: ui.Level256, Theme: ui.Theme("dark")}} {
			d, r := fromClient(w.collect())
			r.Width = width
			got := diag.RenderPaint(d, r, p).Text
			for _, line := range strings.Split(got, "\n") {
				if ansi.StringWidth(line) > width && !strings.HasPrefix(ansi.Strip(line), "! ") {
					t.Errorf("%d columns: %d cells: %q", width, ansi.StringWidth(line), ansi.Strip(line))
				}
			}
			if strings.Contains(got, "\x1b") == p.Plain {
				t.Errorf("paint %+v: escapes %v", p, !p.Plain)
			}
			if !strings.Contains(ansi.Strip(got), "  Agents      ● standby · still working:") {
				t.Errorf("%d columns:\n%s", width, ansi.Strip(got))
			}
		}
	}
}

// The runs in flight are lanes under the Runs row, on a terminal of 80 columns or more: never in a pipe, whatever its
// width or its colours, nor on a narrower terminal.
func TestStatusShowsTheLanesOnAWideTerminal(t *testing.T) {
	w := claudeBox(t)
	w.writeStatus(`{"state":"running","runs":[` +
		`{"phase":"building","thread":"acme/web#142","review_rounds":1,"cost_usd":0.42,"agents":[{"agent":"lead","state":"active"},{"agent":"builder","state":"active"}]},` +
		`{"phase":"delivering","step":"verifying","thread":"o/r#9","cost_usd":0.03}],` +
		`"capacity":{"slots":3,"computed":3,"limited_by":"cpu"},"heartbeat":"` + w.ago(time.Second) + `"}`)
	d := w.collect()
	const counts = "  Runs        2 running · 3 slots (limited by CPU)\n"
	colours := ui.Paint{Level: ui.Level256, Theme: ui.Theme("dark")}
	for _, c := range []struct {
		name     string
		terminal bool
		width    int
		paint    ui.Paint
		want     string
	}{
		{"a terminal", true, 80, colours, counts +
			"              acme/web#142  ■ ── ■ ── ▣ ── □ ┃ ○  builder · round 1  $0.42\n" +
			"              o/r#9         ■ ── ■ ── ■ ── ■ ┃ ○  agentd · verifies  $0.03\n"},
		{"NO_COLOR", true, 80, ui.Paint{Plain: true}, counts +
			"              acme/web#142  t ── l ── B ── r ┃ ○  builder · round 1  $0.42\n" +
			"              o/r#9         t ── l ── b ── r ┃ ○  agentd · verifies  $0.03\n"},
		{"79 columns", true, 79, colours, counts},
		{"a pipe with colours", false, 0, colours, counts},
		{"a wide pipe", false, 200, ui.Paint{Plain: true}, counts},
	} {
		r := render.New(false, nil)
		r.Terminal, r.Width = c.terminal, c.width
		if got := ansi.Strip(diag.RenderPaint(d, r, c.paint).Text); !strings.Contains(got, c.want+"  Spend ") {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}

// What the service account wrote reaches a coloured terminal with every control character as ?: only abox's own
// escapes are there.
func TestStatusTextFromTheBoxIsMadeSafe(t *testing.T) {
	w := newWorld(t)
	w.writeStatus(`{"state":"running","runs":[{"phase":"building","thread":"o/\u001b[2Jr#8"}],"error":"tests \u001b]0;pwned\u0007failed \u009b2J",` +
		`"heartbeat":"` + w.ago(time.Second) + `"}`)
	r := render.New(false, nil)
	r.Verbose = true
	got := diag.RenderPaint(w.collect(), r, ui.Paint{Level: ui.Level256, Theme: ui.Theme("dark")}).Text
	for _, bad := range []string{"\x1b[2J", "\x1b]0;", "\a", "\u009b"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q reached the terminal:\n%q", bad, got)
		}
	}
	for _, want := range []string{"building o/?[2Jr#8", "tests ?]0;pwned?failed ?2J"} {
		if strings.Count(ansi.Strip(got), want) < 2 {
			t.Errorf("%q not in the summary and the details:\n%s", want, ansi.Strip(got))
		}
	}
}

// A box with a harness beside the default: the Harness row names the default as such and the others,
// and status points to abox harness status.
func TestStatusNamesEveryHarness(t *testing.T) {
	w := claudeBox(t)
	data, err := os.ReadFile(filepath.Join(w.root, "etc/abox/instance.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.write("etc/abox/instance.json", strings.Replace(string(data), `"extensions":{`,
		`"extensions":{"opencode":`+string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode")))+`,`, 1), 0o644)
	d := w.collect()
	if len(d.OtherHarnesses) != 1 || d.OtherHarnesses[0] != "OpenCode" {
		t.Fatalf("the others: %v", d.OtherHarnesses)
	}
	got := diag.Render(d, nil).Text
	if !strings.Contains(got, "\n  Harness     Claude, OpenCode · runs that name none: Claude · signed in (subscription)\n") ||
		!strings.Contains(got, "\nEach harness: sudo abox harness status\n") {
		t.Errorf("two harnesses:\n%s", got)
	}
	if one := diag.Render(claudeBox(t).collect(), nil).Text; strings.Contains(one, "also") || strings.Contains(one, "Each harness") {
		t.Errorf("one harness:\n%s", one)
	}
}
