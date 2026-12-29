package deploy_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (w *world) makeDefault(t *testing.T, name string) {
	t.Helper()
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(w.cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.SetDefault(name); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
}

// the box's upgrade ends with its own hint, `sudo abox doctor`
func (w *world) upgradeHints() {
	r := w.h.Runner
	r.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(last(c), `exec sudo -n abox`) && strings.Contains(last(c), "--dry-run")
	}).Prints("upgrade plan: then sudo abox doctor\n")
	r.OnCmd(ssh(`exec sudo -n abox`)).Prints("Next: sudo abox doctor\n")
}

// oneNext: the box's `Next:` line, in this machine's form, is the only one (the client says no next of its own).
func oneNext(t *testing.T, out, want string) {
	t.Helper()
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.ToLower(l), "next:") {
			n++
		}
	}
	if n != 1 || !strings.Contains(out, want+"\n") {
		t.Errorf("%d next lines, want one %q: %q", n, want, out)
	}
}

func noBoxHint(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "sudo abox") {
		t.Fatalf("a box hint was relayed as it is: %q", out)
	}
}

func TestUpdateOnTheDefaultBoxHintsTheShortForm(t *testing.T) {
	w := newWorld(t, myBox)
	w.makeDefault(t, "my-box")
	w.withUpdate(t)
	w.releaseTree(t, true)
	w.boxIs(ubuntu + "abox=0.43.1\n")
	w.staged()
	w.upgradeHints()
	w.cleaned()
	if code := w.run("update", "--version", "0.44.1", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if strings.Contains(out, "-b my-box") {
		t.Fatalf("%q", out)
	}
	oneNext(t, out, "Next: abox doctor")
	noBoxHint(t, out+w.h.Err.String())
}

func TestUpgradeOnAnotherBoxHintsItsName(t *testing.T) {
	w := newWorld(t, myBox)
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeHints()
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if !strings.Contains(out, "upgrade plan: then abox -b my-box doctor") {
		t.Fatalf("%q", out)
	}
	oneNext(t, out, "Next: abox -b my-box doctor")
	noBoxHint(t, out+w.h.Err.String())
}

func TestUpgradeOnTheDefaultBoxHintsTheShortForm(t *testing.T) {
	w := newWorld(t, myBox)
	w.makeDefault(t, "my-box")
	w.boxIs(ubuntu + "abox=0.4.0\n")
	w.staged()
	w.upgradeHints()
	w.cleaned()
	if code := w.run("-b", "my-box", "upgrade", "--source", w.source, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if strings.Contains(out, "-b my-box") {
		t.Fatalf("%q", out)
	}
	oneNext(t, out, "Next: abox doctor")
	noBoxHint(t, out+w.h.Err.String())
}

// The first box becomes the default: the installer's hints and the ending are `abox VERB`.
func TestInstallOfTheDefaultBoxHintsTheShortForm(t *testing.T) {
	w := newWorld(t)
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("installed: check it with sudo abox doctor\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if !strings.Contains(out, "check it with abox doctor") || !strings.Contains(out, "abox doctor ") || !strings.Contains(out, "abox web ") || strings.Contains(out, "-b my-box") {
		t.Fatalf("%q", out)
	}
	noBoxHint(t, out+w.h.Err.String())
}

func TestInstallOfAnotherBoxHintsItsName(t *testing.T) {
	w := newWorld(t, remote.Box{Name: "home", Dest: "admin@home.local"})
	w.makeDefault(t, "home")
	w.boxIs(ubuntu)
	w.staged()
	w.h.Runner.OnCmd(ssh("install.sh")).Prints("installed: check it with sudo abox doctor\n")
	w.cleaned()
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	out := w.h.Out.String()
	if !strings.Contains(out, "check it with abox -b my-box doctor") || !strings.Contains(out, "abox -b my-box doctor ") || !strings.Contains(out, "abox -b my-box web ") {
		t.Fatalf("%q", out)
	}
	noBoxHint(t, out+w.h.Err.String())
}

// The repositories' wizard after an install names the box just installed in its own hints.
func TestTheWizardsHintsNameTheInstalledBox(t *testing.T) {
	for def, want := range map[string]string{"home": "abox -b my-box repos add\n", "": "abox repos add\n"} {
		w := newWorld(t)
		if def != "" {
			w = newWorld(t, remote.Box{Name: def, Dest: "admin@home.local"})
			w.makeDefault(t, def)
		}
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh("install.sh"))
		w.cleaned()
		w.h.Runner.OnCmd(ssh("repos list")).Prints(`{"repos":[]}`)
		w.h.Runner.On("/usr/local/bin/abox").Exits(1)
		w.h.Env.Executable = func() (string, error) { return "/usr/local/bin/abox", nil }
		w.h.Prompt.Answers = []string{"y", "n"}
		if code := w.run("install", "admin@my-box.example", "--source", w.source, "-v"); code != 0 {
			t.Fatalf("default %q: exit %d: %s", def, code, w.h.Err.String())
		}
		out, errs := w.h.Out.String(), w.h.Err.String()
		if !strings.Contains(out, "Add one later with "+want) || !strings.Contains(errs, "Try again with "+want) {
			t.Errorf("default %q: out %q err %q", def, out, errs)
		}
		// sudo's password is asked by this client: only the installer asks on the box's terminal
		if !strings.Contains(out, "running the installer on admin@my-box.example as root. It asks its questions on the box's terminal\n") {
			t.Errorf("-v: %q", out)
		}
	}
}

// The deploy flow's own texts use the default box's short form.
func TestTheDeployTextsOfTheDefaultBoxAreTheShortForm(t *testing.T) {
	w := newWorld(t, myBox)
	w.makeDefault(t, "my-box")
	w.boxIs(ubuntu + "abox=0.43.1\n")
	if code := w.run("install", "admin@my-box.example", "--source", w.source, "--non-interactive"); code == 0 ||
		!strings.Contains(w.h.Err.String(), "Upgrade it with abox upgrade") || strings.Contains(w.h.Err.String(), "-b my-box") {
		t.Fatalf("installed: exit %d %q", code, w.h.Err.String())
	}
}
