package client_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
)

// A limit that does not parse names its source in one level of parentheses (it once read "remembered for 48h (the
// default (ABOX_SUDO_REMEMBER is not valid))").
func TestRememberNamesABadLimitWithoutNestedParentheses(t *testing.T) {
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "XDG_RUNTIME_DIR": t.TempDir(),
		"ABOX_SUDO_REMEMBER": "forever"})
	reg := cli.NewRegistry()
	client.RegisterSudo(reg)
	if code := h.Run(reg, "remember"); code != 0 {
		t.Fatalf("remember: %d %q", code, h.Err.String())
	}
	out := h.Out.String()
	if want := "A typed sudo password is used for its command only (ABOX_SUDO_REMEMBER is not valid).\n"; !strings.Contains(out, want) {
		t.Fatalf("got %q, want the line %q", out, want)
	}
	for _, line := range strings.Split(out, "\n") {
		depth := 0
		for _, r := range line {
			switch r {
			case '(':
				if depth++; depth > 1 {
					t.Fatalf("nested parentheses: %q", line)
				}
			case ')':
				depth--
			}
		}
	}
}
