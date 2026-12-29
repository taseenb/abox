package askcmd_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/askcmd"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// harness is the box's harness: its ask answers status and body; its ask_stream (revision 2) the same status and body
// when not 200, else body's text as delta events of a few bytes each, then the answer; with noStream it answers 404
// (a harness without it). It keeps what it was asked, and the paths.
type harness struct {
	status   int
	body     string
	noStream bool
	asked    []ask.Request
	paths    []string
}

func (f *harness) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	f.paths = append(f.paths, r.URL.Path)
	if r.URL.Path == "/ask/stream" && f.noStream {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var req ask.Request
	_ = json.Unmarshal(data, &req)
	f.asked = append(f.asked, req)
	if r.URL.Path != "/ask/stream" || f.status != http.StatusOK {
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.body)
		return
	}
	var a ask.Answer
	_ = json.Unmarshal([]byte(f.body), &a)
	w.Header().Set("Content-Type", "text/event-stream")
	for rest := a.Text; rest != ""; {
		n := min(7, len(rest))
		piece, _ := json.Marshal(map[string]string{"text": rest[:n]})
		_, _ = io.WriteString(w, "event: delta\ndata: "+string(piece)+"\n\n")
		rest = rest[n:]
	}
	end, _ := json.Marshal(map[string]any{"model": a.Model, "costUSD": a.CostUSD, "unpriced": a.Unpriced})
	_, _ = io.WriteString(w, "event: answer\ndata: "+string(end)+"\n\n")
}

// The canned answer: a heading, a list, inline code and a fenced block, for the terminal's renderer.
const answerText = "## Add a repository\n\nRun `abox repos add OWNER/NAME`, then:\n\n- **sync** the configuration\n" +
	"- check it with `abox config validate`\n\n```sh\nabox repos add acme/web\nabox config sync\n```\n"

func answerBody(unpriced bool) string {
	data, _ := json.Marshal(ask.Answer{Text: answerText, Model: "acme/big", CostUSD: 0.0123, Unpriced: unpriced})
	return string(data)
}

type world struct {
	t    *testing.T
	h    *clitest.Harness
	f    *harness
	root string
}

// newWorld: a box whose harness (the release's default) serves f on its socket (the test build follows the link to
// its short folder), with the abox agent's model set.
func newWorld(t *testing.T, f *harness) *world {
	t.Helper()
	return newWorldWith(t, f, nil)
}

