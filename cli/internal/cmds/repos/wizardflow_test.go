package repos_test

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testkey"
)

const wizardPlain = "staging-wizard"

var wizardSecret = testkey.Of("stripe", "wizardDummy0123456789")

// The values go only on the ssh command's stdin, never an argument or printed; one question to apply follows the plan.
func TestTheWizardFromAClient(t *testing.T) {
	h, reg := clientWorld(t)
	wizardFromAClient(t, h, reg)
}

func clientWorld(t *testing.T) (*clitest.Harness, *cli.Registry) {
	short, err := os.MkdirTemp("/tmp", "abw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "lab", Dest: "admin@lab.example.com"}, nil); err != nil { // not the default
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	repos.Register(reg, rc)
	h.Runner.OnCmd(ssh("repos candidates")).Prints(`{"repos":[{"slug":"acme/web","default_branch":"main","private":true,"managed":false}],"truncated":false}`)
	h.Runner.OnCmd(ssh("repos inspect")).Prints(`{"slug":"acme/web","default_branch":"main","visibility":"private",` +
		`"proposal":{"stacks":["node"],"setup":["npm ci"],"test":["npm test"],"needs":[],"pins":false}}`)
	h.Runner.OnCmd(ssh("repos add")).Prints(boxSaid)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })
	h.Env.InTTY, h.Env.ErrTTY = true, true
	return h, reg
}

// boxSaid: a line the box's own `repos add` prints, which the client keeps in its details.
const boxSaid = "✓ The repo host sees acme/web · default branch main, private\n"

func ssh(words string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Describe(), words) }
}

func wizardFromAClient(t *testing.T, h *clitest.Harness, reg *cli.Registry) {
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_MODE="+wizardPlain+"\nSTRIPE_SECRET_KEY="+wizardSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// APP_MODE is unknown to abox: suggested skip, plain only when chosen
	asks := scriptAsks(t, asked{title: "Which repository?", pick: "acme/web"},
		asked{title: "acme/web", answer: map[string]any{"Values": "from an env file"}},
		asked{title: "Values of acme/web", answer: map[string]any{"Env file (on this machine)": file}},
		asked{title: "Values from " + file, answer: map[string]any{"APP_MODE": "plain"}},
		asked{title: "Add acme/web", answer: map[string]any{"Apply the plan": true}})
	if code := h.Run(reg, "-b", "prod", "repos", "add"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if f := asks.fields["acme/web"]; len(f) != 4 || *f[0].TextInput != "main" || *f[1].TextInput != "npm ci" || *f[2].TextInput != "npm test" {
		t.Errorf("the repository's form: %+v", f)
	}
	var order []string
	var put *systest.FakeCall
	for _, c := range h.Runner.Recorded() {
		line := c.Cmd.Describe()
		for _, step := range []string{"repos candidates", "repos inspect acme/web", "repos add acme/web", "secret put --adding acme/web", "config sync"} {
			if c.Cmd.Name == "ssh" && strings.Contains(line, step) {
				order = append(order, step)
				if step == "secret put --adding acme/web" {
					put = &c
				}
			}
		}
		if strings.Contains(line, wizardSecret) || strings.Contains(line, wizardPlain) {
			t.Errorf("a value is in a command line: %s", line)
		}
		if strings.Contains(line, "config sync") && !strings.Contains(line, "config sync --yes") {
			t.Errorf("the apply: %s", line)
		}
	}
	want := "repos candidates|repos inspect acme/web|repos add acme/web|secret put --adding acme/web|config sync"
	if got := strings.Join(dedupe(order), "|"); got != want {
		t.Errorf("steps %s", got)
	}
	if put == nil || !strings.Contains(put.Cmd.Describe(), "STRIPE_SECRET_KEY=secret:api.stripe.com") || !strings.Contains(put.Cmd.Describe(), "APP_MODE=plain") {
		t.Fatalf("the put: %+v", put)
	}
	if in := put.Stdin.Text(); !strings.Contains(in, "STRIPE_SECRET_KEY="+wizardSecret+"\n") || !strings.Contains(in, "APP_MODE="+wizardPlain+"\n") {
		t.Errorf("the put's standard input: %d bytes", len(in))
	}
	out := h.Out.String() + h.Err.String()
	if strings.Contains(out, wizardSecret) || strings.Contains(out, wizardPlain) {
		t.Error("a value was printed")
	}
	shown := took.ReplaceAllString(h.Out.String(), "")
	for _, name := range []string{"STRIPE_SECRET_KEY", "APP_MODE", "  setup   npm ci\n", "  test    npm test\n", "Use test or sandbox keys",
		"the plan:\n  write the entry to the admin's ~/.abox/config.json\n  set its 2 values\n  apply it: agentd reloads and clones acme/web\n",
		"✓ Added acme/web to the configuration\n✓ Set 2 values\n✓ Applied the configuration\nadded acme/web with 2 values and applied the configuration\n"} {
		if !strings.Contains(shown, name) {
			t.Errorf("the screen lacks %q", name)
		}
	}
	quiet(t, h.Out.String())
	for _, c := range h.Runner.Calls() {
		// the box writes the entry only (--edit-only): the wizard applies after the values
		if strings.Contains(c, "repos add acme/web") && (!strings.Contains(c, "--setup 'npm ci'") || !strings.Contains(c, "--test 'npm test'") ||
			!strings.Contains(c, "--base main") || !strings.Contains(c, "--edit-only")) {
			t.Errorf("the entry: %s", c)
		}
	}
}

// took: a step line's time on a terminal.
var took = regexp.MustCompile(` \([0-9.]+ s\)`)

// quiet: no log line (three spaces) and nothing the box said in out (its details, held).
func quiet(t *testing.T, out string) {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "   ") {
			t.Errorf("a log line: %q", l)
		}
	}
	if strings.Contains(out, boxSaid) {
		t.Errorf("the box's output is shown: %q", out)
	}
}

