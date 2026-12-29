package creds

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// keys gives one byte at a time after a pause, as a person types; the terminal then stays open.
type keys struct {
	data []byte
	at   int
}

func (k *keys) Read(p []byte) (int, error) {
	if k.at >= len(k.data) {
		select {}
	}
	time.Sleep(30 * time.Millisecond)
	p[0] = k.data[k.at]
	k.at++
	return 1, nil
}

// On a terminal install's wizard is abox model's picker; the choice is the seed.
func TestTheInstallWizardIsThePicker(t *testing.T) {
	root := t.TempDir()
	clitest.ActiveHarness(t, root, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service")
	main := filepath.Join(root, "opt", "abox", "extensions", "claude-code", "main.ts")
	if err := os.MkdirAll(filepath.Dir(main), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte("export const catalog = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	parent := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "NO_COLOR": "1"})
	// the catalog answers slower than the keys come: the keys typed after Enter wait for its choice (once they landed
	// in the search, the choice was lost and the terminal waited for keys that never came)
	answer := `{"result":{"providers":[{"id":"anthropic","name":"Anthropic","key":{"env":["ANTHROPIC_API_KEY"],"sealed":false},"custom":false}],` +
		`"models":[{"provider":"anthropic","id":"claude-haiku-5-5","name":"Haiku","price":{"input":0.1,"output":0.5}}],"next":null}}` + "\n"
	parent.Runner.OnCmd(func(c sys.Cmd) bool { return slices.Contains(c.Args, "catalog") }).Responds(func(sys.Cmd) sys.Result {
		time.Sleep(150 * time.Millisecond)
		return sys.Result{Stdout: []byte(answer)}
	})
	parent.Env.InTTY, parent.Env.OutTTY = true, true
	parent.Env.In = &keys{data: []byte("\rhaiku\rs\r")}
	var screen strings.Builder
	parent.Env.TermOut = &screen
	ctx, cancel := context.WithTimeout(context.Background(), hangBound)
	defer cancel()
	c := apply.CredCall{Ctx: ctx, S: parent.Env.Session, Exe: "/opt/abox/bin/abox"}
	model, small, err := Installer{Env: &parent.Env.Env}.Models(c, "", "", false)
	if err != nil || model != "anthropic/claude-haiku-5-5" || small != "" {
		t.Errorf("model %q small %q err %v\n%s", model, small, err, screen.String())
	}
	if !strings.Contains(screen.String(), "abox models · Claude") || !strings.Contains(screen.String(), "Search for default: ") {
		t.Errorf("not the model view:\n%s", screen.String())
	}
	// its intro is above it, on its terminal: the installer's own streams are its details
	if !strings.HasPrefix(screen.String(), "\nModels. abox runs its agents on a model you choose") || strings.Contains(parent.Err.String(), "Models.") {
		t.Errorf("the intro: screen %q, stderr %q", screen.String()[:min(80, screen.Len())], parent.Err.String())
	}
}

// Without a terminal for the picker but with one to ask on, the questions are lines, the intro with the first, where
// they are asked (the installer's own streams are its details).
func TestTheInstallWizardsLinesCarryTheIntro(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	parent := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	var details strings.Builder
	s := parent.Env.Session
	s.Err, s.Out = &details, &details
	asked := &systest.FakePrompter{Answers: []string{""}}
	c := apply.CredCall{Ctx: context.Background(), S: s, Exe: "/opt/abox/bin/abox"}
	model, small := "", ""
	err := Installer{Env: &parent.Env.Env}.run(c, nil, nil, func(w *World) error {
		w.seedModel, w.seedSmall, w.e.Prompt = &model, &small, asked
		return w.chooseModels(false)
	})
	if err != nil || model != "" || len(asked.Questions) != 1 {
		t.Fatalf("%q %v %q", model, err, asked.Questions)
	}
	q := asked.Questions[0]
	if !strings.HasPrefix(q, "\nModels. abox runs its agents") || !strings.Contains(q, "Write a model as provider/model") ||
		!strings.HasSuffix(q, "\nWhich model is the default (Enter to skip)? ") || strings.Contains(details.String(), "Models.") {
		t.Errorf("asked %q; the details %q", q, details.String())
	}
}

// hangBound: the test ends at this bound only when a bug leaves its fake terminal waiting. Under the battery's load
// 20 s cancelled tests that pass, so the bound is a minute and a half.
const hangBound = 90 * time.Second
