package remote

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type rig struct {
	x      *Executor
	sess   sys.Session
	runner *systest.FakeRunner
	prompt *systest.FakePrompter
	out    bytes.Buffer
	err    bytes.Buffer
	term   bytes.Buffer
}

func newRig(vars map[string]string) *rig {
	env := map[string]string{"ABOX_SSH_MUX": "0"}
	for k, v := range vars {
		env[k] = v
	}
	r := &rig{runner: &systest.FakeRunner{}, prompt: &systest.FakePrompter{}, x: &Executor{}}
	r.sess = sys.Session{
		Runner: r.runner, Prompt: r.prompt,
		FS:      sys.OSFS{NoSync: true},
		Getenv:  func(k string) string { return env[k] },
		Out:     &r.out,
		Err:     &r.err,
		In:      strings.NewReader("typed\n"),
		TermOut: &r.term,
		TermErr: &r.term,
	}
	return r
}

var prod = Box{Name: "prod", Dest: "admin@box.example.com"}

const sshHead = "ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 "

func remoteOf(c systest.FakeCall) string { return c.Cmd.Args[len(c.Cmd.Args)-1] }

func anySSH(c sys.Cmd) bool { return c.Name == "ssh" }

func isRemote(substr string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Args[len(c.Args)-1], substr) }
}

func TestAPlainCommand(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("abox 1.2.3\n")
	out, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough})
	if err != nil || len(out.Stdout) != 0 || r.out.String() != "abox 1.2.3\n" {
		t.Fatalf("%+v %v out=%q", out, err, r.out.String())
	}
	if got := r.runner.Calls(); len(got) != 1 || got[0] != sshHead+"-T -- admin@box.example.com abox status" {
		t.Fatalf("%v", got)
	}
}

func TestAPortAndABinaryOverride(t *testing.T) {
	r := newRig(map[string]string{"ABOX_SSH": "/opt/fake/ssh"})
	r.runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "/opt/fake/ssh" })
	box := Box{Name: "home", Dest: "pi@10.0.0.7:2222"}
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: box, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls()[0]; got != "/opt/fake/ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -T -p 2222 -- pi@10.0.0.7 abox status" {
		t.Fatalf("%s", got)
	}
}

func TestDecodeAsksForJSONAndReturnsTheAnswer(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints(`{"version":"1.2.3"}` + "\n")
	out, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"version"}, Mode: ModeDecode})
	if err != nil || string(out.Stdout) != `{"version":"1.2.3"}`+"\n" || r.out.Len() != 0 {
		t.Fatalf("%q %v out=%q", out.Stdout, err, r.out.String())
	}
	if got := r.runner.Calls()[0]; !strings.HasSuffix(got, "-- admin@box.example.com abox version --json") {
		t.Fatalf("%s", got)
	}
	r = newRig(nil)
	r.runner.OnCmd(anySSH).Prints("{}\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"web", "status"}, Args: []string{"--json"}, Mode: ModeDecode}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls()[0]; strings.Count(got, "--json") != 1 {
		t.Fatalf("--json is not repeated: %s", got)
	}
}

