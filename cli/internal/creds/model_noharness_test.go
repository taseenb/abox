package creds

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

const noHarnessConfig = `{"schema_version":4,"admin_user":"tester","repos":[],"limits":{},"extensions":{"github":{}}}` + "\n"

// A model is the harness's option: on a configuration with no harness, editModel refuses, names the harnesses to add
// first, and makes no extension for the model.
func TestEditModelWithNoHarnessRefuses(t *testing.T) {
	for _, kind := range []string{"default", "small", "abox", "role build"} {
		var errOut bytes.Buffer
		out, _, err := editModel([]byte(noHarnessConfig), "config.json", "", kind, "anthropic/claude-sonnet-5-5", &errOut)
		if err == nil || out != nil {
			t.Fatalf("%s: edited with no harness: %s", kind, out)
		}
		if want := "This box has no harness, so no model can be set. Run sudo abox ext add "; !strings.HasPrefix(err.Error(), want) ||
			!strings.Contains(err.Error(), "sudo abox ext add opencode") || !strings.Contains(err.Error(), "sudo abox ext add claude-code") {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if out, _, err := editModel([]byte(strings.Replace(noHarnessConfig, `"github":{}`, `"github":{},"opencode":{}`, 1)),
		"config.json", "", "default", "anthropic/claude-sonnet-5-5", &bytes.Buffer{}); err != nil || !strings.Contains(string(out), `"opencode": {`) {
		t.Fatalf("with a harness: %v\n%s", err, out)
	}
}

// abox model set (and the web's model.set, which runs it) on a box with no harness refuses before any test of the
// model and leaves the admin's configuration as it was.
func TestModelSetWithNoHarnessRefusesAndWritesNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "abox", "config.json"), []byte(noHarnessConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	admin := filepath.Join(home, ".abox", "config.json")
	if err := os.MkdirAll(filepath.Dir(admin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(admin, []byte(noHarnessConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Runner.On("id").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte("tester\n")} })
	h.Runner.On("getent").Responds(func(c sys.Cmd) sys.Result {
		if c.Args[0] == "passwd" {
			return sys.Result{Stdout: []byte("tester:x:1000:1000::" + home + ":/bin/sh\n")}
		}
		return sys.Result{ExitCode: 2}
	})
	e := &h.Env.Env
	p, err := e.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(context.Background(), e, p)
	for _, c := range []struct {
		kind, ref string
		r         ModelRequest
	}{{"default", "anthropic/claude-sonnet-5-5", ModelRequest{}}, {"small", "anthropic/claude-sonnet-5-5", ModelRequest{NoTest: true}},
		{"small", "", ModelRequest{Clear: true}}} {
		r := c.r
		err := w.SetModel(c.kind, c.ref, r)
		if err == nil || !strings.HasPrefix(err.Error(), "This box has no harness, so no model can be set.") {
			t.Fatalf("%+v: %v\n%s%s", r, err, h.Out.String(), h.Err.String())
		}
		// the plan's edit (model set's and the web's first step) refuses the same, before the harness's catalog is asked
		if _, _, _, err := w.ModelEdit(c.kind, c.ref, r.Clear, true); err == nil || !strings.HasPrefix(err.Error(), "This box has no harness, so no model can be set.") {
			t.Fatalf("the plan %+v: %v", r, err)
		}
	}
	if data, _ := os.ReadFile(admin); string(data) != noHarnessConfig {
		t.Fatalf("the admin's configuration changed:\n%s", data)
	}
	if len(h.Prompt.Questions) != 0 {
		t.Fatalf("asked %q", h.Prompt.Questions)
	}
}

// editModel for a harness beside the default writes that harness's models and leaves the default's; a
// harness the file does not hold is refused naming its ext add, nothing written.
func TestEditModelOfAnotherHarness(t *testing.T) {
	two := `{"schema_version":4,"admin_user":"tester","harness":"opencode","repos":[],"limits":{},` +
		`"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash"}},"claude-code":{}}}` + "\n"
	out, key, err := editModel([]byte(two), "config.json", "claude-code", "default", "anthropic/claude-sonnet-5-5", &bytes.Buffer{})
	if err != nil || key != "default" {
		t.Fatalf("Claude's default: %v (%s)", err, key)
	}
	if !strings.Contains(string(out), `"claude-code": {
      "models": {
        "default": "anthropic/claude-sonnet-5-5"`) || !strings.Contains(string(out), `"default": "deepseek/deepseek-flash"`) {
		t.Errorf("the file:\n%s", out)
	}
	one := strings.Replace(two, `,"claude-code":{}`, "", 1)
	if out, _, err := editModel([]byte(one), "config.json", "claude-code", "default", "anthropic/claude-sonnet-5-5", &bytes.Buffer{}); err == nil ||
		err.Error() != "claude-code is not installed. Run sudo abox ext add claude-code" || out != nil {
		t.Errorf("a harness not held: %v\n%s", err, out)
	}
}
