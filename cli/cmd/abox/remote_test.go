package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type world struct {
	h   *clitest.Harness
	reg *cli.Registry
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": dir})
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	reg := newRegistry(rc)
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(dir, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, reg.HasWord); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	client.Install(h.Env, rc)
	return &world{h: h, reg: reg}
}

func (w *world) run(args ...string) int {
	w.h.Out.Reset()
	w.h.Err.Reset()
	return w.h.Run(w.reg, args...)
}

func isSSH(c sys.Cmd) bool { return c.Name == "ssh" }

func TestAForwardedVerbShowsTheBoxsOutput(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(isSSH).Prints("{\"repos\": []}\n")
	if code := w.run("-b", "prod", "config", "show"); code != 0 || w.h.Out.String() != "{\"repos\": []}\n" {
		t.Fatalf("%d %q %q", code, w.h.Out.String(), w.h.Err.String())
	}
	if got := w.h.Runner.Calls(); len(got) != 1 || !strings.HasSuffix(got[0], "-- admin@box.example.com abox config show") {
		t.Fatalf("%v", got)
	}
}

// The author's tooling reads and writes this machine's files: with -b it is refused, naming the fix, before any ssh.
func TestTheAuthorsToolingTakesNoBox(t *testing.T) {
	for _, args := range [][]string{
		{"ext", "types", "--for", "my-ext", "--out", "my-ext/abox-ext.d.ts"},
		{"ext", "schema", "--out", "extension.schema.json"},
		{"ext", "init", "my-ext"},
	} {
		w := newWorld(t)
		code := w.run(append([]string{"-b", "prod"}, args...)...)
		want := "abox: " + strings.Join(args[:2], " ") + " runs on this machine only, so it takes no box. Run it without -b"
		if code != 2 || !strings.Contains(w.h.Err.String(), want) || len(w.h.Runner.Calls()) != 0 {
			t.Errorf("%v: exit %d %q, ran %v", args, code, w.h.Err.String(), w.h.Runner.Calls())
		}
	}
}

func TestOptionsAreTheBoxsBusiness(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(isSSH).Prints("ok\n")
	if code := w.run("-b", "prod", "doctor", "--fix", "--json"); code != 0 {
		t.Fatalf("%d %q", code, w.h.Err.String())
	}
	got := w.h.Runner.Calls()[0]
	if !strings.Contains(got, `exec sudo -n abox "$@"`) || !strings.HasSuffix(got, " sh doctor --fix --json") {
		t.Fatalf("%s", got)
	}
	// a Go verb knows its options: an unknown one is a usage error before the box is reached
	w = newWorld(t)
	if code := w.run("-b", "prod", "doctor", "--no-such-option-here"); code != 2 || len(w.h.Runner.Calls()) != 0 {
		t.Fatalf("%d %q %q", code, w.h.Err.String(), w.h.Runner.Calls())
	}
}

func TestTheVersionIsDecodedAndRenderedLocally(t *testing.T) {
	w := newWorld(t)
	box := `{"version":"0.9.9","api":1,"config_schema":2,"instance_schema":1,"a_field_from_the_future":true}` + "\n"
	w.h.Runner.OnCmd(isSSH).Prints(box)
	if code := w.run("-b", "prod", "version"); code != 0 || w.h.Out.String() != "abox 0.9.9\n" {
		t.Fatalf("%d %q %q", code, w.h.Out.String(), w.h.Err.String())
	}
	if !strings.HasSuffix(w.h.Runner.Calls()[0], "abox version --json") {
		t.Fatalf("%v", w.h.Runner.Calls())
	}
	if code := w.run("-b", "prod", "version", "--json"); code != 0 || w.h.Out.String() != `{"version":"0.9.9","api":1,"config_schema":2,"instance_schema":1}`+"\n" {
		t.Fatalf("a field this client does not know is dropped, the rest kept: %d %q", code, w.h.Out.String())
	}
	if code := w.run("version"); code != 0 || !strings.HasPrefix(w.h.Out.String(), "abox ") || strings.Contains(w.h.Out.String(), "0.9.9") {
		t.Fatalf("`abox version` without a box is this client's own: %d %q", code, w.h.Out.String())
	}
}