func TestAFailedCommandKeepsItsExitCodeAndExplainsIt(t *testing.T) {
	cases := []struct {
		name   string
		code   int
		stderr string
		want   string
	}{
		{"the command's own failure", 1, "abox: no such thing\n", "the command failed on prod (ssh admin@box.example.com) (exit 1)"},
		{"a host that does not answer", 255, "ssh: Could not resolve hostname box.example.com: nodename nor servname provided\n", "could not reach prod (ssh admin@box.example.com): ssh: Could not resolve hostname"},
		{"a refused key", 255, "admin@box.example.com: Permission denied (publickey).\n", "Check the user and the key"},
		{"a changed host key", 255, "WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.\n", "ssh-keygen -R box.example.com"},
		{"no sudo on the box", exitNoSudo, "", "sudo is not installed on prod"},
		{"abox missing", 127, "sh: 1: abox: not found\n", "abox is not installed on prod"},
		{"a box behind a jump host that is off (the rehearsal)", 255, "Connection closed by UNKNOWN port 65535\n", "The jump host could not reach the box"},
		{"the same, in older words", 255, "channel 0: open failed: connect failed: Connection refused\nstdio forwarding failed\n", "The jump host could not reach the box"},
		{"abox missing under sudo (which answers 1, not 127)", 1, "sudo: abox: command not found\n", "abox is not installed on prod"},
		{"abox missing under sudo, quoted", 1, "sudo: 'abox': command not found\n", "abox is not installed on prod"},
		{"the box's own words that say not found", 1, "abox: model x was not found for provider deepseek\n", "the command failed on prod (ssh admin@box.example.com) (exit 1)"},
	}
	for _, c := range cases {
		r := newRig(nil)
		r.runner.OnCmd(anySSH).Exits(c.code).Complains(c.stderr)
		_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough})
		var re *RemoteError
		if !errors.As(err, &re) || re.Code != c.code || !strings.Contains(re.Message, c.want) {
			t.Errorf("%s: %v, want code %d containing %q", c.name, err, c.code, c.want)
		}
		if !strings.Contains(r.err.String(), strings.TrimSpace(strings.Split(c.stderr, "\n")[0])) {
			t.Errorf("%s: ssh's own words must still reach the person, got %q", c.name, r.err.String())
		}
	}
}

// A command that ran on the box and printed its own error is not followed by "the command failed"; one that printed
// nothing, or whose end abox explains itself, keeps its line.
func TestAFailureTheBoxAlreadyShowedIsMarkedShown(t *testing.T) {
	cases := []struct {
		name   string
		mode   Mode
		code   int
		stderr string
		shown  bool
	}{
		{"its own error relayed", ModePassthrough, 1, "abox: no such thing\n", true},
		{"a terminal session (its error went to the terminal)", ModeInteractive, 1, "", true},
		{"nothing said", ModePassthrough, 1, "", false},
		{"ssh's end", ModePassthrough, 255, "ssh: Could not resolve hostname box.example.com\n", false},
		{"abox missing", ModePassthrough, 127, "sh: 1: abox: not found\n", false},
		{"ssh's 255 ending a terminal session (abox explains it)", ModeInteractive, 255, "", false},
	}
	for _, c := range cases {
		r := newRig(nil)
		r.runner.OnCmd(anySSH).Exits(c.code).Complains(c.stderr)
		_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: c.mode})
		var re *RemoteError
		if !errors.As(err, &re) || re.Code != c.code || re.Shown != c.shown {
			t.Errorf("%s: %#v, want shown %v", c.name, err, c.shown)
		}
	}
}

func TestCtrlCEndsAStreamSilently(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Fails(context.Canceled)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"logs"}, Args: []string{"-f"}, Mode: ModePassthrough})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || err.Error() != "" {
		t.Fatalf("%v", err)
	}
}

func TestADecodedAnswerThatIsTooBigIsRefused(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints(strings.Repeat("x", maxDecodeSize+1))
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"commands"}, Mode: ModeDecode}); err == nil {
		t.Fatal("an answer past the cap must fail")
	}
}

func TestAnInteractiveVerbGetsTheTerminalAndSudoAsksOnTheBox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("done\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"provider", "login"}, Args: []string{"deepseek"}, Mode: ModeInteractive, Root: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls(); len(got) != 2 || !strings.Contains(got[0], "sudo -n true") || got[1] != sshHead+"-o LogLevel=ERROR -t -- admin@box.example.com sudo abox provider login deepseek" {
		t.Fatalf("%v", got)
	}
	if r.term.String() != "done\n" || r.out.Len() != 0 || len(r.prompt.Questions) != 0 {
		t.Fatalf("the terminal got %q, the framework's writer %q, we asked %v", r.term.String(), r.out.String(), r.prompt.Questions)
	}
	r = newRig(nil)
	r.runner.OnCmd(anySSH)
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"config", "edit"}, Mode: ModeInteractive}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls()[0]; got != sshHead+"-o LogLevel=ERROR -t -- admin@box.example.com abox config edit" {
		t.Fatalf("%s", got)
	}
}