// newWorldWith: newWorld with vars (given the box's root) added to the environment.
func newWorldWith(t *testing.T, f *harness, vars func(root string) map[string]string) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	h := clitest.ReleaseHarness(box.DefaultHarness())
	clitest.ActiveHarness(t, root, h, "abox-harness.service")
	config := `{"schema_version": 4, "extensions": {"` + h.ID + `": {"models": {"default": "acme/big"}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	short := contracttest.ShortDir(t)
	contracttest.Serve(t, filepath.Join(short, h.ID+".sock"), f)
	folder := root + ext.SvcFolder(ext.HarnessContract)
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(short, folder); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}
	if vars != nil {
		for k, v := range vars(root) {
			env[k] = v
		}
	}
	ch := clitest.New(env)
	ch.Runner.On("systemctl").Exits(1)
	ch.Runner.On("id").Prints("tester\n")
	return &world{t: t, h: ch, f: f, root: root}
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	reg := cli.NewRegistry()
	askcmd.Register(reg, nil, nil)
	w.h.Out.Reset()
	w.h.Err.Reset()
	code := w.h.Run(reg, args...)
	return code, w.h.Out.String(), w.h.Err.String()
}

// The whole path on the box: the words joined into the question, the box's harness asked, the answer streamed (its text
// as it comes without a terminal), then the model and the cost.
func TestAskOnTheBoxPrintsTheAnswer(t *testing.T) {
	w := newWorld(t, &harness{status: 200, body: answerBody(false)})
	code, out, errOut := w.run("ask", "how", "do", "I", "add", "a", "repository?")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	clitest.Golden(t, "answer-text.txt", out)
	if !strings.HasPrefix(out, answerText) || strings.Join(w.f.paths, " ") != "/ask/stream" {
		t.Errorf("the text as it came: %q; asked %q", out, w.f.paths)
	}
	if len(w.f.asked) != 1 || w.f.asked[0].Question != "how do I add a repository?" || w.f.asked[0].Model != "acme/big" ||
		!strings.Contains(w.f.asked[0].Context, "the question was asked on the box itself") ||
		strings.Contains(w.f.asked[0].Context, `<skill name="abox-extension-developer"`) {
		t.Errorf("asked %+v", w.f.asked)
	}
	w.f.body = answerBody(true)
	if code, out, _ := w.run("ask", "--ext", "--model", "acme/other#low", "q"); code != 0 || !strings.HasSuffix(out, "\nmodel acme/big · unpriced\n") {
		t.Errorf("unpriced: %d %q", code, out)
	}
	if last := w.f.asked[len(w.f.asked)-1]; last.Model != "acme/other#low" || !strings.Contains(last.Context, `<skill name="abox-extension-developer"`) {
		t.Errorf("--ext --model: %+v", last.Model)
	}
}

// On a terminal each Markdown block is drawn once the next begins: the drawing is the whole answer's.
func TestAskOnATerminalDrawsTheBlocks(t *testing.T) {
	w := newWorld(t, &harness{status: 200, body: answerBody(false)})
	w.h.Env.OutTTY = true
	code, out, errOut := w.run("ask", "how?")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	clitest.Golden(t, "answer-terminal.txt", out)
	// a box's harness without the stream (revision 1, or a 404): the whole answer, drawn the same
	w.f.noStream = true
	if code, again, _ := w.run("ask", "how?"); code != 0 || again != out || strings.Join(w.f.paths, " ") != "/ask/stream /ask/stream /ask" {
		t.Errorf("without the stream: exit %d %q; asked %q", code, again, w.f.paths)
	}
}

// --json is the operation's answer.
func TestAskJSONIsTheAnswer(t *testing.T) {
	w := newWorld(t, &harness{status: 200, body: answerBody(false)})
	code, out, errOut := w.run("ask", "--json", "q")
	var got ask.Answer
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &got) != nil || got != (ask.Answer{Text: strings.TrimSpace(answerText), Model: "acme/big", CostUSD: 0.0123}) {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if !strings.Contains(out, `"costUSD":0.0123`) || !strings.Contains(out, `"unpriced":false`) {
		t.Errorf("%s", out)
	}
}

// A refusal is one ✗ line, the plain error and the next command, exit 1; nothing else.
func TestAskRefusedIsOneLine(t *testing.T) {
	w := newWorld(t, &harness{status: 422, body: `{"error":"no such model","kind":"model_unusable"}`})
	code, out, errOut := w.run("ask", "q")
	if code != 1 || out != "✗ the model acme/big cannot answer: no such model. Run sudo abox model set abox REF to choose another\n" || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if code, _, errOut := w.run("ask", "--json", "q"); code != 1 || !strings.Contains(errOut, "abox: the model acme/big cannot answer") {
		t.Errorf("--json: exit %d %q", code, errOut)
	}
}

// No question: on a terminal it is asked in a form; without one, the usage error. A bad --model is a usage error.
func TestAskWithoutAQuestion(t *testing.T) {
	w := newWorld(t, &harness{status: 200, body: answerBody(false)})
	if code, _, errOut := w.run("ask"); code != 2 || !strings.Contains(errOut, `ask takes a question. For example, abox ask "how do I add a repository?"`) {
		t.Errorf("no terminal: %d %q", code, errOut)
	}
	if code, _, errOut := w.run("ask", "--model", "nope", "q"); code != 2 || !strings.Contains(errOut, "--model takes a model reference") {
		t.Errorf("a bad model: %d %q", code, errOut)
	}
	if code, _, errOut := w.run("ask", strings.Repeat("é", ask.QuestionMax+1)); code != 2 || !strings.Contains(errOut, "longer than 4000 characters") {
		t.Errorf("too long: %d %q", code, errOut)
	}
	if len(w.f.asked) != 0 {
		t.Fatalf("a usage error reached the harness: %+v", w.f.asked)
	}
	// a bad --model is refused before the form asks for a question it would refuse anyway
	w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.In, w.h.Env.TermErr = true, true, strings.NewReader("lost?\r"), &w.h.Err
	if code, _, errOut := w.run("ask", "--model", "nope"); code != 2 || strings.Contains(errOut, "Ask abox") {
		t.Errorf("a bad model on a terminal: %d %q", code, errOut)
	}
	w.h.Env.In = strings.NewReader("why?\r")
	if code, out, errOut := w.run("ask"); code != 0 || !strings.Contains(errOut, "Ask abox") || !strings.Contains(out, "model acme/big · $0.0123") {
		t.Fatalf("on a terminal: %d %q %q", code, out, errOut)
	}
	if len(w.f.asked) != 1 || w.f.asked[0].Question != "why?" {
		t.Errorf("asked %+v", w.f.asked)
	}
}

// A pasted key never leaves this machine: the question is masked before it is sent, and the answer says so.
func TestAskMasksAKeyBeforeItIsSent(t *testing.T) {
	w := newWorld(t, &harness{status: 200, body: answerBody(false)})
	key := "sk-" + "ant-api03-" + strings.Repeat("Ab3_x-", 16)
	code, out, errOut := w.run("ask", "why", "does", key, "fail?")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if len(w.f.asked) != 1 || w.f.asked[0].Question != "why does [masked] fail?" || strings.Contains(w.f.asked[0].Context, key) {
		t.Errorf("asked %q", w.f.asked[0].Question)
	}
	if !strings.HasSuffix(out, "\nmodel acme/big · $0.0123\n1 value that looked like a key was masked before it was sent.\n") {
		t.Errorf("the footer: %q", out)
	}
	code, out, _ = w.run("ask", "--json", key, "and", "ghp"+"_"+strings.Repeat("aB3d", 9))
	var got struct{ Masked int }
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got.Masked != 2 || strings.Contains(out, key) {
		t.Errorf("--json: %d %q", code, out)
	}
	w.f.body = answerBody(false)
	if _, out, _ = w.run("ask", key, key); !strings.HasSuffix(out, "\n2 values that looked like keys were masked before they were sent.\n") {
		t.Errorf("two: %q", out)
	}
}
