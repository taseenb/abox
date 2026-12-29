package apply

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

func homeRender(id string, home map[string]string) harnessRendered {
	return harnessRendered{ID: id, R: HarnessRender{Home: home}}
}

// A home file two renders place is merged in order: objects key by key (the default's keys first, then the other's
// new ones), any other value the default's; each render then holds the merged text. A file one render places, a text
// that is not a JSON object and a failed render's file are left as they were.
func TestASharedHomeFileIsMerged(t *testing.T) {
	const shared = ".hindsight/coding-agent.json"
	h := homeRender("opencode", map[string]string{
		shared:       `{"apiUrl": "http://127.0.0.1:1", "optInPaths": ["/w/a"], "harnesses": {"opencode": {"disabled": false}}}`,
		"only.json":  `{"b": 1, "a": 2}`,
		"plain.txt":  "plain\n",
		"failed.txt": "{}",
	})
	h.Others = []harnessRendered{
		homeRender("claude-code", map[string]string{
			shared:      `{"apiUrl": "http://127.0.0.1:2", "optInPaths": ["/w/b"], "codebaseSurvey": false, "harnesses": {"claude-code": {"disabled": false}}}`,
			"plain.txt": "other\n",
		}),
		{ID: "third", R: HarnessRender{Home: map[string]string{"failed.txt": `{"x": 1}`}}, Err: errors.New("failed")},
	}
	h.mergeShared()
	want := `{
  "apiUrl": "http://127.0.0.1:1",
  "optInPaths": [
    "/w/a"
  ],
  "harnesses": {
    "opencode": {
      "disabled": false
    },
    "claude-code": {
      "disabled": false
    }
  },
  "codebaseSurvey": false
}
`
	if got := h.R.Home[shared]; got != want {
		t.Errorf("the default's merged file:\n%s", got)
	}
	if got := h.Others[0].R.Home[shared]; got != want {
		t.Errorf("the other's merged file:\n%s", got)
	}
	if h.R.Home["only.json"] != `{"b": 1, "a": 2}` || h.R.Home["plain.txt"] != "plain\n" || h.Others[0].R.Home["plain.txt"] != "other\n" ||
		h.R.Home["failed.txt"] != "{}" || h.Others[1].R.Home["failed.txt"] != `{"x": 1}` {
		t.Errorf("a file not merged changed: %+v %+v", h.R.Home, h.Others)
	}
}

// Memory's one coding-agent.json holds every harness's entry: both harnesses rendered with Memory configured write
// the same file with both entries, and the write leaves neither drifting.
func TestMemorysFileHoldsEveryHarnesssEntry(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	writeFile(t, w.b.P.ConfigDeployed, `{"schema_version": 4, "harness": "opencode", "extensions": {"opencode": {}, "claude-code": {}, "hindsight": {}}}`+"\n")
	if err := os.MkdirAll(w.b.Agents().Home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	data, err := os.ReadFile(filepath.Join(w.b.Agents().Home, ".hindsight", "coding-agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Harnesses map[string]struct{ Disabled bool } `json:"harnesses"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if _, ok := doc.Harnesses["opencode"]; !ok {
		t.Errorf("no opencode entry:\n%s", data)
	}
	if _, ok := doc.Harnesses["claude-code"]; !ok {
		t.Errorf("no claude-code entry:\n%s", data)
	}
	if drift, err := w.b.HarnessDrift(); err != nil || len(drift) > 0 {
		t.Errorf("the drift after the write: %v %v", drift, err)
	}
	def, others := w.b.harnessPlans(w.b.P.ConfigDeployed)
	if def.State != HarnessUnchanged || len(others) != 1 || others[0].State != HarnessUnchanged {
		t.Errorf("the plan after the write: %+v %+v", def, others)
	}
	if strings.Count(string(data), `"disabled"`) != 2 {
		t.Errorf("the entries:\n%s", data)
	}
}