func TestRootWithPasswordlessSudoIsOneConnection(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("ok\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"doctor"}, Args: []string{"--fix"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 1 || !strings.Contains(remoteOf(calls[0]), `exec sudo -n abox "$@"`) || !strings.HasSuffix(remoteOf(calls[0]), " sh doctor --fix") {
		t.Fatalf("%v", r.runner.Calls())
	}
	if len(r.prompt.Questions) != 0 {
		t.Fatal("no password was needed")
	}
}

func TestRootThatNeedsAPasswordAsksOnceAndKeepsItOffTheCommandLine(t *testing.T) {
	r := newRig(nil)
	r.prompt.Answers = []string{"hunter2"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword).Once()
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(0)
	r.runner.OnCmd(isRemote(`sudo -n -- abox`)).Prints("paused\n")
	for i := 0; i < 2; i++ {
		if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if len(r.prompt.Questions) != 1 || r.prompt.Questions[0] != "[sudo] password for admin@box.example.com: " {
		t.Fatalf("asked %q: one question for the whole process", r.prompt.Questions)
	}
	calls := r.runner.Recorded()
	if len(calls) != 4 {
		t.Fatalf("%v", r.runner.Calls())
	}
	for _, c := range calls {
		if strings.Contains(c.Cmd.Describe(), "hunter2") {
			t.Fatalf("the password is on a command line: %s", c.Cmd.Describe())
		}
	}
	if calls[1].Stdin != "hunter2\n" || calls[2].Stdin != "hunter2\n" || calls[3].Stdin != "hunter2\n" || calls[0].Stdin != "" {
		t.Fatalf("stdin: %q %q %q %q", calls[0].Stdin, calls[1].Stdin, calls[2].Stdin, calls[3].Stdin)
	}
	if r.out.String() != "paused\npaused\n" {
		t.Fatalf("%q", r.out.String())
	}
}

func TestDataNeverGoesDownAConnectionThatMayFailFirst(t *testing.T) {
	data := "TARBYTES"
	r := newRig(nil)
	r.runner.OnCmd(isRemote(`exit 97`)).Exits(0).Once()
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Prints(`{"ok":true}` + "\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModeDecode, Root: true, Stdin: strings.NewReader(data)})
	if err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 2 || calls[0].Stdin != "" || calls[1].Stdin.Text() != data {
		t.Fatalf("%v stdin %q / %q", r.runner.Calls(), calls[0].Stdin, calls[1].Stdin)
	}
	r = newRig(nil)
	r.prompt.Answers = []string{"pw"}
	r.runner.OnCmd(isRemote(`exit 97`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(0)
	r.runner.OnCmd(isRemote(`sudo -n -- abox`)).Prints("{}\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModeDecode, Root: true, Stdin: strings.NewReader(data)}); err != nil {
		t.Fatal(err)
	}
	calls = r.runner.Recorded()
	if len(calls) != 3 || calls[0].Stdin != "" || calls[1].Stdin != "pw\n" || calls[2].Stdin.Text() != "pw\n"+data {
		t.Fatalf("%v stdin %q / %q / %q", r.runner.Calls(), calls[0].Stdin, calls[1].Stdin, calls[2].Stdin)
	}
}

func TestAWrongPasswordIsRetriedThenGivenUpBeforeAnythingRuns(t *testing.T) {
	r := newRig(nil)
	r.prompt.Answers = []string{"a", "b", "c"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(1).Complains("sudo: no password was provided\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if err == nil || !strings.Contains(err.Error(), "rejected the password 3 times") {
		t.Fatalf("%v", err)
	}
	if len(r.prompt.Questions) != 3 || strings.Count(r.err.String(), "Sorry, try again.") != 3 {
		t.Fatalf("questions %v, stderr %q", r.prompt.Questions, r.err.String())
	}
	if strings.Contains(r.err.String(), "no password was provided") {
		t.Fatalf("sudo's own words about a wrong password only repeat ours: %q", r.err.String())
	}
	for _, c := range r.runner.Calls() {
		if strings.Contains(c, "abox pause") && strings.Contains(c, "-S") {
			t.Fatalf("the command ran with a wrong password: %s", c)
		}
	}
	if len(r.x.passwords) != 0 {
		t.Fatal("a rejected password must not be remembered")
	}
}

// A box registered again under the same name for another host does not get the first one's password; removing the box by
// its name forgets it.
func TestAPasswordStaysWithItsDestination(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("{}\n")
	r.x.keep(prod, secret.FromString("invented-word"))
	other := Box{Name: prod.Name, Dest: "admin@other.example.com"}
	for _, c := range []struct {
		box  Box
		sent bool
	}{{other, false}, {Box{Name: prod.Name, Dest: prod.Dest, WebPort: 49391}, true}} {
		before := len(r.runner.Recorded())
		if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: c.box, Verb: []string{"status"}, Root: true, Mode: ModeDecode}); err != nil {
			t.Fatal(err)
		}
		sent := false
		for _, call := range r.runner.Recorded()[before:] {
			sent = sent || strings.Contains(call.Stdin.Text(), "invented-word")
		}
		if sent != c.sent {
			t.Errorf("%s: password sent: %v, want %v", c.box.Dest, sent, c.sent)
		}
	}
	r.x.drop(Box{Name: prod.Name})
	if len(r.x.passwords) != 0 {
		t.Error("a removed box's password is still kept")
	}
}

func TestNoTerminalAndNoPromptsAreExplained(t *testing.T) {
	r := newRig(nil) // the prompt has no answers: ErrNoTerminal
	r.sess.In = nil  // and no standard input to read a password from
	r.runner.OnCmd(anySSH).Exits(exitNeedsPassword)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if err == nil || !strings.Contains(err.Error(), "no terminal to ask for it") {
		t.Fatalf("%v", err)
	}
	r = newRig(map[string]string{"ABOX_NON_INTERACTIVE": "1"})
	r.prompt.Answers = []string{"x"}
	r.runner.OnCmd(anySSH).Exits(exitNeedsPassword)
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if err == nil || !strings.Contains(err.Error(), "prompts are off") || len(r.prompt.Questions) != 0 {
		t.Fatalf("%v questions %v", err, r.prompt.Questions)
	}
}

func TestABadDestinationNeverReachesSSH(t *testing.T) {
	r := newRig(nil)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: Box{Name: "x", Dest: "-oProxyCommand=evil"}, Verb: []string{"status"}, Mode: ModePassthrough})
	if err == nil || len(r.runner.Calls()) != 0 {
		t.Fatalf("%v %v", err, r.runner.Calls())
	}
}

func TestTheBoxsShellSeesTheArgumentsExactly(t *testing.T) {
	hostile := []string{"plain", "a b", "it's", `"double"`, "$(touch /tmp/pwned)", "`id`", "; rm -rf /", "a\nb", "*", "~", "--flag=val ue", "", "\\", "tab\there", "ünï", "-n", "$HOME"}
	words := func(s []string) string { return strings.Join(s, "\x01") }
	for _, set := range []struct {
		name    string
		scripts sudoScripts
		lead    []string
	}{{"abox", aboxScripts, []string{"ext", "add"}}, {"a program", programScripts, []string{"show"}}} {
		for _, rules := range []string{"NOPASSWD ALL", "PASSWD ALL", "PASSWD ALL\nNOPASSWD abox *\nNOPASSWD show *"} {
			b := newSudoBox(t, rules, "rs")
			b.write("abox", "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\0' \"$a\"; done\n")
			b.write("show", "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\0' \"$a\"; done\n")
			asked, res := b.flow(set.scripts, append(append([]string{}, set.lead...), hostile...)...)
			got := strings.Split(strings.TrimSuffix(string(res.Stdout), "\x00"), "\x00")
			want := hostile
			if set.name == "abox" {
				want = append(append([]string{}, set.lead...), hostile...)
			}
			if asked != (rules != "NOPASSWD ALL") || words(got) != words(want) {
				t.Fatalf("%s, %s: asked %v, the box saw %q, want %q", set.name, rules, asked, got, want)
			}
		}
	}
	plain := newSudoBox(t, "", "")
	plain.write("abox", "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\0' \"$a\"; done\n")
	res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", remoteCommand(append([]string{"abox", "ext", "add"}, hostile...)...)}, Env: plain.env})
	if got := strings.Split(strings.TrimSuffix(string(res.Stdout), "\x00"), "\x00"); err != nil || words(got) != words(append([]string{"ext", "add"}, hostile...)) {
		t.Fatalf("plain: the box saw %q (%v)", got, err)
	}
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Fatal("an argument was executed by the box's shell")
	}
}