func TestAnAnswerThatIsNotWhatTheClientExpectsIsExplained(t *testing.T) {
	w := newWorld(t)
	w.h.Runner.OnCmd(isSSH).Prints("not json at all\n")
	if code := w.run("-b", "prod", "version"); code != 1 || !strings.Contains(w.h.Err.String(), "not what this client expects") {
		t.Fatalf("%d %q", code, w.h.Err.String())
	}
}

func TestTheBoxsExitCodeBecomesOurs(t *testing.T) {
	cases := []struct {
		name         string
		exit         int
		stderr, want string
		nope         string
	}{
		// the box's own error was relayed: its code only, no line that repeats it
		{"a failure", 1, "abox: no such thing\n", "no such thing", "the command failed"},
		{"a failure that said nothing", 1, "", "the command failed on prod", ""},
		{"an unreachable box", 255, "ssh: connect to host box.example.com port 22: Connection refused\n", "could not reach prod", ""},
	}
	for _, c := range cases {
		w := newWorld(t)
		w.h.Runner.OnCmd(isSSH).Exits(c.exit).Complains(c.stderr)
		code := w.run("-b", "prod", "status")
		if got := w.h.Err.String(); code != c.exit || !strings.Contains(got, c.want) || c.nope != "" && strings.Contains(got, c.nope) {
			t.Errorf("%s: %d %q", c.name, code, got)
		}
	}
}

func TestAnInteractiveVerbGetsTheTerminal(t *testing.T) {
	w := newWorld(t)
	w.h.Env.InTTY = true
	w.h.Runner.OnCmd(isSSH)
	if code := w.run("-b", "prod", "provider", "login", "deepseek"); code != 0 {
		t.Fatalf("%d %q", code, w.h.Err.String())
	}
	// sudo is asked first, without a terminal, whether it needs a password (it does not here), then the verb gets it
	rec := w.h.Runner.Recorded()
	if len(rec) != 2 || !strings.Contains(rec[0].Cmd.Describe(), " -T ") || !strings.Contains(rec[0].Cmd.Describe(), "sudo -n true") {
		t.Fatalf("%v", rec)
	}
	c := rec[1].Cmd
	if !strings.Contains(c.Describe(), " -t ") || !strings.HasSuffix(c.Describe(), "sudo abox --client-box=prod provider login deepseek") {
		t.Fatalf("%s", c.Describe())
	}
	if c.Stdout == nil || c.Stdin == nil {
		t.Fatal("the terminal must be handed over")
	}
}

// A choice cancelled on the box (Esc, Ctrl-C: exit 130) ends the relay with the box's own words: the client exits 130
// and adds nothing, over ssh -t and without.
func TestACancelOnTheBoxEndsTheRelaySilently(t *testing.T) {
	for _, tty := range []bool{true, false} {
		w := newWorld(t)
		w.h.Env.InTTY = tty
		if tty { // sudo's probe first: it needs no password
			w.h.Runner.OnCmd(isSSH).Once()
		}
		w.h.Runner.OnCmd(isSSH).Complains("abox: cancelled\n").Exits(130)
		if code := w.run("-b", "prod", "provider", "logout"); code != 130 || w.h.Out.String() != "" || w.h.Err.String() != "abox: cancelled\n" {
			t.Errorf("terminal %v: exit %d, stdout %q, stderr %q", tty, code, w.h.Out.String(), w.h.Err.String())
		}
	}
}

func TestTheSudoPasswordIsAskedHereAndOnlyOnce(t *testing.T) {
	w := newWorld(t)
	w.h.Prompt.Answers = []string{"hunter2"}
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return isSSH(c) && strings.Contains(c.Args[len(c.Args)-1], "exec sudo -n abox") }).Exits(97).Once()
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return isSSH(c) && strings.Contains(c.Args[len(c.Args)-1], `sudo -S -p "" -v`) })
	w.h.Runner.OnCmd(func(c sys.Cmd) bool {
		return isSSH(c) && strings.Contains(c.Args[len(c.Args)-1], `sudo -n -- abox`)
	}).Prints("The box takes new work again.\n")
	for i := 0; i < 2; i++ {
		if code := w.run("-b", "prod", "standby", "off"); code != 0 || w.h.Out.String() != "The box takes new work again.\n" {
			t.Fatalf("run %d: %d %q %q", i, code, w.h.Out.String(), w.h.Err.String())
		}
	}
	if len(w.h.Prompt.Questions) != 1 {
		t.Fatalf("asked %v", w.h.Prompt.Questions)
	}
	for _, line := range w.h.Runner.Calls() {
		if strings.Contains(line, "hunter2") {
			t.Fatalf("the password is on a command line: %s", line)
		}
	}
}

