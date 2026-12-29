package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/sudoagent"
)

// fakeKeeper is the sudo agent: what it holds, what it was given and asked to forget.
type fakeKeeper struct {
	held       map[string]string
	remembered []string
	forgot     []string
	problem    error
}

func (k *fakeKeeper) Recall(b Box) (secret.Secret, bool) {
	pw, ok := k.held[b.Name]
	if !ok {
		return secret.Secret{}, false
	}
	return secret.FromString(pw), true
}

func (k *fakeKeeper) Remember(b Box, pw secret.Secret) error {
	if k.problem == nil {
		k.remembered = append(k.remembered, b.Name+"="+string(pw.Reveal()))
	}
	return k.problem
}

func (k *fakeKeeper) Forget(b Box) {
	k.forgot = append(k.forgot, b.Name)
	delete(k.held, b.Name)
}

func keeperRig(held map[string]string) (*rig, *fakeKeeper) {
	r := newRig(nil)
	k := &fakeKeeper{held: held}
	r.x.keeper = k
	return r, k
}

var (
	isProbe  = isRemote("--abox-sudo-listing--")
	isVerify = isRemote(`exec sudo -S -p "" -v`)
	isWriter = isRemote("mkfifo")
	isReader = isRemote(`sudo -S -v -p "" <&3`)
	isWithPw = isRemote(`sudo -n -- abox`)
)

func noPasswordOnACommandLine(t *testing.T, r *rig, pw string) {
	t.Helper()
	for _, c := range r.runner.Calls() {
		if strings.Contains(c, pw) {
			t.Fatalf("the password is on a command line: %s", c)
		}
	}
}

func TestATypedPasswordIsRememberedAndAPipedOneIsNot(t *testing.T) {
	r, k := keeperRig(nil)
	r.prompt.Answers = []string{"hunter2"}
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	if len(k.remembered) != 1 || k.remembered[0] != "prod=hunter2" {
		t.Fatalf("remembered %v", k.remembered)
	}

	r, k = keeperRig(nil)
	in := pipeWith(t, "piped\n")
	r.sess.In = in
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	if len(k.remembered) != 0 {
		t.Fatalf("a piped password was remembered: %v", k.remembered)
	}
}

func TestARememberedPasswordIsCheckedThenUsedWithoutAsking(t *testing.T) {
	r, k := keeperRig(map[string]string{"prod": "hunter2"})
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	if len(r.prompt.Questions) != 0 || len(k.remembered) != 0 || len(k.forgot) != 0 {
		t.Fatalf("asked %v, remembered %v, forgot %v", r.prompt.Questions, k.remembered, k.forgot)
	}
	calls := r.runner.Recorded()
	if len(calls) != 3 || calls[1].Stdin != "hunter2\n" || calls[2].Stdin != "hunter2\n" {
		t.Fatalf("%v", r.runner.Calls())
	}
	noPasswordOnACommandLine(t, r, "hunter2")
	// ABOX_NON_INTERACTIVE asks nothing, and a remembered password still serves
	r, _ = keeperRig(map[string]string{"prod": "hunter2"})
	r.sess.Getenv = func(k string) string { return map[string]string{"ABOX_SSH_MUX": "0", "ABOX_NON_INTERACTIVE": "1"}[k] }
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
}

// A standard input that gives nothing (/dev/null, a closed pipe) is no password: the remembered one serves; with none
// remembered the command fails.
func TestAnEmptyStandardInputUsesTheRememberedPassword(t *testing.T) {
	r, k := keeperRig(map[string]string{"prod": "hunter2"})
	r.sess.In = pipeWith(t, "")
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	if calls := r.runner.Recorded(); len(calls) != 3 || calls[2].Stdin != "hunter2\n" || len(k.remembered) != 0 {
		t.Fatalf("%v, remembered %v", r.runner.Calls(), k.remembered)
	}
	r, _ = keeperRig(nil)
	r.sess.In = pipeWith(t, "")
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err == nil || !strings.Contains(err.Error(), "standard input gave none") {
		t.Fatalf("%v", err)
	}
}

func TestARememberedPasswordTheBoxRefusesIsForgottenAndAsked(t *testing.T) {
	r, k := keeperRig(map[string]string{"prod": "old"})
	r.prompt.Answers = []string{"new"}
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(func(c sys.Cmd) bool { return isVerify(c) && string(mustRead(c)) == "old\n" }).Exits(1)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	if len(k.forgot) != 1 || len(r.prompt.Questions) != 1 || len(k.remembered) != 1 || k.remembered[0] != "prod=new" {
		t.Fatalf("forgot %v, asked %v, remembered %v", k.forgot, r.prompt.Questions, k.remembered)
	}
	if !strings.Contains(r.err.String(), "no longer accepts the remembered password") {
		t.Fatalf("%q", r.err.String())
	}
}

