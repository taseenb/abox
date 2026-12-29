package ops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// askHarness is the box's harness's ask operation: it answers status and body, and keeps what it was asked.
type askHarness struct {
	status int
	body   string
	asked  []ask.Request
}

func (f *askHarness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body) // read first: a caller still writing sees no reply
	if r.Method != http.MethodPost || r.URL.Path != "/ask" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var req ask.Request
	_ = json.Unmarshal(data, &req)
	f.asked = append(f.asked, req)
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.body)
}

const askQuestion = "how do I add a repository to zebrafinch?"

// askWorld: a box with the release's default harness installed, its socket served by f (the test build follows the
// link to its short folder), a deployed configuration whose provider's URL holds a credential, and sealed values.
func askWorld(t *testing.T, f *askHarness, models string) *credWorld {
	t.Helper()
	w := newCredWorld(t)
	h := clitest.ReleaseHarness(box.DefaultHarness())
	clitest.ActiveHarness(t, w.root, h, "abox-harness.service")
	deployed := `{"schema_version": 4, "repos": [{"slug": "acme/web", "setup": ["export T=` + fixtureToken + `"]}],
  "providers": {"acme": {"env": ["ACME_API_KEY"], "settings": {"baseURL": "https://u:` + fixtureValue + `@llm.acme.test/v1"}}},
  "extensions": {"` + h.ID + `": {"models": ` + models + `}}}` + "\n"
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(deployed), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"abox-provider-acme.cred": fixtureKey, "abox-secret-acme-web-PAY.cred": fixtureValue} {
		if err := os.MkdirAll(w.d.P.Credstore, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.d.P.Credstore, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	short := contracttest.ShortDir(t)
	contracttest.Serve(t, filepath.Join(short, h.ID+".sock"), f)
	folder := w.d.P.Root + ext.SvcFolder(ext.HarnessContract)
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(short, folder); err != nil {
		t.Fatal(err)
	}
	if m := apply.ActiveHarnessManifest(w.d.S.FS, w.d.P); m == nil || m.ID != h.ID {
		t.Fatalf("the box's harness: %v", m)
	}
	return w
}

const answered = `{"text":"Run **abox repos add OWNER/NAME**.","model":"acme/big","costUSD":0.0123,"unpriced":false}`

// The question reaches the box's harness with the abox agent's model and a context that holds no secret; the answer
// comes back; one audit line says the model and the cost, never the question or the answer.
func TestAboxAskAnswersThroughTheHarness(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 200, body: answered}
	w := askWorld(t, f, `{"default": "acme/big", "abox": "acme/small#low"}`)
	client := `{"version":"1.2.3","os":"darwin","arch":"arm64","boxes":["prod"],"box":"prod"}`
	a, line := w.askWhole(`{"question":"` + askQuestion + `","client":` + client + `}`)
	if !a.OK {
		t.Fatal(line)
	}
	if got := *a.Result.(*AskAnswer); !reflect.DeepEqual(got, AskAnswer{Answer: ask.Answer{Text: "Run **abox repos add OWNER/NAME**.", Model: "acme/big", CostUSD: 0.0123}}) {
		t.Errorf("%+v", got)
	}
	if len(f.asked) != 1 || f.asked[0].Question != askQuestion || f.asked[0].Model != "acme/small#low" {
		t.Fatalf("asked %+v", f.asked)
	}
	text := f.asked[0].Context
	for _, want := range []string{`<skill name="abox" file="SKILL.md">`, "<box>\n", "  acme/web\n", "the box asked: prod"} {
		if !strings.Contains(text, want) {
			t.Errorf("the context lacks %q", want)
		}
	}
	for _, v := range append(sweep(t), fixtureKey, fixtureValue, fixtureToken) {
		if strings.Contains(text, v) {
			t.Errorf("the context holds a fixture's secret value")
		}
	}
	entries := w.audit()
	if len(entries) != 1 {
		t.Fatalf("%d audit lines", len(entries))
	}
	e := entries[0]
	if e.Op != "abox.ask_stream" || e.Outcome != "ok" || e.Args["model"] != "acme/big" || e.Args["cost_usd"] != 0.0123 || e.Args["unpriced"] != false {
		t.Errorf("%+v", e)
	}
	trail, _ := os.ReadFile(AuditPath(w.d.P))
	for _, word := range []string{"zebrafinch", "repository", "OWNER/NAME"} {
		if strings.Contains(string(trail), word) {
			t.Errorf("the audit line holds the question's or the answer's %q: %s", word, trail)
		}
	}
	w.swept(line)
}

