package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

func init() { tuiUnitSuffix = func() string { return "5e55a0e1" } }

func TestEachTUIRunsInAUnitUnderThePersonsPrefix(t *testing.T) {
	srv := Server{URL: box.DevHarnessURL(), PasswordPath: "/run/abox/dev-opencode/password"}
	for want, argv := range map[string][]string{
		"--unit=abox-dev-session-opencode-5e55a0e1.service":    TUI(&srv, TUISpec{ID: "opencode", Dev: dev}, "/w", nil, Term{}).Args,
		"--unit=abox-dev-session-claude-code-5e55a0e1.service": TUI(nil, TUISpec{ID: "claude-code", Dev: dev}, "/w", nil, Term{}).Args,
	} {
		if !slices.Contains(argv, want) || !strings.HasPrefix(strings.TrimPrefix(want, "--unit="), box.DevUnitPrefix) {
			t.Errorf("want %s in %v", want, argv)
		}
	}
	a, b := randomSuffix(), randomSuffix()
	if len(a) != 8 || a == b {
		t.Errorf("suffixes %q %q", a, b)
	}
}