func TestAnInteractiveVerbAsksHereAndHandsThePasswordThroughAFIFO(t *testing.T) {
	r, k := keeperRig(nil)
	r.prompt.Answers = []string{"hunter2"}
	r.runner.OnCmd(isProbe).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWriter).Exits(0)
	r.runner.OnCmd(isReader).Prints("done\n")
	req := Request{Box: prod, Verb: []string{"ext", "add"}, Args: []string{"mise"}, Mode: ModeInteractive, Root: true}
	if _, err := r.x.Exec(context.Background(), r.sess, req); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 4 || len(r.prompt.Questions) != 1 || len(k.remembered) != 1 {
		t.Fatalf("%v asked %v remembered %v", r.runner.Calls(), r.prompt.Questions, k.remembered)
	}
	writer, reader := calls[2], calls[3]
	if writer.Stdin != "hunter2\n" || !writer.Cmd.Quiet || !strings.Contains(writer.Cmd.Describe(), " -T ") {
		t.Fatalf("writer %q %s", writer.Stdin, writer.Cmd.Describe())
	}
	token := strings.Fields(remoteOf(writer))
	if !strings.Contains(reader.Cmd.Describe(), " -t ") || !strings.HasSuffix(remoteOf(reader), token[len(token)-1]+" abox ext add mise") {
		t.Fatalf("reader %s (token %s)", remoteOf(reader), token[len(token)-1])
	}
	if reader.Stdin != "" && reader.Cmd.Stdin != r.sess.In {
		t.Fatalf("the terminal session reads the terminal, not the password: %q", reader.Stdin)
	}
	if r.term.String() != "done\n" {
		t.Fatalf("%q", r.term.String())
	}
	noPasswordOnACommandLine(t, r, "hunter2")

	// the next interactive verb of the process asks nothing and probes nothing
	before := len(r.runner.Recorded())
	if _, err := r.x.Exec(context.Background(), r.sess, req); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Recorded()[before:]; len(got) != 2 || len(r.prompt.Questions) != 1 {
		t.Fatalf("%v asked %v", r.runner.Calls()[before:], r.prompt.Questions)
	}
}

func TestAnInteractiveVerbWhoseFIFOPasswordIsRefusedAsksOnce(t *testing.T) {
	r, k := keeperRig(map[string]string{"prod": "stale"})
	r.prompt.Answers = []string{"fresh"}
	r.runner.OnCmd(isProbe).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWriter).Exits(0)
	r.runner.OnCmd(isReader).Exits(exitNeedsPassword).Once()
	r.runner.OnCmd(isReader).Prints("done\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Mode: ModeInteractive, Root: true}); err != nil {
		t.Fatal(err)
	}
	if len(k.forgot) != 1 || len(r.prompt.Questions) != 1 || !strings.Contains(r.err.String(), "Type it again") {
		t.Fatalf("forgot %v asked %v err %q", k.forgot, r.prompt.Questions, r.err.String())
	}
}

func TestTheFIFOSessionsOwnExitsSayWhatFailedAndThatNothingRan(t *testing.T) {
	for _, c := range []struct {
		code  int
		words string
	}{{exitNoFIFO, "could not pass sudo's password to the terminal session"}, {exitNeedsPassword, "did not accept the password"}} {
		r, _ := keeperRig(nil)
		r.prompt.Answers = []string{"hunter2", "hunter2"}
		r.runner.OnCmd(isProbe).Exits(exitNeedsPassword)
		r.runner.OnCmd(isVerify).Exits(0)
		r.runner.OnCmd(isWriter).Exits(0)
		r.runner.OnCmd(isReader).Exits(c.code)
		_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Mode: ModeInteractive, Root: true})
		var re *RemoteError
		if !errors.As(err, &re) || re.Code != c.code || !re.NeverRan || re.Shown || !strings.Contains(re.Message, c.words) {
			t.Errorf("exit %d: %#v, want NeverRan and %q", c.code, err, c.words)
		}
	}
}

