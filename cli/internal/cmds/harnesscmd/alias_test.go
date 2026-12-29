package harnesscmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// An alias resolves to its harness's role verb when the box holds the harness, the default or one beside it; a harness
// the box does not hold names its add; an outside one never counts.
func TestAnAliasIsTheRoleVerbOfAnInstalledHarness(t *testing.T) {
	cat, stubs := catalogs(t)
	cat["stubharness"] = stubs["stubharness"]
	cc, oc, both := []string{"claude-code"}, []string{"opencode"}, []string{"opencode", "claude-code"}
	for _, c := range []struct {
		active []string
		args   []string
		id     string
		verb   string
		err    string
	}{
		{cc, []string{"claude", "login"}, "claude-code", "login", ""},
		{[]string{"stubharness"}, []string{"stubh", "logout"}, "stubharness", "logout", ""},
		{cc, []string{"claude", "status"}, "claude-code", "status", ""},
		{oc, []string{"claude", "login"}, "", "", "claude belongs to Claude, which is not installed on this box. Run abox -b x ext add claude-code to add it"},
		{both, []string{"claude", "login"}, "claude-code", "login", ""},
		{both, []string{"opencode", "status"}, "opencode", "status", ""},
		{cc, []string{"stubh", "login"}, "", "", "abox -b x ext add stubharness to add it"},
		{cc, []string{"claude", "edit", "agent", "x"}, "", "", "unknown command: claude edit. Use abox claude files edit"},
		{cc, []string{"claude", "files", "edit", "agent", "x"}, "claude-code", "files", ""},
		{cc, []string{"opencode", "list"}, "", "", "opencode belongs to OpenCode, which is not installed on this box. Run abox -b x ext add opencode to add it"},
		{oc, []string{"opencode", "list"}, "", "", "unknown command: opencode list. Use abox opencode files list"},
		{oc, []string{"opencode", "files"}, "opencode", "files", ""},
		{cc, []string{"codex", "list"}, "", "", "unknown command: codex list"},
		{cc, []string{"claude", "login", "x"}, "", "", "unknown command: claude login x"},
		{cc, []string{"claude", "nosuch"}, "claude-code", SessionVerb, ""},
		{cc, []string{"claude"}, "claude-code", SessionVerb, ""},
		{cc, []string{"claude", "-c"}, "claude-code", SessionVerb, ""},
		{both, []string{"claude", "acme/web"}, "claude-code", SessionVerb, ""},
		{oc, []string{"claude", "acme/web"}, "", "", "claude belongs to Claude, which is not installed"},
		{cc, []string{"nosuch", "login"}, "", "", "unknown command: nosuch login"},
		// no harness is a state: a box with none names none, never the default harness
		{nil, []string{"claude", "status"}, "", "", "This box has no harness. Run abox -b x ext add claude-code to add one"},
	} {
		id, verb, _, err := ResolveAlias(cat, c.active, c.args, "abox -b x ")
		if id != c.id || verb != c.verb || (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s on %s: %q %q, %v; want %q %q, %q", strings.Join(c.args, " "), c.active, id, verb, err, c.id, c.verb, c.err)
		}
	}
	// the stub from outside: no alias (and no harness)
	outside := *stubs["stubharness"]
	outside.Origin = ext.OriginOutside
	cat["stubharness"] = &outside
	if _, _, _, err := ResolveAlias(cat, []string{"stubharness"}, []string{"stubh", "login"}, ""); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Errorf("an outside stub's alias: %v", err)
	}
}

// `abox WORD login` of a harness the box does not hold is an *OtherHarness naming its add.
func TestAnUninstalledHarnesssLoginNamesItsAdd(t *testing.T) {
	cat, _ := catalogs(t)
	_, verb, _, err := ResolveAlias(cat, []string{"opencode"}, []string{"claude", "login"}, "sudo abox ")
	var other *OtherHarness
	if verb != "" || !errors.As(err, &other) || other.ID != "claude-code" || other.Name != "Claude" || other.NoHarness ||
		!strings.HasSuffix(err.Error(), ". Run sudo abox ext add claude-code to add it") {
		t.Fatalf("%q %v", verb, err)
	}
}