// The model given for one question wins; with no abox model, the default answers.
func TestAboxAskResolvesItsModel(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 200, body: answered}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	for _, c := range []struct{ args, want string }{
		{`{"question":"q"}`, "acme/big"},
		{`{"question":"q","model":"acme/other#high"}`, "acme/other#high"},
	} {
		if a, line := w.askWhole(c.args); !a.OK {
			t.Fatal(line)
		}
		if got := f.asked[len(f.asked)-1].Model; got != c.want {
			t.Errorf("%s: asked %s", c.args, got)
		}
	}
	// the web's next step comes with the refusal (the page reads hint, never the detail's words)
	none := askWorld(t, f, `{}`)
	if a, line := none.askWhole(`{"question":"q"}`); a.OK || a.Error.Kind != KindRefused || !strings.Contains(line, "sudo abox model set abox PROVIDER/MODEL") ||
		a.Error.Hint != "Choose a model for abox ask on the Models page in Settings." || !strings.Contains(line, `"hint":"Choose a model`) {
		t.Errorf("no model: %s", line)
	}
}

// From the web UI (no client): the context says the question was asked in the web UI, not on the box itself.
func TestAboxAskFromTheWebUI(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 200, body: answered}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	if a, line := w.askWhole(`{"question":"q"}`); !a.OK {
		t.Fatal(line)
	}
	text := f.asked[0].Context
	if !strings.Contains(text, "asked in this box's web UI") || strings.Contains(text, "sudo abox ask") {
		t.Errorf("the context's client block:\n%s", text[strings.Index(text, "<client>"):])
	}
}

// A refusal is the harness's plain line, refused, audited without the question; a bad request reaches no harness.
func TestAboxAskRefusals(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 422, body: `{"error":"the provider has no such model","kind":"model_unusable"}`}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	a, line := w.askWhole(`{"question":"` + askQuestion + `"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "the model acme/big cannot answer: the provider has no such model. Run sudo abox model set abox REF to choose another" {
		t.Fatalf("%s", line)
	}
	// a model given with the question (--model) is refused with the fix that fits: another one, or none
	if a, line := w.askWhole(`{"question":"q","model":"acme/typo"}`); a.OK ||
		a.Error.Detail != "the model acme/typo cannot answer: the provider has no such model. Pass another model with --model, or leave --model out to use the box's model" {
		t.Errorf("a model given: %s", line)
	}
	f.status, f.body = 404, ``
	if a, line := w.askWhole(`{"question":"q"}`); a.OK || a.Error.Detail != "this box's harness does not answer questions" {
		t.Errorf("an older harness: %s", line)
	}
	asked := len(f.asked)
	for _, args := range []string{`{"question":"  "}`, `{"question":"` + strings.Repeat("é", ask.QuestionMax+1) + `"}`,
		`{"question":"q","model":"not a ref"}`, `{"question":"q","client":{"box":"two words"}}`, `{"question":"q","extra":1}`} {
		if a, line := w.askWhole(args); a.OK || a.Error.Kind != KindBadRequest || strings.Contains(line, "é") {
			t.Errorf("%.60s: %s", args, line)
		}
	}
	if len(f.asked) != asked {
		t.Error("a bad request reached the harness")
	}
	trail, _ := os.ReadFile(AuditPath(w.d.P))
	if strings.Contains(string(trail), "zebrafinch") || !strings.Contains(string(trail), `"outcome":"refused"`) {
		t.Errorf("the audit trail: %s", trail)
	}
}

// The model's failure (the harness's kind `failed`) is failed, never refused: in the answer (502 to the web) and the audit.
func TestAboxAskAModelsFailureIsFailed(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 502, body: `{"error":"the model did not answer: API Error: 529 overloaded","kind":"failed"}`}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	a, line := w.askWhole(`{"question":"q"}`)
	if a.OK || a.Error.Kind != KindFailed || a.Error.Detail != "the model did not answer: API Error: 529 overloaded" {
		t.Fatalf("%s", line)
	}
	f.status, f.body = 422, `{"error":"the model's provider refused this box's sign-in or key: Invalid API key","kind":"rejected"}`
	if a, line := w.askWhole(`{"question":"q"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("signed out: %s", line)
	}
	var outcomes []string
	for _, e := range w.audit() {
		outcomes = append(outcomes, e.Outcome)
	}
	if strings.Join(outcomes, " ") != "failed refused" {
		t.Errorf("the audit's outcomes: %v", outcomes)
	}
}

