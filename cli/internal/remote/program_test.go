package remote

import (
	"context"
	"strings"
	"testing"
)

func TestAProgramRunsInPlaceOfAbox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("printed\n")
	out, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Program: []string{"sh", "-c", "echo hi", "sh"}, Args: []string{"a b"}, Mode: ModeCapture})
	if err != nil || string(out.Stdout) != "printed\n" || r.out.Len() != 0 {
		t.Fatalf("%q %v out=%q", out.Stdout, err, r.out.String())
	}
	want := sshHead + "-T -- admin@box.example.com sh -c 'echo hi' sh 'a b'"
	if got := r.runner.Calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("got  %v\nwant %s", got, want)
	}
	if strings.Contains(r.runner.Calls()[0], "--json") || strings.Contains(r.runner.Calls()[0], "abox") {
		t.Fatalf("a captured program is neither abox nor asked for JSON: %s", r.runner.Calls()[0])
	}
}

func TestACapturedProgramThatFailsIsExplainedLikeAnyCommand(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Exits(255).Complains("ssh: connect to host box.example.com port 22: Connection refused\n")
	_, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Program: []string{"uname"}, Mode: ModeCapture})
	if err == nil || !strings.Contains(err.Error(), "could not reach prod") {
		t.Fatalf("%v", err)
	}
}

func TestARootProgramAsksSudoForItselfAndNotForAbox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("installed\n")
	program := []string{"bash", "/tmp/abox-src.Xy12/install.sh"}
	if _, err := r.x.Exec(context.Background(), r.sess, Request{Box: prod, Program: program, Args: []string{"--admin-user", "admin"}, Mode: ModePassthrough, Root: true}); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 1 {
		t.Fatalf("%v", r.runner.Calls())
	}
	cmd := remoteOf(calls[0])
	if !strings.Contains(cmd, `exec sudo -n "$@"`) || strings.Contains(cmd, "-l abox") || !strings.HasSuffix(cmd, " sh bash /tmp/abox-src.Xy12/install.sh --admin-user admin") {
		t.Fatalf("%s", cmd)
	}
}

func TestARootProgramThatNeedsAPasswordKeepsTheStreamOrder(t *testing.T) {
	r := newRig(nil)
	r.prompt.Answers = []string{"pw"}
	r.runner.OnCmd(isRemote(`exit 97`)).Exits(exitNeedsPassword)
	r.runner.OnCmd(isRemote(`sudo -S -p "" -v`)).Exits(0)
	r.runner.OnCmd(isRemote(`sudo -n -- "$@"`)).Prints("done\n")
	req := Request{Box: prod, Program: []string{"bash", "/tmp/d/install.sh"}, Mode: ModePassthrough, Root: true, Stdin: strings.NewReader("DATA")}
	if _, err := r.x.Exec(context.Background(), r.sess, req); err != nil {
		t.Fatal(err)
	}
	calls := r.runner.Recorded()
	if len(calls) != 3 || calls[0].Stdin != "" || calls[1].Stdin != "pw\n" || calls[2].Stdin != "pw\nDATA" {
		t.Fatalf("%v stdin %q/%q/%q", r.runner.Calls(), calls[0].Stdin, calls[1].Stdin, calls[2].Stdin)
	}
	if !strings.HasSuffix(remoteOf(calls[2]), " sh bash /tmp/d/install.sh") {
		t.Fatalf("%s", remoteOf(calls[2]))
	}
}

func TestAnInteractiveProgramGetsTheTerminalAndSudoAsksOnTheBox(t *testing.T) {
	r := newRig(nil)
	r.runner.OnCmd(anySSH).Prints("installer output\n")
	req := Request{Box: prod, Program: []string{"bash", "/tmp/abox-src.Xy12/install.sh"}, Args: []string{"--admin-user", "admin", "--repos", "a/b,c/d"}, Mode: ModeInteractive, Root: true}
	if _, err := r.x.Exec(context.Background(), r.sess, req); err != nil {
		t.Fatal(err)
	}
	// sudo is asked first (no terminal) whether it needs a password: it does not here, so it runs on the terminal
	want := sshHead + "-o LogLevel=ERROR -t -- admin@box.example.com sudo bash /tmp/abox-src.Xy12/install.sh --admin-user admin --repos a/b,c/d"
	if got := r.runner.Calls(); len(got) != 2 || !strings.Contains(got[0], " -T ") || !strings.Contains(got[0], "sudo -n true") || got[1] != want {
		t.Fatalf("got %v\nwant %s", got, want)
	}
	if r.term.String() != "installer output\n" || len(r.prompt.Questions) != 0 {
		t.Fatalf("term %q, questions %v: sudo and the installer ask on the box", r.term.String(), r.prompt.Questions)
	}
}
