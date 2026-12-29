package ops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// gitServesWithOption serves outside-hello 2.0.0 with an option greeting that has no default.
func (w *credWorld) gitServesWithOption(commit string) {
	v2 := fixtureDir(w.t, "outside-hello-v2")
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "clone") }).Responds(func(c sys.Cmd) sys.Result {
		work := c.Args[len(c.Args)-1]
		err := os.CopyFS(work, os.DirFS(v2))
		var m map[string]any
		var data []byte
		if err == nil {
			data, err = os.ReadFile(filepath.Join(work, "extension.json"))
		}
		if err == nil {
			err = json.Unmarshal(data, &m)
		}
		if err == nil {
			m["options"] = map[string]any{"greeting": map[string]any{"type": "string", "description": "The greeting it prints."}}
			data, err = json.Marshal(m)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(work, "extension.json"), data, 0o644)
		}
		if err != nil {
			return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
		}
		return sys.Result{}
	})
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "rev-parse") }).Prints(commit + "\n")
}

// ext.stage takes options as ext.add does: the consent names the options to fill, the plan and the apply take them.
func TestAStageTakesTheManifestsOptions(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	w.gitServesWithOption(strings.Repeat("cd", 20))

	p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0"}`)
	if c := p.Consent; c == nil || len(c.Options) != 1 || c.Options[0].Name != "greeting" || c.Options[0].Type != "string" || c.Options[0].Description == "" {
		t.Fatalf("the options to fill: %+v", p.Consent)
	}
	p = w.stagePlan(`{"url":"` + helloURL + `@v2.0.0","options":{"greeting":"hi"}}`)
	if c := p.Consent; c == nil || !c.OK || len(c.Options) != 0 || c.Plan == nil || !c.Plan.Valid || p.Digest == "" {
		t.Fatalf("the plan with options: %+v", p.Consent)
	}
	// the apply without them is not its plan
	if a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`"}`); a.OK || !strings.Contains(line, "Plan it again") {
		t.Fatalf("an apply without the plan's options: %s", line)
	}
	p = w.stagePlan(`{"url":"` + helloURL + `@v2.0.0","options":{"greeting":"hi"}}`)
	a, line := w.ask("ext.stage", `{"id":"`+helloID+`","step":"apply","digest":"`+p.Digest+`","options":{"greeting":"hi"}}`)
	if !a.OK || !a.Result.(*ConfigApplied).Applied || len(f.sources) != 1 {
		t.Fatalf("apply: %s", line)
	}
	if text := w.adminText(); !strings.Contains(text, `"greeting": "hi"`) {
		t.Errorf("the admin's file: %s", text)
	}
	// the decode is ext.add's
	if a, line := w.ask("ext.stage", `{"url":"`+helloURL+`","step":"plan","options":["hi"]}`); a.OK || !strings.Contains(line, "options is an object") {
		t.Errorf("options not an object: %s", line)
	}
	if p := w.stagePlan(`{"url":"` + helloURL + `@v2.0.0","options":{"nope":1}}`); p.Consent == nil || (p.Consent.Plan != nil && p.Consent.Plan.Valid) || p.Digest != "" {
		t.Errorf("an unknown option: %+v", p.Consent)
	}
}