// A box whose instance manifest is refused still answers (the release's catalog names its harness): the context says
// its extensions are unknown, never a panic.
func TestAboxAskWithARefusedInstance(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 200, body: answered}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	if err := os.WriteFile(w.d.P.Instance, []byte(`{"schema": "abox/instance@1", "unknown_key": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, line := w.askWhole(`{"question":"q"}`); !a.OK {
		t.Fatal(line)
	}
	if len(f.asked) != 1 || !strings.Contains(f.asked[0].Context, "extensions: unknown (the instance manifest cannot be read)\n") {
		t.Errorf("asked %d; the context's extensions line is missing", len(f.asked))
	}
}

// The operation masks the question again (the web's, an older client's): the harness never gets the key, the answer
// counts what was masked, and the audit line holds the count, never the value.
func TestAboxAskMasksAKeyInTheQuestion(t *testing.T) {
	t.Parallel()
	f := &askHarness{status: 200, body: answered}
	w := askWorld(t, f, `{"default": "acme/big"}`)
	key := "sk-" + "proj-" + strings.Repeat("Zy9", 16)
	a, line := w.askWhole(`{"question":"is ` + key + ` the right key?"}`)
	if !a.OK || a.Result.(*AskAnswer).Masked != 1 || strings.Contains(line, key) {
		t.Fatalf("%s", line)
	}
	if len(f.asked) != 1 || f.asked[0].Question != "is [masked] the right key?" || strings.Contains(f.asked[0].Context, key) {
		t.Errorf("asked %q", f.asked[0].Question)
	}
	entries := w.audit()
	trail, _ := os.ReadFile(AuditPath(w.d.P))
	if len(entries) != 1 || entries[0].Args["masked"] != float64(1) || strings.Contains(string(trail), key) {
		t.Errorf("the audit line: %s", trail)
	}
	if a, line := w.askWhole(`{"question":"no key here"}`); !a.OK || a.Result.(*AskAnswer).Masked != 0 || strings.Contains(line, `"masked"`) {
		t.Errorf("nothing masked: %s", line)
	}
}

// No harness is a state: a box whose configuration names none (only github) refuses the question as a box
// with no harness, and dials no socket (the default harness's would not be there).
func TestAboxAskOnABoxWithNoHarness(t *testing.T) {
	w := newCredWorld(t)
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(`{"schema_version": 4, "extensions": {"github": {}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := askDial
	askDial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("abox ask dialled a harness's socket on a box with no harness")
		return nil, errors.New("no harness")
	}
	t.Cleanup(func() { askDial = prev })
	a, line := w.askWhole(`{"question":"q","model":"acme/big"}`)
	if a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "This box has no harness to answer the question. Run sudo abox ext add ") {
		t.Errorf("%s", line)
	}
}
