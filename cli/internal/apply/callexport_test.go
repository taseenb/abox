package apply

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// One Host per Box: the same question asked twice starts Node once; a clone keeps the answers but shares nothing.
func TestCallExportAsksOncePerQuestion(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	f := &systest.FakeRunner{}
	runs := 0
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" && c.Args[2] == "smoke" }).
		Responds(func(sys.Cmd) sys.Result { runs++; return sys.Result{Stdout: []byte(`{"result":{"problems":[]}}`)} })
	w.b.S.Runner = f
	for i := 0; i < 3; i++ {
		out, err := w.b.CallExport(w.b.ctx(), "opencode", "smoke", []byte(`{"a":1}`), 0)
		if err != nil || !strings.Contains(string(out), "problems") {
			t.Fatalf("%s %v", out, err)
		}
	}
	if _, err := w.b.Clone().CallExport(w.b.ctx(), "opencode", "smoke", []byte(`{"a":1}`), 0); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Errorf("ran %d times", runs)
	}
}

// funcRunner: an uncomparable Runner like the installer's: the Box's Host check must not compare it (that panicked).
type funcRunner struct {
	sys.Runner
	env func() []string
}

func TestCallExportTakesAnUncomparableRunner(t *testing.T) {
	w, _ := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	f := &systest.FakeRunner{}
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 3 && c.Args[1] == "export" }).
		Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(`{"result":{"problems":[]}}`)} })
	w.b.S.Runner = funcRunner{Runner: f, env: func() []string { return nil }}
	for i := 0; i < 2; i++ {
		if _, err := w.b.CallExport(w.b.ctx(), "opencode", "smoke", []byte(`{}`), 0); err != nil {
			t.Fatal(err)
		}
	}
}