func TestSSHsLineEndingsDoNotBecomeQuestionMarks(t *testing.T) {
	var out bytes.Buffer
	w := &lfWriter{w: &out}
	for _, chunk := range []string{"ssh: connect to host x port 1: Connection refused\r", "\nsecond\r\nthird\rfourth\r", "\n"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := out.String(), "ssh: connect to host x port 1: Connection refused\nsecond\nthird\rfourth\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestHealthzIsReadAsJSONNotAsText(t *testing.T) {
	for body, want := range map[string]bool{
		`{"ok":true,"version":"1.2.3"}`:    true,
		`{"ok": true, "version": "1.2.3"}`: true,
		`{"ok":false}`:                     false,
		`{"ok":"true"}`:                    false,
		`<html>"ok":true</html>`:           false,
		``:                                 false,
	} {
		if got := answersOK([]byte(body)); got != want {
			t.Errorf("answersOK(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestCtrlCAtThePasswordPromptEndsSilentlyAndRunsNothing(t *testing.T) {
	r := newRig(nil)
	r.prompt.Fail = sys.ErrInterrupted
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || err.Error() != "" {
		t.Fatalf("want a silent 130, got %v", err)
	}
	if got := r.runner.Calls(); len(got) != 1 {
		t.Fatalf("nothing but the probe may run: %v", got)
	}
}

func TestNoPasswordGivenIsExplained(t *testing.T) {
	r := newRig(nil)
	r.prompt.Fail = sys.ErrNoInput
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if err == nil || !strings.Contains(err.Error(), "no password was given for sudo on prod") {
		t.Fatalf("%v", err)
	}
	if _, ok := ExitCodeOf(err); ok && err.Error() == "" {
		t.Fatalf("this one is not silent: %v", err)
	}
}

func TestAnSSHKilledBySignalIsNotMistakenForAConnectionFailure(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Killed("interrupt")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"logs"}, Args: []string{"-f"}, Mode: ModePassthrough})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || err.Error() != "" {
		t.Fatalf("Ctrl-C reaching ssh first is still a silent 130: %v", err)
	}
	r = newRig(nil)
	r.runner.OnCmd(anySSH).Killed("terminated")
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"logs"}, Mode: ModePassthrough})
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != 143 || strings.Contains(re.Message, "-1") {
		t.Fatalf("SIGTERM is 143: %v", err)
	}
}

