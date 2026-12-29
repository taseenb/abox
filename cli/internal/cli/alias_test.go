package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// An unknown first word goes to the box's alias command; the client's own commands never do.
func TestAnUnknownWordIsForwardedAsAnAlias(t *testing.T) {
	saved := knownAlias
	knownAlias = func(w string) bool { return w == "claude" }
	t.Cleanup(func() { knownAlias = saved })
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: []string{"status"}, Summary: "s", Where: OnBox, Remote: RemoteInteractive}, nil))
	if _, ok := aliasForm(reg, []string{"claude", "login"}, []string{"claude", "login"}); ok {
		t.Fatal("forwarded with no alias command")
	}
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	got, ok := aliasForm(reg, []string{"claude", "login"}, []string{"claude", "login"})
	if !ok || !slices.Equal(got, []string{"harness", "alias", "claude", "login"}) {
		t.Fatalf("got %q %v", got, ok)
	}
	// files is the admin tree's command, its verb and words after the alias
	reg.Add(Simple(Spec{Path: []string{"harness", "files"}, Summary: "f", Where: OnBox, Remote: RemoteInteractive}, nil))
	for in, want := range map[string]string{"claude files --json": "harness files --alias claude --json",
		"claude files edit agent x": "harness files --alias claude edit agent x", "claude files edit config": "harness files --alias claude edit config"} {
		args := strings.Fields(in)
		if got, ok := aliasForm(reg, leadingWords(args), args); !ok || strings.Join(got, " ") != want {
			t.Errorf("%s: %q %v, want %s", in, got, ok, want)
		}
	}
	for _, words := range [][]string{{"status", "x"}, {"Bad"}, {"help"}} {
		if _, ok := aliasForm(reg, words, words); ok {
			t.Errorf("%v forwarded", words)
		}
	}
}

// Only a known alias with no verb or a role verb goes to the box; a typo (maybe carrying a key) never does.
func TestOnlyAKnownAliasAndARoleVerbAreForwarded(t *testing.T) {
	saved := knownAlias
	knownAlias = func(w string) bool { return w == "claude" }
	t.Cleanup(func() { knownAlias = saved })
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	reg.Add(Simple(Spec{Path: []string{"harness", "files"}, Summary: "f", Where: OnBox, Remote: RemoteInteractive}, nil))
	for _, args := range [][]string{{"claude", "login"}, {"claude", "logout"}, {"claude", "status"},
		{"claude", "files"}, {"claude", "files", "edit", "agent", "x"}, {"claude", "files", "remove", "agent", "x"}} {
		if _, ok := aliasForm(reg, args, args); !ok {
			t.Errorf("%q not forwarded", args)
		}
	}
	for _, args := range [][]string{
		{"provder", "login", "anthropic", "--key", "sk-ant-secret"},
		{"stubh", "login"},
		{"claude", "logn", "sk-ant-secret"}, // with no session verb on the box
		{"claude", "login", "sk-ant-secret"},
		{"claude", "--key", "sk-ant-secret"},
		{"claude"},
		{"claude", "status", "--yes"},
		{"claude", "login", "--yes"}, // a login takes no flag
		{"claude", "login", "--yes", "sk-ant-secret"},
	} {
		if _, ok := aliasForm(reg, leadingWords(args), args); ok {
			t.Errorf("%q forwarded", args)
		}
	}
}

// A bare client binary with no release tree still knows the release's aliases (built into it).
func TestAClientWithNoReleaseTreeForwardsTheReleasesAliases(t *testing.T) {
	box.SetHarnessLoader(func(string) box.HarnessSet { return box.HarnessSet{} }) // no tree: the loader finds nothing
	t.Cleanup(func() { box.SetHarnessLoader(nil) })
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	if _, ok := aliasForm(reg, []string{"claude", "login"}, []string{"claude", "login"}); !ok {
		t.Fatal("claude login not forwarded by a client with no release tree")
	}
	if _, ok := aliasForm(reg, []string{"foo"}, []string{"foo"}); ok {
		t.Fatal("foo forwarded")
	}
}