// A box's version comes as JSON: anything else is refused.
func TestABoxsVersionThatIsNoJSONIsRefused(t *testing.T) {
	for _, junk := range []string{"abox\n", "abox 0.4.0\n", "<html>nope</html>\n", "abox \x1b[2J\n"} {
		w := newWorld(t)
		w.h.Runner.OnCmd(isSSH).Prints(junk)
		if code := w.run("-b", "prod", "version"); code != 1 || !strings.Contains(w.h.Err.String(), "not what this client expects") {
			t.Errorf("%q must be refused: %d %q", junk, code, w.h.Err.String())
		}
	}
}

// A missing required word is a usage error (exit 2) with no ssh.
func TestAMissingWordIsRefusedBeforeTheBox(t *testing.T) {
	checked := 0
	for _, c := range testRegistry().All() {
		if c.RequiredArgs() == 0 || c.RawArgs || c.Remote == cli.RemoteLocal || c.Remote == cli.RemoteNone {
			continue
		}
		w := newWorld(t)
		args := append([]string{"-b", "prod"}, strings.Fields(c.Name())...)
		if code := w.run(args...); code != 2 || len(w.h.Runner.Calls()) != 0 || !strings.Contains(w.h.Err.String(), "usage: abox "+c.Name()) {
			t.Errorf("abox %s with no words: exit %d, stderr %q, calls %v", c.Name(), code, w.h.Err.String(), w.h.Runner.Calls())
		}
		checked++
	}
	if checked < 4 { // most verbs ask for a missing word on a terminal (their Args bracket it): the few that need one
		t.Fatalf("only %d verbs checked", checked)
	}
	w := newWorld(t)
	if code := w.run("-b", "prod", "ext", "op", "github"); code != 2 || len(w.h.Runner.Calls()) != 0 || !strings.Contains(w.h.Err.String(), "ext op needs NAME") {
		t.Fatalf("ext op ID: exit %d, stderr %q", code, w.h.Err.String())
	}
}

