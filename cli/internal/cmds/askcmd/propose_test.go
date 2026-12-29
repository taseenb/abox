package askcmd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/askcmd"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The skill an answer proposes, and an answer that proposes the default harness, then the skill.
const skillText = "---\nname: deploy-notes\ndescription: The deploy checklist.\n---\n\n# Deploy notes\n\n- run the tests\n"

const proposingText = "Make Claude the default, then keep the checklist.\n\n```sh\n$ sudo abox harness default claude-code\n```\n\n" +
	"```markdown\n" + skillText + "```\n"

func proposingBody() string {
	data, _ := json.Marshal(ask.Answer{Text: proposingText, Model: "acme/big", CostUSD: 0.01})
	return string(data)
}

// proposeWorld: newWorld's box (on OpenCode) whose admin, tester, holds both harnesses with a model each, the
// release's harness trees in place and the agents' home its skills store needs; its harness answers proposingText.
func proposeWorld(t *testing.T) *world {
	t.Helper()
	w := newWorldWith(t, &harness{status: 200, body: proposingBody()}, func(root string) map[string]string {
		return map[string]string{"ABOX_ADMIN_USER": "tester", "SUDO_USER": "tester", "USER": "tester",
			"HOME": filepath.Join(root, "home", "tester")}
	})
	home := filepath.Join(w.root, "home", "tester")
	clitest.WithHarness(t, w.root, "opencode")
	clitest.WithHarness(t, w.root, "claude-code")
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	w.h.Runner.On("getent").Exits(2)
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{box.AgentAccountOf(p, w.h.Env.Getenv, nil).Home, filepath.Join(home, ".abox")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	admin := `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {}, "harness": "opencode", "extensions": ` +
		`{"claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5"}}, "opencode": {"models": {"default": "acme/big"}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"), []byte(admin), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

// term: the next runs on a terminal (standard input and error a terminal's), the questions answered in turn.
func (w *world) term(answers ...string) {
	w.h.Env.InTTY, w.h.Env.ErrTTY, w.h.Env.TermErr = true, true, &w.h.Err
	w.h.Prompt.Answers, w.h.Prompt.Questions = answers, nil
}

// after: what the command printed after the answer's model line.
func after(t *testing.T, out string) string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "model acme/big · $0.0100\n")
	if !ok {
		t.Fatalf("no model line: %q", out)
	}
	return rest
}

// adminFile: the admin's config.json.
func (w *world) adminFile() string {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.root, "home", "tester", ".abox", "config.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

// skillsHeld: the box's skills, name=source.
func (w *world) skillsHeld() string {
	w.t.Helper()
	res, err := opverb.Do(context.Background(), w.h.Env, "skills.state", ops.SkillsStateArgs{})
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, r := range res.(*ops.SkillsState).Skills {
		out = append(out, r.Name+"="+r.Source)
	}
	return strings.Join(out, " ")
}

// audited: the audit's lines, op/via/step each.
func (w *world) audited() []string {
	w.t.Helper()
	data, _ := os.ReadFile(filepath.Join(w.root, "var", "log", "abox", "admin.jsonl"))
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry struct {
			Op, Via string
			Args    map[string]any
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Op != "" && entry.Op != "abox.ask_stream" {
			step, _ := entry.Args["step"].(string)
			out = append(out, entry.Op+"/"+entry.Via+"/"+step)
		}
	}
	return out
}

// Without a terminal the answer's proposals are commands to run by hand: nothing asked, nothing changed.
func TestAskWithoutATerminalListsTheProposedCommands(t *testing.T) {
	w := proposeWorld(t)
	before := w.adminFile()
	code, out, errOut := w.run("ask", "make claude the default and keep a deploy checklist")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if got := after(t, out); got != "\nThe answer proposes these commands. Run one yourself to apply it:\n"+
		"  sudo abox harness default claude-code\n"+
		"  save the block as deploy-notes/SKILL.md, then run sudo abox skills add deploy-notes\n" {
		t.Errorf("%q", got)
	}
	if len(w.h.Prompt.Questions) != 0 || w.adminFile() != before || w.skillsHeld() != "" || len(w.audited()) != 0 {
		t.Errorf("asked %q; changed: %s %q %q", w.h.Prompt.Questions, w.adminFile(), w.skillsHeld(), w.audited())
	}
}

// --json is the answer with its proposals, nothing asked.
func TestAskJSONHoldsTheProposals(t *testing.T) {
	w := proposeWorld(t)
	w.term()
	w.h.Env.JSON = false
	code, out, errOut := w.run("ask", "--json", "q")
	var got ops.AskAnswer
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || len(got.Proposals) != 2 {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if p := got.Proposals[0]; p.Op != "harness.default" || string(p.Args) != `{"id":"claude-code"}` || got.Proposals[1].Op != "skills.write" {
		t.Errorf("%+v", got.Proposals)
	}
	if len(w.h.Prompt.Questions) != 0 {
		t.Errorf("asked %q", w.h.Prompt.Questions)
	}
}

// On a terminal the proposals are listed and the admin chooses; a chosen skill is planned (its whole text shown),
// then saved only after a yes, audited via "ask".
func TestAskAppliesAChosenSkillAfterItsPlanAndAYes(t *testing.T) {
	w := proposeWorld(t)
	w.term("2", "y")
	code, out, errOut := w.run("ask", "q")
	if code != 0 {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	want := "\nThe answer proposes 2 changes. Each is applied only after you read its plan and say yes.\n" +
		"1. Make claude-code the harness of runs that name none\n" +
		"  sudo abox harness default claude-code\n" +
		"2. Save the skill deploy-notes (SKILL.md, 8 lines)\n" +
		"  sudo abox skills add deploy-notes\n" +
		"\n2. sudo abox skills add deploy-notes\n" +
		"The skill deploy-notes is new. Its files:\n" +
		"SKILL.md\n" +
		"  ---\n  name: deploy-notes\n  description: The deploy checklist.\n  ---\n\n  # Deploy notes\n\n  - run the tests\n" +
		"✓ Saved the skill deploy-notes (0.0 s)\n"
	if got := after(t, out); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if q := w.h.Prompt.Questions; !slices.Equal(q, []string{"Apply which? Enter their numbers, or nothing for none: ", "Apply this change? [y/N] "}) {
		t.Errorf("asked %q", q)
	}
	if got := w.skillsHeld(); got != "deploy-notes=abox ask" {
		t.Errorf("held %q", got)
	}
	if got := w.audited(); !slices.Equal(got, []string{"skills.write/ask/plan", "skills.write/ask/apply"}) {
		t.Errorf("audited %q", got)
	}
	// the same skill again: its plan is the diff against the one the box holds (none: the same text)
	w.f.body = strings.Replace(proposingBody(), "run the tests", "run the tests twice", 1)
	w.term("2", "y")
	code, out, errOut = w.run("ask", "q")
	if code != 0 || !strings.Contains(out, "The skill deploy-notes replaces the one the box holds. The change:\n") ||
		!strings.Contains(out, "\n  -- run the tests\n  +- run the tests twice\n") {
		t.Errorf("replace: exit %d: %q %q", code, out, errOut)
	}
}

// A chosen change declined (the default) changes nothing; no choice, or a word that is not one, asks nothing more.
func TestAskChangesNothingWithoutAYes(t *testing.T) {
	w := proposeWorld(t)
	before := w.adminFile()
	w.term("1", "")
	code, out, errOut := w.run("ask", "q")
	if code != 0 || !strings.Contains(after(t, out), "\n1. sudo abox harness default claude-code\n") || !strings.HasSuffix(out, "nothing was changed\n") {
		t.Fatalf("declined: exit %d: %q %q", code, out, errOut)
	}
	if w.adminFile() != before || !slices.Equal(w.audited(), []string{"harness.default/ask/plan"}) {
		t.Errorf("changed: %s %q", w.adminFile(), w.audited())
	}
	for _, typed := range []string{"", "  ", "3", "one", "1 1 7"} {
		w.term(typed)
		code, out, _ := w.run("ask", "q")
		said := "nothing was changed\n"
		if strings.TrimSpace(typed) != "" {
			said = "Enter numbers from 1 to 2, so nothing was changed\n"
		}
		if code != 0 || !strings.HasSuffix(out, said) || len(w.h.Prompt.Questions) != 1 {
			t.Errorf("%q: exit %d: %q; asked %q", typed, code, out, w.h.Prompt.Questions)
		}
	}
	if w.adminFile() != before {
		t.Errorf("changed: %s", w.adminFile())
	}
}

// Ctrl-C at the choice changes nothing and exits 130.
func TestAskCtrlCAtTheChoiceExits130(t *testing.T) {
	w := proposeWorld(t)
	before := w.adminFile()
	w.term()
	w.h.Prompt.Fail = sys.ErrInterrupted
	code, _, errOut := w.run("ask", "q")
	if code != 130 || !strings.Contains(errOut, "nothing was changed") || w.adminFile() != before || w.skillsHeld() != "" {
		t.Errorf("exit %d: %q", code, errOut)
	}
}

// clientWorld: a client whose box lab (prod is its default) answers abox.ask_stream with proposingText's answer, and its proposals' plans
// and applies (`admin op --ask NAME`) as respond says; pulled counts the pulls of the box's config.json.
func clientWorld(t *testing.T, respond func(name string, args map[string]any) string) (h *clitest.Harness, reg *cli.Registry, pulled *int) {
	t.Helper()
	return clientWorldOf(t, proposingText, respond)
}

// clientWorldOf: clientWorld whose box answers text.
func clientWorldOf(t *testing.T, text string, respond func(name string, args map[string]any) string) (h *clitest.Harness, reg *cli.Registry, pulled *int) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abq")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg, home := t.TempDir(), t.TempDir()
	h = clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": home, "USER": "t"})
	boxes, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := boxes.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := boxes.Add(remote.Box{Name: "lab", Dest: "admin@lab.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := boxes.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	answer := ops.AskAnswer{Answer: ask.Answer{Text: text, Model: "acme/big", CostUSD: 0.01}, Proposals: ops.Proposals(text, "lab")}
	event, _ := json.Marshal(map[string]any{"id": "", "event": ops.AskEvent{Answer: &answer}})
	h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(c.Describe(), "admin op abox.ask_stream")
	}).
		Prints(string(event) + "\n" + `{"id":"","ok":true,"result":{"end":"done"}}` + "\n")
	h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(c.Describe(), "admin op --ask ") && !strings.Contains(c.Describe(), "--abox-sudo-listing--")
	}).Responds(func(c sys.Cmd) sys.Result {
		d := c.Describe()
		name := d[strings.LastIndex(d, "--ask ")+len("--ask "):]
		name, _, _ = strings.Cut(name, " ")
		var args map[string]any
		data, _ := io.ReadAll(c.Stdin)
		_ = json.Unmarshal(data, &args)
		return sys.Result{Stdout: []byte(respond(name, args) + "\n")}
	})
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })
	reg = cli.NewRegistry()
	pulled = new(int)
	askcmd.Register(reg, rc, func(context.Context, *cli.Env, *remote.Client, remote.Box) { *pulled++ })
	return h, reg, pulled
}

// From a client the proposals' plans and applies are the box's operations through admin op --ask, the plan drawn here;
// a configuration change pulls the client's copy of config.json after it, a skill does not.
func TestAskFromAClientAppliesThroughAdminOp(t *testing.T) {
	var asked []string
	h, reg, pulled := clientWorld(t, func(name string, args map[string]any) string {
		step, _ := args["step"].(string)
		digest, _ := args["digest"].(string)
		asked = append(asked, name+"/"+step+"/"+digest)
		switch {
		case name == "harness.default" && step == "plan":
			return `{"id":"","ok":true,"result":{"plan":{"valid":true,"state":"changed","problems":[],"diff":["+  \"harness\": \"claude-code\","]},"digest":"d1"}}`
		case name == "harness.default":
			return `{"id":"","ok":true,"result":{"applied":true,"restarted":["abox-agentd.service"]}}`
		case name == "skills.write" && step == "plan":
			return `{"id":"","ok":true,"result":{"digest":"d2","skills":[{"name":"deploy-notes","action":"add","files":[{"path":"SKILL.md","text":"---\nname: deploy-notes\n","bytes":24}]}]}}`
		}
		return `{"id":"","ok":true,"result":{"put":["deploy-notes"],"removed":[]}}`
	})
	h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
	h.Prompt.Answers = []string{"2,1", "y", "y"}
	code := h.Run(reg, "-b", "lab", "ask", "q")
	out := h.Out.String()
	if code != 0 {
		t.Fatalf("exit %d: %q %q", code, out, h.Err.String())
	}
	if !slices.Equal(asked, []string{"harness.default/plan/", "harness.default/apply/d1", "skills.write/plan/", "skills.write/apply/d2"}) {
		t.Errorf("asked %q", asked)
	}
	for _, want := range []string{"1. Make claude-code the harness of runs that name none\n  abox -b lab harness default claude-code\n", "\n1. abox -b lab harness default claude-code\n",
		"differences to deploy:\n    +  \"harness\": \"claude-code\",\n", "✓ Applied · agentd restarted", "  abox -b lab skills add deploy-notes\n",
		"The skill deploy-notes is new. Its files:\nSKILL.md\n  ---\n  name: deploy-notes\n", "✓ Saved the skill deploy-notes"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if *pulled != 1 {
		t.Errorf("pulled %d times", *pulled)
	}
	// a box's refusal is its words, and nothing after it is applied
	h, reg, _ = clientWorld(t, func(name string, args map[string]any) string {
		return `{"id":"","ok":false,"error":{"kind":"refused","detail":"claude-code is not installed. Run sudo abox ext add claude-code"}}`
	})
	h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
	h.Prompt.Answers = []string{"1 2", "y", "y"}
	if code := h.Run(reg, "-b", "lab", "ask", "q"); code != 1 || !strings.Contains(h.Err.String(), "claude-code is not installed") ||
		len(h.Prompt.Questions) != 1 {
		t.Errorf("refused: exit %d: %q %q; asked %q", code, h.Out.String(), h.Err.String(), h.Prompt.Questions)
	}
}

// An extension whose consent is root-equivalent is never added from an answer, even when the box plans it: its consent
// is drawn, abox names the ext add to run instead, and nothing more is asked or applied.
func TestAskFromAClientAddsNoRootEquivalentExtension(t *testing.T) {
	var asked []string
	h, reg, _ := clientWorldOf(t, "Add the tools:\n\n```sh\nabox ext add acme-tools\n```\n", func(name string, args map[string]any) string {
		step, _ := args["step"].(string)
		asked = append(asked, name+"/"+step)
		return `{"id":"","ok":true,"result":{"plan":{"valid":true,"state":"changed","problems":[],"diff":["+    \"acme-tools\": {},"]},` +
			`"digest":"d1","consent":{"ok":true,"id":"acme-tools","version":"1.0.0","name":"Acme tools","digest":"sha256:t","files":2,` +
			`"bytes":10,"risk":{"level":"root-equivalent","reasons":[{"level":"root-equivalent","text":"Docker engine access"}]}}}}`
	})
	h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
	h.Prompt.Answers = []string{"1", "y"}
	code := h.Run(reg, "-b", "lab", "ask", "q")
	if code != 1 || !strings.Contains(h.Err.String(), "abox ask does not add this extension. Run abox -b lab ext add acme-tools yourself") ||
		!strings.Contains(h.Out.String(), "Outside extension acme-tools 1.0.0: Acme tools\n") {
		t.Errorf("exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	if !slices.Equal(asked, []string{"ext.add/plan"}) || len(h.Prompt.Questions) != 1 {
		t.Errorf("asked the box %q, the admin %q", asked, h.Prompt.Questions)
	}
}

// The plan's warnings (a model its harness's catalog lacks) are said before the question.
func TestAskSaysThePlansWarnings(t *testing.T) {
	const warning = "model claude-nope was not found for provider anthropic. It is set anyway; set another with abox model set --harness claude-code default PROVIDER/MODEL"
	h, reg, _ := clientWorldOf(t, "Add Claude:\n\n```sh\nabox ext add claude-code --model anthropic/claude-nope\n```\n", func(name string, args map[string]any) string {
		return `{"id":"","ok":true,"result":{"plan":{"valid":true,"state":"changed","problems":[],"diff":["+    \"claude-code\": {},"]},` +
			`"digest":"d1","warnings":["` + warning + `"]}}`
	})
	h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
	h.Prompt.Answers = []string{"1", "n"}
	h.Run(reg, "-b", "lab", "ask", "q")
	if !strings.Contains(h.Err.String(), "abox: warning: "+warning) || len(h.Prompt.Questions) != 2 {
		t.Errorf("questions %q: %q %q", h.Prompt.Questions, h.Out.String(), h.Err.String())
	}
}

// A plan that changes nothing says so and asks nothing: a configuration's (the harness in place) and a skill's (the one
// the box holds); no apply is sent.
func TestAskSaysAPlanThatChangesNothingAndDoesNotAsk(t *testing.T) {
	for _, c := range []struct{ choice, plan string }{
		{"1", `{"plan":{"valid":true,"state":"identical","problems":[],"units":[],"extensions":[]},"digest":"d1","unchanged":true}`},
		{"2", `{"digest":"d2","skills":[{"name":"deploy-notes","action":"replace","files":[]}],"unchanged":true}`},
	} {
		var steps []string
		h, reg, _ := clientWorld(t, func(name string, args map[string]any) string {
			steps = append(steps, name+" "+fmt.Sprint(args["step"]))
			return `{"id":"","ok":true,"result":` + c.plan + `}`
		})
		h.Env.InTTY, h.Env.ErrTTY, h.Env.TermErr = true, true, &h.Err
		h.Prompt.Answers = []string{c.choice}
		if code := h.Run(reg, "-b", "lab", "ask", "q"); code != 0 {
			t.Fatalf("choice %s: exit %d: %q", c.choice, code, h.Err.String())
		}
		if !strings.Contains(h.Out.String(), "Nothing to change: the box already has this.") || len(h.Prompt.Questions) != 1 ||
			len(steps) != 1 || !strings.HasSuffix(steps[0], " plan") {
			t.Errorf("choice %s: questions %q, steps %q: %q", c.choice, h.Prompt.Questions, steps, h.Out.String())
		}
	}
}