// Typed values: each in a form, the value masked; one that cannot be what was chosen is said and asked again.
func TestTheWizardTakesValuesTypedOneByOne(t *testing.T) {
	h, reg := clientWorld(t)
	asks := scriptAsks(t, asked{title: "Which repository?", pick: "acme/web"},
		asked{title: "acme/web", answer: map[string]any{"Values": "typed one by one", "Setup commands": "", "Test commands": "make ci && make lint"}},
		asked{title: "Value 1 of acme/web", answer: map[string]any{"Name": "STRIPE_SECRET_KEY", "Value": wizardSecret, "Another value after this one": true}},
		asked{title: "Value 2 of acme/web", answer: map[string]any{"Name": "APP_MODE", "Value": wizardPlain}},
		asked{title: "Value 2 of acme/web", answer: map[string]any{"Kind": "plain"}},
		asked{title: "Add acme/web", answer: map[string]any{"Apply the plan": true}})
	if code := h.Run(reg, "-b", "prod", "repos", "add"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if f := asks.fields["Value 1 of acme/web"]; f[slicesIndex(f, "Value")].Secret != true {
		t.Error("the value is not masked")
	}
	if !strings.Contains(h.Err.String(), "abox: APP_MODE: a secret needs a host that its value is sent to") {
		t.Errorf("the refusal: %q", h.Err.String())
	}
	var put, add string
	for _, c := range h.Runner.Recorded() {
		switch line := c.Cmd.Describe(); {
		case strings.Contains(line, "secret put --adding acme/web") && c.Stdin.Text() != "":
			put = line
			if in := c.Stdin.Text(); !strings.Contains(in, "STRIPE_SECRET_KEY="+wizardSecret+"\n") || !strings.Contains(in, "APP_MODE="+wizardPlain+"\n") {
				t.Errorf("the put's standard input: %d bytes", len(in))
			}
		case strings.Contains(line, "repos add acme/web"):
			add = line
		}
	}
	if !strings.Contains(put, "STRIPE_SECRET_KEY=secret:api.stripe.com APP_MODE=plain") || strings.Contains(put+add, wizardSecret) || strings.Contains(put+add, wizardPlain) {
		t.Errorf("the put: %s", put)
	}
	if strings.Contains(add, "--setup") || !strings.Contains(add, "--test 'make ci && make lint'") {
		t.Errorf("the entry: %s", add)
	}
	if out := h.Out.String() + h.Err.String(); strings.Contains(out, wizardSecret) || strings.Contains(out, wizardPlain) {
		t.Error("a value was printed")
	}
}

func TestTheWizardFromAClientChangesNothingOnNo(t *testing.T) {
	h, reg := clientWorld(t)
	scriptAsks(t, asked{title: "Which repository?", pick: "acme/web"}, asked{title: "acme/web"},
		asked{title: "Add acme/web", answer: map[string]any{"Apply the plan": false}})
	if code := h.Run(reg, "-b", "prod", "repos", "add"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	for _, c := range h.Runner.Calls() {
		for _, step := range []string{"repos add", "secret put", "config sync"} {
			if strings.Contains(c, step) {
				t.Errorf("%s ran: %s", step, c)
			}
		}
	}
	out := h.Out.String()
	if !strings.HasSuffix(out, "nothing was changed\n") || strings.Contains(out, "set its") ||
		!strings.Contains(out, "  write the entry to the admin's ~/.abox/config.json\n  apply it: agentd reloads and clones acme/web\n") {
		t.Errorf("out %q", out)
	}
}

// Without a terminal (or under --json) the wizard does not start: its usage error, nothing asked.
func TestWithoutATerminalTheWizardKeepsItsUsageError(t *testing.T) {
	for name, args := range map[string][]string{"no terminal": {"-b", "prod", "repos", "add"}, "json": {"-b", "prod", "repos", "add", "--json"}} {
		h, reg := clientWorld(t)
		if name == "no terminal" {
			h.Env.InTTY, h.Env.ErrTTY = false, false
		}
		scriptAsks(t)
		if code := h.Run(reg, args...); code != 2 || !strings.Contains(h.Err.String(), "abox: repos add needs one repository, OWNER/REPO, because there is no terminal to ask on\nusage: ") ||
			len(h.Runner.Calls()) != 0 {
			t.Errorf("%s: exit %d %q %q", name, code, h.Err.String(), h.Runner.Calls())
		}
	}
}

// Quiet: the box's output is the details, shown with -v, or under "Details:" when a step fails.
func TestTheWizardsDetails(t *testing.T) {
	script := []asked{{title: "Which repository?", pick: "acme/web"}, {title: "acme/web"},
		{title: "Add acme/web", answer: map[string]any{"Apply the plan": true}}}
	h, reg := clientWorld(t)
	scriptAsks(t, script...)
	if code := h.Run(reg, "-v", "-b", "prod", "repos", "add"); code != 0 || !strings.Contains(h.Out.String(), boxSaid) {
		t.Fatalf("-v: exit %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = clientWorld(t)
	h.Runner.OnFirst(ssh("config sync")).Prints("   the apply's log\n").Exits(1) // the apply fails
	scriptAsks(t, script...)
	code := h.Run(reg, "-b", "prod", "repos", "add")
	if code == 0 || !strings.Contains(h.Out.String(), "✗ The configuration was not applied") ||
		!strings.Contains(h.Err.String(), "Details:\n"+boxSaid) || !strings.Contains(h.Err.String(), "   the apply's log\n") {
		t.Errorf("a failed step: exit %d %q %q", code, h.Out.String(), h.Err.String())
	}
	quiet(t, h.Out.String())
}

func TestTheWizardOnTheBoxChangesNothingOnNo(t *testing.T) {
	w := newWorld(t)
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/web", DefaultBranch: "main", CanPush: true, Private: true}}
		f.Trees = map[string]contracttest.FakeTree{"acme/web": {Root: []contracttest.FakeEntry{{Name: "go.mod", Type: "file"}}}}
	})
	w.terminal("")
	scriptAsks(t, asked{title: "Which repository?", pick: "acme/web"}, asked{title: "acme/web"},
		asked{title: "Add acme/web", answer: map[string]any{"Apply the plan": false}})
	before := mustRead(t, w.src)
	code, out, errOut := w.runAs("repos", "add")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	if mustRead(t, w.src) != before {
		t.Error("the admin's config changed")
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.Contains(c, "secret put") || strings.Contains(c, "systemctl") {
			t.Errorf("a step ran: %s", c)
		}
	}
	if !strings.Contains(out, "  apply it: agentd reloads and clones acme/web\n") || !strings.HasSuffix(out, "nothing was changed\n") {
		t.Errorf("out %q", out)
	}
}

func TestTheWizardShowsTheListingsNotesAndAnEmptyRepository(t *testing.T) {
	w := newWorld(t)
	note := "installation 9 (bob): could not list its repositories: unavailable: GitHub answered 502: Server Error"
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/new", DefaultBranch: "main", Private: true}}
		f.Notes = []string{note}
	})
	w.terminal("")
	scriptAsks(t, asked{title: "Which repository?", pick: "acme/new"}, asked{title: "acme/new"},
		asked{title: "Add acme/new", answer: map[string]any{"Apply the plan": false}})
	code, out, errOut := w.runAs("repos", "add")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errOut)
	}
	if !strings.HasPrefix(out, "! note: "+note+"\nacme/new is empty (no commits yet), so there are no commands to propose from its files\n") ||
		!strings.Contains(out, "acme/new  base main  private\n  setup   (none)\n  test    (none)\n") ||
		!strings.Contains(out, "! there is no test command, so only the review checks the agents' changes\n") {
		t.Errorf("out %q", out)
	}
}

