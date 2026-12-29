package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// harness.signin runs an installed harness's auth.status as the agents with no terminal, as `abox WORD
// status` does, and answers what it printed, masked and capped, with its exit code and the sealed key that wins over a
// sign-in. A harness with no sign-in of its own runs nothing; a word that is no harness, or one not installed, is refused.
func TestHarnessSigninAnswersTheHarnesssOwnStatusMasked(t *testing.T) {
	t.Parallel()
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "claude-auth")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ran []sys.Cmd
	w := newModelWorldWith(t, map[string]string{"ABOX_SRC": src, "ABOX_TEST_HARNESS_AUTH_BIN": bin}, func(r *systest.FakeRunner) {
		r.On("systemctl")
		r.On("setsid").Responds(func(c sys.Cmd) sys.Result {
			ran = append(ran, c)
			return sys.Result{Stdout: []byte(`{"loggedIn": true, "authMethod": "claude.ai", "email": "dev@example.com", "token": "sk-ant-oat01-` +
				strings.Repeat("A", 44) + `"}` + "\n"), Stderr: []byte("note\n")}
		})
	})
	w.installed(`"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) +
		`,"claude-code":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))))

	a, line := w.ask("harness.signin", `{"id":"claude-code"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	s := a.Result.(*HarnessSignin)
	if s.ID != "claude-code" || s.Name != "Claude" || !s.Signin || s.Exit != 0 || s.Sealed != "" || s.Truncated {
		t.Errorf("the answer: %s", line)
	}
	if strings.Contains(line, "sk-ant-") || !strings.Contains(s.Output, `"loggedIn": true`) || !strings.Contains(s.Output, "dev@example.com") ||
		!strings.HasSuffix(s.Output, "note\n") {
		t.Errorf("the output, masked: %q", s.Output)
	}
	if len(ran) != 1 || ran[0].Stdin == nil || ran[0].Timeout == 0 || !strings.Contains(strings.Join(ran[0].Args, " "), "runuser -u ") ||
		ran[0].Args[len(ran[0].Args)-1] != "status" {
		t.Errorf("the run: %+v", ran)
	}

	// a sealed Anthropic key wins over a sign-in: named, never read
	store := filepath.Join(w.root, "etc", "credstore.encrypted")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "abox-provider-anthropic.cred"), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("harness.signin", `{"id":"claude-code"}`); !a.OK || a.Result.(*HarnessSignin).Sealed != "provider_anthropic" {
		t.Errorf("the sealed key: %s", line)
	}

	// OpenCode has no sign-in of its own: nothing runs
	if a, line := w.ask("harness.signin", `{"id":"opencode"}`); !a.OK || a.Result.(*HarnessSignin).Signin || a.Result.(*HarnessSignin).Output != "" || len(ran) != 2 {
		t.Errorf("OpenCode: %s (%d runs)", line, len(ran))
	}
	for args, detail := range map[string]string{
		`{"id":"Nope!"}`:  `"Nope!" is not a harness id`,
		`{"id":""}`:       `"" is not a harness id`,
		`{"id":"docker"}`: `"docker" is not a harness id`,
	} {
		if a, line := w.ask("harness.signin", args); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("%s: %s", args, line)
		}
	}
	if a, line := w.ask("harness.signin", `{"id":"claude-code","what":1}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("an unknown key: %s", line)
	}
}

// A harness the box does not hold is named so, and its status does not run.
func TestHarnessSigninRefusesAHarnessNotInstalled(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed(`"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))))
	if a, line := w.ask("harness.signin", `{"id":"claude-code"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "claude-code is not installed. Run sudo abox ext add claude-code" {
		t.Errorf("%s", line)
	}
}

// The answer keeps at most SigninOutputMax bytes, cut on a character's start.
func TestCapTextCutsOnACharacter(t *testing.T) {
	t.Parallel()
	s := strings.Repeat("a", 3) + "é"
	if got, cut := capText(s, 4); got != "aaa" || !cut {
		t.Errorf("%q %v", got, cut)
	}
	if got, cut := capText(s, 5); got != s || cut {
		t.Errorf("%q %v", got, cut)
	}
}
