package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// `abox WORD [UNIT] [FLAGS]` is the session verb for the alias's harness; an alias verb keeps its meaning. The unit,
// when given, is the word right after the alias; every word after it goes to the harness as it is, in order.
func TestAnAliasWithNoVerbIsASession(t *testing.T) {
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	reg.Add(Simple(Spec{Path: []string{"harness", "files"}, Summary: "f", Where: OnBox, Remote: RemoteInteractive}, nil))
	if _, ok := aliasForm(reg, []string{"opencode"}, []string{"opencode"}); ok {
		t.Fatal("a session sent to a box with no session verb")
	}
	reg.Add(Simple(Spec{Path: SessionPath, Summary: "s", Where: OnBox, Remote: RemoteInteractive, RawArgs: true, Hidden: true}, nil))
	for in, want := range map[string]string{
		"opencode":                   "session open --harness opencode",
		"opencode acme/web":          "session open acme/web --harness opencode",
		"opencode acme/web -c":       "session open acme/web --harness opencode -- -c",
		"opencode -c":                "session open --harness opencode -- -c",
		"claude -c":                  "session open --harness claude-code -- -c",
		"claude site --model x -- y": "session open site --harness claude-code -- --model x -- y",
		"opencode web x":             "session open web --harness opencode -- x",
		"opencode news -c":           "session open news --harness opencode -- -c",
		"claude lgout":               "session open lgout --harness claude-code",
		"opencode login":             "harness alias opencode login",
		"opencode status":            "harness alias opencode status",
		"opencode files --json":      "harness files --alias opencode --json",
		"claude logout":              "harness alias claude logout",
	} {
		args := strings.Fields(in)
		got, ok := aliasForm(reg, leadingWords(args), args)
		if !ok || strings.Join(got, " ") != want {
			t.Errorf("%s: %q %v, want %s", in, got, ok, want)
		}
	}
	// an alias verb keeps its meaning: with words it does not take, it is still no session
	for _, in := range []string{"opencode login x", "opencode status --yes", "nosuch acme/web", "opencode logn x",
		"claude logn sk-ant-x", "opencode stauts web", "opencode --session s1 web", "claude LOGIN sk-ant-x", "claude Logout x"} {
		args := strings.Fields(in)
		if got, ok := aliasForm(reg, leadingWords(args), args); ok {
			t.Errorf("%s: forwarded as %q", in, got)
		}
	}
}

// The alias's help shows the session form first, then the alias verbs, and nothing is an error.
func TestTheAliasHelpShowsTheSessionFirst(t *testing.T) {
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	reg.Add(Simple(Spec{Path: []string{"harness", "login"}, Summary: "sign in", Where: OnBox, Remote: RemoteInteractive}, nil))
	reg.Add(Simple(Spec{Path: []string{"harness", "files"}, Summary: "list the files", Where: OnBox, Remote: RemoteInteractive}, nil))
	out := &bytes.Buffer{}
	e := &Env{}
	e.Out, e.Err = out, out
	code, ok := aliasHelp(reg, []string{"opencode"}, []string{"opencode", "--help"}, e)
	want := `usage: abox opencode [OWNER/REPO|PROJECT] [FLAGS]
usage: abox opencode <command> [options]

Opens OpenCode (the opencode harness) in a session folder of a repository or a project. OpenCode
runs on the box under your own account, so it can commit and push through the gateway. With no
repository or project named, abox lists them to choose from. Flags go to the harness as they are.
Run abox opencode acme/web -c to continue the last conversation in acme/web. Run abox push --pr in
the session's folder, or abox push OWNER/REPO|PROJECT --pr on your computer, to push the work and
open draft changes.

abox opencode COMMAND runs abox harness COMMAND opencode.

commands:
`
	if !ok || code != 0 || !strings.HasPrefix(out.String(), want) {
		t.Fatalf("%d %v\n%s", code, ok, out)
	}
	rest := out.String()[len(want):]
	if login, files := strings.Index(rest, "opencode login"), strings.Index(rest, "opencode files"); login < 0 || files < 0 {
		t.Fatalf("the verbs:\n%s", rest)
	}
	// an alias without an admin tree lists only its sign-in verbs; one on a subscription says how a session signs in
	out.Reset()
	if code, ok := aliasHelp(reg, []string{"claude"}, []string{"claude", "-h"}, e); !ok || code != 0 {
		t.Fatalf("%d %v\n%s", code, ok, out)
	}
	if s := out.String(); strings.Contains(s, "claude files") || !strings.Contains(s, "claude login") ||
		!strings.Contains(s, "\nSign a session in with /login inside it. abox claude login signs in the agents.\n") {
		t.Fatalf("the claude help:\n%s", s)
	}
	if strings.Contains(rest, "/login") {
		t.Fatalf("the opencode help names /login:\n%s", rest)
	}
	// the alias alone is no help: it is a session
	if _, ok := aliasHelp(reg, []string{"opencode"}, []string{"opencode"}, e); ok {
		t.Fatal("the alias alone printed help")
	}
	if !slices.Equal(SessionPath, []string{"session", "open"}) {
		t.Fatal(SessionPath)
	}
}