func TestOnlyASudoRejectionCountsAsAWrongPassword(t *testing.T) {
	r := newRig(nil)
	r.prompt.Answers = []string{"a", "b", "c"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(255).Complains("ssh: connect to host box.example.com port 22: Operation timed out\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if err == nil || !strings.Contains(err.Error(), "could not reach prod") {
		t.Fatalf("%v", err)
	}
	if len(r.prompt.Questions) != 1 || strings.Contains(r.err.String(), "Sorry, try again.") {
		t.Fatalf("a connection failure is not a wrong password: questions %v, stderr %q", r.prompt.Questions, r.err.String())
	}
}

// With a terminal, ssh's own error goes straight to it: no false "could not reach" claim, no dangling colon.
func TestAnInteractiveSessionThatEndedWithNoTextIsNotBlamedOnTheConnection(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(255)
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"config", "edit"}, Mode: ModeInteractive})
	var re *RemoteError
	if !errors.As(err, &re) || re.Code != 255 {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(re.Message, "ssh ended with status 255") || strings.Contains(re.Message, "could not reach") || strings.HasSuffix(strings.TrimSpace(re.Message), ":") {
		t.Fatalf("%q", re.Message)
	}
}

func TestTheHostKeyHintNamesTheHostAndItsPort(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(255).Complains("Host key verification failed.\n")
	boxWithPort := Box{Name: "prod", Dest: "admin@box.example.com:2222"}
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: boxWithPort, Verb: []string{"status"}, Mode: ModePassthrough})
	if err == nil || !strings.Contains(err.Error(), `ssh-keygen -R "[box.example.com]:2222"`) {
		t.Fatalf("%v", err)
	}
	// ssh's own port is no part of the name ssh keeps the key under
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: Box{Name: "prod", Dest: "admin@box.example.com:22"}, Verb: []string{"status"}, Mode: ModePassthrough})
	if err == nil || !strings.Contains(err.Error(), "ssh-keygen -R box.example.com and") {
		t.Fatalf("%v", err)
	}
}