func dedupe(list []string) []string {
	var out []string
	for _, s := range list {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// planOp answers the box's `admin op repos.add` from a client: its plan (the digest d1, a pending repository o/pending
// beside the one added), or its apply with that digest; refused: the plan step's refusal.
func planOp(h *clitest.Harness, refused string) {
	h.Runner.OnFirst(ssh("admin op repos.add")).Responds(func(c sys.Cmd) sys.Result {
		if c.Stdin == nil { // sudo's probe
			return sys.Result{}
		}
		in, _ := io.ReadAll(c.Stdin)
		switch {
		case refused != "":
			return sys.Result{ExitCode: 1, Stdout: []byte(`{"ok":false,"error":{"kind":"refused","detail":"` + refused + `"}}` + "\n")}
		case strings.Contains(string(in), `"step":"plan"`):
			return sys.Result{Stdout: []byte(`{"ok":true,"result":{"plan":{"source":"/home/admin/.abox/config.json","valid":true,` +
				`"state":"changed","diff":[],"repos":{"added":["acme/web","o/pending"],"removed":[]},"units":[]},"digest":"d1"}}` + "\n")}
		case strings.Contains(string(in), `"step":"apply"`) && strings.Contains(string(in), `"digest":"d1"`):
			return sys.Result{Stdout: []byte(`{"ok":true,"result":{"plan":{"valid":true},"applied":true,"restarted":["agentd"]}}` + "\n")}
		}
		return sys.Result{ExitCode: 1, Stdout: []byte(`{"ok":false,"error":{"kind":"bad_request","detail":"unexpected"}}` + "\n")}
	})
}

// boxSteps: the box's verbs a client ran, in order (repos.add with its step).
func boxSteps(t *testing.T, h *clitest.Harness) string {
	var steps []string
	for _, c := range h.Runner.Recorded() {
		line := c.Cmd.Describe()
		if c.Cmd.Name != "ssh" || !strings.Contains(line, "abox") {
			continue
		}
		for _, step := range []string{"repos inspect", "repos add", "repos.add", "secret put", "config sync"} {
			if strings.Contains(line, step) {
				if step == "repos.add" {
					if c.Stdin.Text() == "" { // sudo's probe
						continue
					}
					step += " " + map[bool]string{true: "plan", false: "apply"}[strings.Contains(c.Stdin.Text(), `"step":"plan"`)]
				}
				steps = append(steps, step)
			}
		}
		if strings.Contains(line, wizardSecret) || strings.Contains(line, wizardPlain) || strings.Contains(line, "UNNAMED") {
			t.Errorf("a value or an unnamed variable is in a command line: %s", line)
		}
	}
	return strings.Join(dedupe(steps), "|")
}

// Only the variables --secret and --plain name are sent (the others listed, never guessed). The scripted form plans
// repos.add on the box, then sets the values and applies with the plan's digest: the admin's file is never applied
// without its plan.
func TestTheScriptedFormFromAClient(t *testing.T) {
	h, reg := clientWorld(t)
	planOp(h, "")
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_MODE="+wizardPlain+"\nSTRIPE_SECRET_KEY="+wizardSecret+"\nUNNAMED=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Env.InTTY, h.Env.ErrTTY = false, false
	code := h.Run(reg, "-b", "prod", "repos", "add", "acme/web", "--env-file", file, "--secret", "STRIPE_SECRET_KEY@api.stripe.com",
		"--plain", "APP_MODE", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if got := boxSteps(t, h); got != "repos inspect|repos.add plan|secret put|repos.add apply" {
		t.Errorf("steps %s", got)
	}
	got := strings.ReplaceAll(h.Out.String()+h.Err.String(), file, "<FILE>")
	if strings.Contains(got, wizardSecret) || strings.Contains(got, wizardPlain) {
		t.Fatal("a value was printed")
	}
	clitest.Golden(t, "scripted-client.txt", got)
	before := len(h.Runner.Recorded())
	if code := h.Run(reg, "-b", "prod", "repos", "add", "acme/web", "--env-file", file, "--plain", "MISSING"); code == 0 ||
		!strings.Contains(h.Err.String(), "MISSING: "+file+" has no such variable") {
		t.Errorf("exit %d: %s", code, h.Err.String())
	}
	for _, c := range h.Runner.Recorded()[before:] {
		if strings.Contains(c.Cmd.Describe(), "repos") {
			t.Error("the entry was planned although a value was missing")
		}
	}
}

// Without --yes, on a terminal: the plan (the pending o/pending with it, as the apply is the admin's whole file) is
// shown before Apply the plan?; a no sets no value and applies nothing. The repo host's refusal comes before the
// question.
func TestTheScriptedFormFromAClientShowsThePlanFirst(t *testing.T) {
	h, reg := clientWorld(t)
	planOp(h, "")
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_MODE=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Prompt.Answers = []string{"n"}
	code := h.Run(reg, "-b", "prod", "repos", "add", "acme/web", "--env-file", file, "--plain", "APP_MODE")
	out := h.Out.String()
	if code != 0 || !strings.Contains(out, "o/pending") || !strings.HasSuffix(out, "nothing was changed\n") {
		t.Errorf("no: exit %d %q %q", code, out, h.Err.String())
	}
	if got := h.Prompt.Questions; len(got) != 1 || got[0] != "Apply the plan? [Y/n] " {
		t.Errorf("asked %q", got)
	}
	if got := boxSteps(t, h); got != "repos inspect|repos.add plan" {
		t.Errorf("a no ran %s", got)
	}

	h, reg = clientWorld(t)
	planOp(h, "the repo host has no acme/web")
	h.Prompt.Answers = []string{"y"}
	if code := h.Run(reg, "-b", "prod", "repos", "add", "acme/web", "--env-file", file, "--plain", "APP_MODE"); code == 0 ||
		!strings.Contains(h.Err.String(), "the repo host has no acme/web") || len(h.Prompt.Questions) != 0 {
		t.Errorf("refused: exit %d %q asked %q", code, h.Err.String(), h.Prompt.Questions)
	}
	if got := boxSteps(t, h); got != "repos inspect|repos.add plan" {
		t.Errorf("a refusal ran %s", got)
	}

	// no terminal and no --yes: refused here, on the client, so the --yes command is the client's own, naming the box
	h, reg = clientWorld(t)
	h.Env.InTTY, h.Env.ErrTTY = false, false
	if code := h.Run(reg, "-b", "lab", "repos", "add", "acme/web", "--env-file", file, "--plain", "APP_MODE"); code == 0 ||
		!strings.Contains(h.Err.String(), "Not applied, because there is no terminal to ask. Run abox -b lab repos add acme/web ") ||
		strings.Contains(h.Err.String(), "sudo") {
		t.Errorf("no terminal: exit %d %q", code, h.Err.String())
	}
}

// From a client, `repos add OWNER/REPO` alone is the box's own, as root: the box plans, asks and applies.
func TestAClientAddsASlugThroughTheBox(t *testing.T) {
	h, reg := clientWorld(t)
	h.Env.InTTY, h.Env.ErrTTY = false, false
	h.Runner.OnFirst(ssh("repos add")).Prints("✓ Applied · nothing to restart\nadded acme/web (base dev)\n")
	if code := h.Run(reg, "-b", "prod", "repos", "add", "acme/web", "--base", "dev", "--yes"); code != 0 {
		t.Fatalf("exit %d %q", code, h.Err.String())
	}
	calls := h.Runner.Calls()
	if len(calls) != 1 || !strings.Contains(calls[0], "repos add acme/web --base dev --yes") || !strings.Contains(calls[0], "sudo") {
		t.Errorf("calls %q", calls)
	}
	if out := h.Out.String(); !strings.HasSuffix(out, "added acme/web (base dev)\n") || strings.Contains(out, "config sync") {
		t.Errorf("out %q", out)
	}
}
