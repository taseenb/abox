package sys

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTTYPrompterWithoutATerminalSaysSo(t *testing.T) {
	regular := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{filepath.Join(t.TempDir(), "no-such-device"), regular, os.DevNull} {
		p := TTYPrompter{Device: device}
		if _, err := p.Ask("name? "); !errors.Is(err, ErrNoTerminal) {
			t.Errorf("Ask on %s: %v", device, err)
		}
		if _, err := p.Password("password: "); !errors.Is(err, ErrNoTerminal) {
			t.Errorf("Password on %s: %v", device, err)
		}
	}
}

func TestReadSecretLineHandlesTheKeysAPersonPresses(t *testing.T) {
	for _, c := range []struct {
		name  string
		input string
		want  string
		err   error
	}{
		{"enter ends the line", "hunter2\r", "hunter2", nil},
		{"a newline ends it too", "hunter2\n", "hunter2", nil},
		{"only the first line is taken", "one\rtwo\r", "one", nil},
		{"backspace removes a byte", "abc\x7fd\r", "abd", nil},
		{"the old backspace key too", "abc\bd\r", "abd", nil},
		{"backspace removes a whole character", "ab\xc3\xbc\x7fc\r", "abc", nil},
		{"backspace on nothing is harmless", "\x7f\x7fa\r", "a", nil},
		{"ctrl-u clears the line", "abc\x15de\r", "de", nil},
		{"ctrl-c is an interruption", "ab\x03", "", ErrInterrupted},
		{"ctrl-c first is an interruption", "\x03", "", ErrInterrupted},
		{"ctrl-d on an empty line gives no password", "\x04", "", ErrNoInput},
		{"ctrl-d after typing is ignored", "ab\x04c\r", "abc", nil},
		{"other control characters are ignored", "a\x01\x1bb\r", "ab", nil},
		{"an empty line is an empty password", "\r", "", nil},
		{"the end of input on an empty line gives no password", "", "", ErrNoInput},
		{"the end of input after typing keeps what was typed", "abc", "abc", nil},
	} {
		got, err := readSecretLine(strings.NewReader(c.input))
		if !errors.Is(err, c.err) || string(got) != c.want {
			t.Errorf("%s: got %q, %v; want %q, %v", c.name, got, err, c.want, c.err)
		}
	}
}

// Under ABOX_TEST=1 each question takes the next line of ABOX_TEST_PROMPTS; an empty file is no terminal.
func TestScriptedPrompts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompts")
	if err := os.WriteFile(path, []byte("tok-1\nmodel/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var errOut strings.Builder
	env := map[string]string{"ABOX_TEST": "1", "ABOX_TEST_PROMPTS": path}
	p := PrompterFromEnv(func(k string) string { return env[k] }, &errOut, OSFS{})
	pw, err := p.Password("GitHub token: ")
	if err != nil || string(pw.Reveal()) != "tok-1" {
		t.Fatalf("%v", err)
	}
	if left, _ := os.ReadFile(path); string(left) != "model/x\n" {
		t.Fatalf("the answer was not consumed: %q", left)
	}
	if a, err := p.Ask("Default model: "); err != nil || a != "model/x" {
		t.Fatalf("%q %v", a, err)
	}
	if _, err := p.Ask("Small model: "); !errors.Is(err, ErrNoTerminal) {
		t.Fatalf("an empty script is no terminal: %v", err)
	}
	if errOut.String() != "GitHub token: \nDefault model: \nSmall model: \n" || strings.Contains(errOut.String(), "tok-1") {
		t.Errorf("stderr %q", errOut.String())
	}
	if !PromptAvailable(func(k string) string { return env[k] }, p) {
		t.Error("a script is someone to ask")
	}
	env["ABOX_NON_INTERACTIVE"] = "1"
	if PromptAvailable(func(k string) string { return env[k] }, p) {
		t.Error("--non-interactive asks nobody")
	}
	if _, ok := PrompterFromEnv(func(k string) string { return map[string]string{"ABOX_TEST_PROMPTS": path}[k] }, &errOut, OSFS{}).(TTYPrompter); !ok {
		t.Error("ABOX_TEST_PROMPTS without ABOX_TEST=1 must not script anything")
	}
	if PromptAvailable(func(string) string { return "" }, NoPrompt{}) {
		t.Error("no terminal")
	}
}