// --secret-file names a client file: the box gets `--secret-file -` and the bytes on stdin; a missing one is refused.
func TestASecretFileIsReadOnTheClient(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds")
	if err := os.WriteFile(path, []byte("hello_token=not-a-real-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range [][]string{{"auth", "set", "hello_token"}, {"provider", "login", "deepseek"}, {"model", "set", "default", "deepseek/deepseek-chat"}} {
		w := newWorld(t)
		w.h.Runner.OnCmd(isSSH)
		if code := w.run(append(append([]string{"-b", "prod"}, verb...), "--secret-file", path)...); code != 0 {
			t.Fatalf("%v: %d %q", verb, code, w.h.Err.String())
		}
		rec := w.h.Runner.Recorded()
		c, sent := rec[len(rec)-1].Cmd, rec[len(rec)-1].Stdin.Text()
		line := c.Args[len(c.Args)-1]
		if strings.Contains(line, path) || strings.Contains(line, "not-a-real-value") || !strings.HasSuffix(line, "--secret-file -") || strings.Contains(c.Describe(), " -t ") {
			t.Fatalf("%v: %s", verb, c.Describe())
		}
		if sent != "hello_token=not-a-real-value\n" {
			t.Fatalf("%v: stdin of %d bytes", verb, len(sent))
		}
	}
	w := newWorld(t)
	if code := w.run("-b", "prod", "auth", "set", "hello_token", "--secret-file", "/nowhere/creds"); code != 2 || len(w.h.Runner.Calls()) != 0 || !strings.Contains(w.h.Err.String(), "on this machine") {
		t.Fatalf("a missing file: %d %q %v", code, w.h.Err.String(), w.h.Runner.Calls())
	}
}

func TestASecretFileRefusalOnTheDefaultBoxSaysNoBox(t *testing.T) {
	w := newWorld(t)
	w.h.Env.DefaultBox = func() (string, error) { return "prod", nil }
	code := w.run("auth", "set", "hello_token", "--secret-file", "/nowhere/creds")
	if code != 2 || strings.Contains(w.h.Err.String(), "abox: box prod") || !strings.Contains(w.h.Err.String(), "on this machine") {
		t.Fatalf("exit %d, stderr %q", code, w.h.Err.String())
	}
	w.h.Runner.OnCmd(isSSH)
	path := filepath.Join(t.TempDir(), "creds")
	if err := os.WriteFile(path, []byte("hello_token=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := w.run("auth", "set", "hello_token", "--secret-file", path); code != 0 || !strings.HasPrefix(w.h.Err.String(), "abox: box prod (default)\n") {
		t.Fatalf("a read file still names the box: exit %d, stderr %q", code, w.h.Err.String())
	}
}

// `abox ask` from a client asks the box's operation as root: the question and this machine's facts on the box's
// standard input, never on its command line; the answer comes back as the box writes it (abox.ask_stream's lines), its
// pieces drawn as they come.
func TestAskSendsItsQuestionOnStandardInput(t *testing.T) {
	const streamed = `{"id":"","event":{"delta":"Run **abox "}}` + "\n" + `{"id":"","beat":true}` + "\n" +
		`{"id":"","event":{"delta":"repos add**."}}` + "\n" +
		`{"id":"","event":{"answer":{"text":"Run **abox repos add**.","model":"acme/big","costUSD":0.0123,"unpriced":false}}}` + "\n" +
		`{"id":"","ok":true,"result":{"end":"done"}}` + "\n"
	const answered = "Run **abox repos add**.\n\nmodel acme/big · $0.0123\n"
	sentOn := func(t *testing.T, w *world, op string) {
		t.Helper()
		var last *systest.FakeCall
		for _, c := range w.h.Runner.Recorded() {
			if line := c.Cmd.Args[len(c.Cmd.Args)-1]; strings.HasSuffix(line, " sh admin op "+op) && c.Stdin.Text() != "" {
				last = &c
			}
		}
		if last == nil {
			t.Fatalf("no %s run with a request: %q", op, w.h.Runner.Calls())
		}
		line := last.Cmd.Args[len(last.Cmd.Args)-1]
		if strings.Contains(line, "zebrafinch") || !strings.Contains(line, "sudo -n") || strings.Contains(last.Cmd.Describe(), " -t ") {
			t.Fatalf("%s", last.Cmd.Describe())
		}
		var sent struct {
			Question string `json:"question"`
			Client   struct {
				Version, OS, Arch, Box string
				Boxes                  []string
			} `json:"client"`
		}
		if err := json.Unmarshal([]byte(last.Stdin.Text()), &sent); err != nil {
			t.Fatalf("%v: %q", err, last.Stdin.Text())
		}
		if c := sent.Client; sent.Question != "how do I add a zebrafinch?" || c.Version != buildinfo.Version || c.OS != runtime.GOOS ||
			c.Arch != runtime.GOARCH || c.Box != "prod" || strings.Join(c.Boxes, ",") != "prod" {
			t.Errorf("sent %+v", sent)
		}
	}
	w := newWorld(t)
	w.h.Runner.OnCmd(isSSH).Prints(streamed)
	if code := w.run("-b", "prod", "ask", "how", "do", "I", "add", "a", "zebrafinch?"); code != 0 || w.h.Out.String() != answered {
		t.Fatalf("streamed: %d %q %q", code, w.h.Out.String(), w.h.Err.String())
	}
	sentOn(t, w, "abox.ask_stream")
	// the box's refusal is one line here, its exit 1 (sudo's probe first)
	w = newWorld(t)
	w.h.Runner.OnCmd(isSSH).Once()
	w.h.Runner.OnCmd(isSSH).Exits(1).Prints(`{"id":"","ok":false,"error":{"kind":"refused","detail":"this box's harness does not answer questions"}}` + "\n")
	if code := w.run("-b", "prod", "ask", "q"); code != 1 || w.h.Out.String() != "✗ this box's harness does not answer questions\n" {
		t.Fatalf("refused: %d %q %q", code, w.h.Out.String(), w.h.Err.String())
	}
}

// sshWith: an ssh call whose remote command holds words.
func sshWith(words string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(strings.Join(c.Args, " "), words) }
}

// acmeWords: the box's answer to `abox ext words --json` with the extsetup fixture's acme installed.
const acmeWords = `{"words": [{"id": "acme", "word": "acme", "summary": "Connect the box to Acme", "default": "status", "setup": true,
 "verbs": {"token": {"summary": "Seal a token and use it", "op": "set_token", "args": {"use": true}, "files": {"token": "token-file"}},
  "setup": {"summary": "Connect the box, step by step", "setup": true}},
 "op_args": {"set_token": {"token": {"type": "secret", "description": "The token"}, "use": {"type": "boolean", "description": "Use it"}}}}]}` + "\n"

// An extension's word from a client: one lookup on the box (ext words), then the verb's op as root, its file's secret
// read here and sent on stdin only. The client keeps no table of words: an unknown word costs that one lookup, and with no box to ask it is the usual unknown command.
func TestAnExtensionsWordRunsFromAClient(t *testing.T) {
	const token = "fake_acme_token_for_the_test"
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.h.Runner.OnCmd(sshWith("ext words")).Prints(acmeWords)
	w.h.Runner.OnCmd(sshWith("ext op acme")).Prints("{\"op\": \"acme.set_token\", \"result\": null}\n")
	if code := w.run("-b", "prod", "acme", "token", "--token-file", path); code != 0 {
		t.Fatalf("exit %d %q", code, w.h.Err.String())
	}
	// one lookup, then the op (its sudo check first, as any root verb's from a client)
	rec, lookups := w.h.Runner.Recorded(), 0
	for _, r := range rec {
		if sshWith("ext words")(r.Cmd) {
			lookups++
		}
	}
	last := rec[len(rec)-1]
	if lookups != 1 || !sshWith("ext words --json")(rec[0].Cmd) || len(rec) != 3 {
		t.Fatalf("%v", w.h.Runner.Calls())
	}
	line := last.Cmd.Args[len(last.Cmd.Args)-1]
	if !strings.HasSuffix(line, "ext op acme set_token use=true --secret token=-") || !strings.Contains(line, "sudo -n") ||
		last.Stdin.Text() != token || strings.Contains(strings.Join(w.h.Runner.Calls(), "\n"), token) ||
		strings.Contains(w.h.Out.String()+w.h.Err.String(), token) {
		t.Fatalf("%s with %d bytes on stdin", last.Cmd.Describe(), len(last.Stdin.Text()))
	}
	// the help asks the same one lookup
	if code := w.run("-b", "prod", "help", "acme"); code != 0 || len(w.h.Runner.Calls()) != 4 ||
		!strings.Contains(w.h.Out.String(), "  token  Seal a token and use it (--token-file PATH)") {
		t.Fatalf("help: exit %d %q %v", code, w.h.Out.String(), w.h.Runner.Calls())
	}
	// a word the box does not know: refused with the box's words, after that one lookup
	if code := w.run("-b", "prod", "acmee"); code != 2 || len(w.h.Runner.Calls()) != 5 ||
		!strings.Contains(w.h.Err.String(), "unknown command: acmee. The extensions on prod add acme, and abox help lists abox's own") {
		t.Fatalf("unknown: exit %d %q", code, w.h.Err.String())
	}
	// the default box is asked the same way; with no box to ask: the word needs a box, as an alias's, and no ssh
	if code := w.run("acmee"); code != 2 || len(w.h.Runner.Calls()) != 6 || !strings.HasPrefix(w.h.Err.String(), "abox: box prod (default)\n") {
		t.Fatalf("default: exit %d %q", code, w.h.Err.String())
	}
	w = newWorld(t)
	w.h.Env.DefaultBox = func() (string, error) { return "", nil }
	if code := w.run("acme", "token"); code != 2 || len(w.h.Runner.Calls()) != 0 ||
		!strings.Contains(w.h.Err.String(), "abox: acme is not one of abox's commands. If an extension adds it, it needs a box. Run abox -b BOX acme, or set ABOX_BOX, or run abox default NAME to set a default box\n") {
		t.Fatalf("no box: exit %d %q %v", code, w.h.Err.String(), w.h.Runner.Calls())
	}
}
