package deploy_test

import (
	"strings"
	"testing"
)

// Without a terminal on the box (--non-interactive), a client whose standard error is a terminal draws the box's
// spinner (--client-term: the box relays it) and prints its step lines; -v reaches the installer. With ssh -t the box
// draws its own: no --client-term.
func TestTheInstallersStepsAreDrawnHere(t *testing.T) {
	w := newWorld(t)
	w.h.Env.ErrTTY = true
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("✓ Accounts · abox, abox-agent, abox-web (0.4 s)\n").
		Complains("\x1eabox-progress start Host packages\n\x1eabox-progress stop\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive", "-v"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := last(w.call("install").Cmd); !strings.HasSuffix(got, "install.sh --admin-user admin --non-interactive -v --client-term") {
		t.Errorf("the installer's words: %s", got)
	}
	out, errs := w.h.Out.String(), w.h.Err.String()
	if !strings.Contains(out, "✓ Accounts · abox, abox-agent, abox-web (0.4 s)\n") || !strings.Contains(errs, "Host packages") ||
		strings.Contains(errs, "abox-progress") {
		t.Errorf("out %q err %q", out, errs)
	}

	w = newWorld(t)
	w.h.Env.ErrTTY = true
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "-v", "--repos", "a/b"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if got := w.call("install").Cmd.Describe(); !strings.HasSuffix(got, "install.sh --admin-user admin --repos a/b -v") {
		t.Errorf("over ssh -t: %s", got)
	}
}

// The client's own lines are steps: the box checked (its platform), the tree sent; the installer's line and the
// tree's are details, shown with -v.
func TestTheClientsInstallLinesAreSteps(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if !strings.HasPrefix(out, "✓ Checked admin@my-box.example · ubuntu 24.04, amd64, systemd: no abox yet\n✓ Sent abox 0.5.0 (") ||
		strings.Contains(out, "running the installer") || w.h.Err.String() != "" {
		t.Errorf("out %q err %q", out, w.h.Err.String())
	}
	if !strings.Contains(out, "abox 0.5.0 is installed on my-box (ssh admin@my-box.example), registered as my-box\nnext:\n") {
		t.Errorf("the summary: %q", out)
	}
	w = newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh"))
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive", "-v"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if !strings.Contains(w.h.Out.String(), "running the installer on admin@my-box.example as root, without questions\n") {
		t.Errorf("-v: %q", w.h.Out.String())
	}
}