// The box's abox that was cancelled (Esc, Ctrl-C) said so itself: its 130 ends this one silently.
func TestTheBoxsOwnCancelEndsSilently(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(exitCancelled).Complains("abox: cancelled\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Mode: ModePassthrough})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || err.Error() != "" {
		t.Fatalf("want a silent 130, got %#v", err)
	}
}

// Ctrl-C while the box checks a typed password ends silently with 130, not as a failure of the check.
func TestCtrlCDuringThePasswordCheckEndsSilently(t *testing.T) {
	r := newRig(nil)
	r.prompt.Answers = []string{"hunter2"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Killed("interrupt")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if code, ok := ExitCodeOf(err); !ok || code != 130 || err.Error() != "" {
		t.Fatalf("want a silent 130, got %#v", err)
	}
	if got := r.runner.Calls(); len(got) != 2 {
		t.Fatalf("nothing but the probe and the check may run: %v", got)
	}
}

// An interactive session suppresses ssh's courtesy lines, real failures still show; plain sessions keep the default.
func TestAnInteractiveSessionDropsSSHsCourtesyLinesAndOnlyThose(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH)
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"config", "edit"}, Mode: ModeInteractive}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls()[0]; got != sshHead+"-o LogLevel=ERROR -t -- admin@box.example.com abox config edit" {
		t.Fatalf("%s", got)
	}
	r = newRig(nil)
	r.runner.OnCmd(anySSH)
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"status"}, Mode: ModePassthrough}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls()[0]; strings.Contains(got, "LogLevel") {
		t.Fatalf("a plain command keeps ssh's own log level: %s", got)
	}
}

