package creds

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// --harness: the installed harness acts as without it; an alias is its harness; a word that is no harness is a usage
// error; a harness not installed is refused naming its ext add.
func TestTheModelVerbsTakeTheHarness(t *testing.T) {
	w := modelBox(t)
	for _, args := range [][]string{{"model", "show", "--harness", "opencode"}, {"model", "list", "--harness", "opencode"}} {
		if code, out, errOut := w.run(args...); code != 0 {
			t.Errorf("%v: %d %s%s", args, code, out, errOut)
		}
	}
	for _, verb := range [][]string{{"model", "show"}, {"model", "list"}, {"model", "set", "small", "deepseek/deepseek-flash", "--no-test"}, {"model"}} {
		code, out, errOut := w.run(append(verb, "--harness", "nope")...)
		if code != 2 || !strings.Contains(errOut, "--harness is one of claude-code, opencode") {
			t.Errorf("%v --harness nope: %d %s%s", verb, code, out, errOut)
		}
		code, out, errOut = w.run(append(verb, "--harness", "claude")...)
		if code != 1 || !strings.Contains(errOut, "claude-code is not installed. Run sudo abox ext add claude-code") {
			t.Errorf("%v --harness claude: %d %s%s", verb, code, out, errOut)
		}
	}
}

// model show --all: each installed harness's models under its name, by id, the default marked; one with no model says
// it runs nothing and names model set --harness; --json is one object of harnesses; --all and --harness are one or the
// other.
func TestModelShowAllShowsEveryHarness(t *testing.T) {
	w := modelBox(t)
	w.h.Runner.CatalogServes("", "claude-code")
	records, _ := json.Marshal(map[string]any{"opencode": clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode")),
		"claude-code": clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))})
	w.write(filepath.Join("etc", "abox", "instance.json"), `{"schema": "abox/instance@1", "schema_version": 1, "extensions": `+string(records)+"}\n")
	w.write(filepath.Join("home", "tester", ".abox", "config.json"), `{"schema_version": 4, "admin_user": "tester", "harness": "opencode",
  "repos": [], "limits": {}, "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}, "claude-code": {}}}`+"\n")
	w.write(filepath.Join("etc", "abox", "config.json"), `{"schema_version": 4, "harness": "opencode",
  "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}, "claude-code": {}}}`+"\n")

	code, out, errOut := w.run("model", "show", "--all")
	claude, opencode := strings.Index(out, "Claude (claude-code)\n"), strings.Index(out, "\nOpenCode (opencode), for runs that name none\n")
	if code != 0 || claude != 0 || opencode < 0 || !strings.Contains(out[opencode:], "deepseek/deepseek-flash") ||
		!strings.Contains(out[:opencode], "This harness has no model, so it runs nothing.\nRun sudo abox model set --harness claude-code default <provider/model> to set one.") {
		t.Errorf("model show --all: %d\n%s%s", code, out, errOut)
	}
	if n := strings.Count(errOut, "nothing will start work"); n > 1 {
		t.Errorf("the box's warning said %d times: %s", n, errOut)
	}

	code, out, errOut = w.run("model", "show", "--all", "--json")
	var all struct {
		Harnesses []struct {
			ID      string `json:"harness_id"`
			Default bool   `json:"default"`
			Models  []struct {
				Ref string `json:"ref"`
			} `json:"models"`
		} `json:"harnesses"`
	}
	if err := json.Unmarshal([]byte(out), &all); code != 0 || err != nil || len(all.Harnesses) != 2 ||
		all.Harnesses[0].ID != "claude-code" || all.Harnesses[0].Default || len(all.Harnesses[0].Models) != 0 ||
		all.Harnesses[1].ID != "opencode" || !all.Harnesses[1].Default || len(all.Harnesses[1].Models) != 1 {
		t.Errorf("model show --all --json: %d %v\n%s%s", code, err, out, errOut)
	}

	if code, out, errOut := w.run("model", "show", "--all", "--harness", "claude"); code != 2 || !strings.Contains(errOut, "model show takes --all or --harness, not both") {
		t.Errorf("--all with --harness: %d %s%s", code, out, errOut)
	}
}