func TestAnInteractiveVerbWithNothingToAskOnLetsSudoAskOnTheBox(t *testing.T) {
	r, _ := keeperRig(nil) // no answers: no terminal here
	r.runner.OnCmd(isProbe).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote("sudo abox ext add")).Prints("done\n")
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"ext", "add"}, Mode: ModeInteractive, Root: true}); err != nil {
		t.Fatal(err)
	}
	if got := r.runner.Calls(); len(got) != 2 || !strings.HasSuffix(got[1], "-t -- admin@box.example.com sudo abox ext add") {
		t.Fatalf("%v", got)
	}
}

func TestTheFIFOScriptsKeepThePasswordOffEveryLine(t *testing.T) {
	for _, script := range []string{scriptFIFOWrite, scriptFIFORead} {
		if strings.Contains(script, "pw=") || strings.Contains(script, "read ") || strings.Contains(script, "echo") || strings.Contains(script, "printf") {
			t.Errorf("the password must never pass through a variable or a command line: %s", script)
		}
	}
	if !strings.Contains(scriptFIFOWrite, "umask 077") || !strings.Contains(scriptFIFOWrite, "timeout 10") || !strings.Contains(scriptFIFOWrite, `rm -rf "$d"`) {
		t.Errorf("the writer: private, bounded, cleaned: %s", scriptFIFOWrite)
	}
	if !strings.Contains(scriptFIFORead, `exec 3<"$d/pw"; rm -rf "$d"; sudo -S -v`) || !strings.HasSuffix(scriptFIFORead, `[ $r -eq 0 ] || exit 97; exec sudo "$@"`) {
		t.Errorf("the reader removes the FIFO before anything runs: %s", scriptFIFORead)
	}
}

func TestRememberFor(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "ABOX_SUDO_REMEMBER" {
				return v
			}
			return ""
		}
	}
	for v, want := range map[string]time.Duration{"": DefaultRemember, "0": 0, "12h": 12 * time.Hour, "30m": 30 * time.Minute, "nonsense": 0, "off": 0, "9999h": 0, "20s": 0, "500ms": 0, "1m": time.Minute} {
		got, _, _ := RememberFor(env(v), nil)
		if got != want {
			t.Errorf("ABOX_SUDO_REMEMBER=%q: %v, want %v", v, got, want)
		}
	}
	if _, _, problem := RememberFor(env("nonsense"), nil); problem == nil {
		t.Error("a bad value must be said")
	} else if !strings.Contains(problem.Error(), "from 1m to 720h,") {
		t.Errorf("the range in the words the help uses (720h, not Go's 720h0m0s): %v", problem)
	}
}

// A limit that does not parse remembers nothing and says so once, on the command that typed the password.
func TestAnInvalidLimitRemembersNothingAndSaysSoOnce(t *testing.T) {
	var limit time.Duration = -1
	k := AgentKeeper{Agent: sudoagent.Agent{}, Limit: func() (time.Duration, error) {
		d, _, problem := RememberFor(func(k string) string {
			if k == "ABOX_SUDO_REMEMBER" {
				return "off"
			}
			return ""
		}, nil)
		limit = d
		return d, problem
	}}
	if err := k.Remember(prod, secret.FromString("hunter2")); err == nil || limit != 0 {
		t.Fatalf("an invalid limit: %v, limit %v", err, limit)
	}

	r, fk := keeperRig(nil)
	fk.problem = errors.New(`ABOX_SUDO_REMEMBER: "off" is not a valid time`)
	r.prompt.Answers = []string{"hunter2", "hunter2"}
	r.runner.OnCmd(isRemote("exit 98")).Exits(exitNeedsPassword)
	r.runner.OnCmd(isVerify).Exits(0)
	r.runner.OnCmd(isWithPw).Prints("paused\n")
	for range 2 {
		clear(r.x.passwords) // this process's copy is gone
		if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Verb: []string{"pause"}, Mode: ModePassthrough, Root: true}); err != nil {
			t.Fatal(err)
		}
	}
	if len(fk.remembered) != 0 {
		t.Fatalf("remembered %v", fk.remembered)
	}
	if got := strings.Count(r.err.String(), "not remembered"); got != 1 {
		t.Fatalf("the warning was said %d times: %q", got, r.err.String())
	}
}

// pipeWith is a standard input that is a pipe (not a terminal) holding text.
func pipeWith(t *testing.T, text string) *os.File {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wr.WriteString(text); err != nil {
		t.Fatal(err)
	}
	_ = wr.Close()
	t.Cleanup(func() { _ = rd.Close() })
	return rd
}

func mustRead(c sys.Cmd) []byte {
	if c.Stdin == nil {
		return nil
	}
	b, _ := io.ReadAll(c.Stdin)
	return b
}