// ssh's 255 covers a connection that never started and one that broke: only the first, by ssh's words, ran nothing.
func TestAConnectionThatNeverStartedIsKnownToHaveRunNothing(t *testing.T) {
	cases := []struct {
		name, diag string
		neverRan   bool
	}{
		{"refused", "ssh: connect to host box.example.com port 22: Connection refused\n", true},
		{"timed out", "ssh: connect to host box.example.com port 22: Connection timed out\n", true},
		{"no such host", "ssh: Could not resolve hostname box.example.com: Name or service not known\n", true},
		{"a refused key", "admin@box.example.com: Permission denied (publickey).\n", true},
		{"a changed host key", "WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.\n", true},
		{"a connection that broke while the command ran", "client_loop: send disconnect: Broken pipe\n", false},
		{"a hang-up from the box", "Connection to box.example.com closed by remote host.\n", false},
		{"a silent end (a terminal session, or nothing said)", "", false},
		{"the command's own words", "installer: Permission denied writing /opt/abox\n", false},
	}
	for _, c := range cases {
		r := newRig(nil)
		r.runner.OnCmd(anySSH).Exits(255).Complains(c.diag)
		_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"upgrade"}, Mode: ModePassthrough})
		var re *RemoteError
		if !errors.As(err, &re) || re.NeverRan != c.neverRan {
			t.Errorf("%s: NeverRan should be %v: %v", c.name, c.neverRan, err)
		}
	}
	r := newRig(nil)
	r.runner.OnCmd(isRemote(`exit 97`)).Exits(255).Complains("client_loop: send disconnect: Broken pipe\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Args: []string{"--from", "-"}, Mode: ModeDecode, Root: true, Stdin: strings.NewReader("T")})
	var re *RemoteError
	if !errors.As(err, &re) || !re.NeverRan {
		t.Errorf("a failed probe ran nothing of the command: %v", err)
	}
	r = newRig(nil)
	r.prompt.Answers = []string{"pw"}
	r.runner.OnCmd(isRemote(`exec sudo -n abox`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(255).Complains("client_loop: send disconnect: Broken pipe\n")
	_, err = r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true})
	if !errors.As(err, &re) || !re.NeverRan {
		t.Errorf("a failed password check ran nothing of the command: %v", err)
	}
}

// sudo-rs: the long entry shows no Options, so the box prints its listing; a NOPASSWD rule runs without a password.
func TestASudoListingThatAllowsTheCommandRunsItWithoutAPassword(t *testing.T) {
	isRun := func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.HasPrefix(c.Args[len(c.Args)-1], `sh -c 'exec sudo -n abox`)
	}
	listing := "/usr/local/bin/abox ext op github status\n" + sudoListMarker + "\n" + listing
	for _, data := range []string{"", "TARBYTES"} {
		r := newRig(nil)
		r.runner.OnCmd(isRemote(`else exit 98`)).Exits(exitAskListing)
		r.runner.OnCmd(isRemote(sudoListMarker)).Prints(listing).Exits(exitAskListing)
		r.runner.OnCmd(isRun).Prints("ok\n")
		req := Request{Box: prod, Verb: []string{"ext", "op"}, Args: []string{"github", "status"}, Mode: ModePassthrough, Root: true}
		if data != "" {
			req.Stdin = strings.NewReader(data)
		}
		if _, err := r.x.Exec(context.Background(), r.sess, req); err != nil {
			t.Fatalf("%v %v", err, r.runner.Calls())
		}
		calls := r.runner.Recorded()
		last := calls[len(calls)-1]
		if len(r.prompt.Questions) != 0 || !isRun(last.Cmd) || last.Stdin.Text() != data || r.out.String() != "ok\n" {
			t.Fatalf("data %q: asked %q, %v, printed %q", data, r.prompt.Questions, r.runner.Calls(), r.out.String())
		}
	}
}

// The secret on standard input leaves no line for sudo's password: the refusal names the way that works.
func TestASecretOnStandardInputNamesTheWayToGiveSudosPassword(t *testing.T) {
	for _, env := range []map[string]string{nil, {"ABOX_NON_INTERACTIVE": "1"}} {
		r := newRig(env)
		r.runner.OnCmd(anySSH).Exits(exitNeedsPassword)
		_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"provider", "login"}, Args: []string{"anthropic", "--secret-file", "-"},
			Mode: ModePassthrough, Root: true, Stdin: strings.NewReader("sk-secret")})
		if err == nil || !strings.Contains(err.Error(), "--secret-file <(") || !strings.Contains(err.Error(), "standard input") || strings.Contains(err.Error(), "sk-secret") {
			t.Fatalf("%v: %v", env, err)
		}
	}
}
