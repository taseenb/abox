package commands

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// rows are the box verbs in help's order, written out apart from boxVerbs.
var rows = []string{"status", "doctor", "run", "backup", "restore", "export", "uninstall", "purge-retained"}

func boxVerbRegistry() *cli.Registry {
	reg := cli.NewRegistry()
	var natives []*cli.Command
	for i := len(rows) - 1; i >= 0; i-- {
		spec := cli.Spec{Path: []string{rows[i]}, Summary: "stand-in", Where: cli.OnBox, Remote: cli.RemotePassthrough, RawArgs: true, NoJSON: true}
		natives = append(natives, cli.Simple(spec, func(_ context.Context, _ *cli.Env, args []string) (cli.Result, error) {
			return cli.Say("ran %v", args), nil
		}))
	}
	registerBoxVerbs(reg, natives...)
	return reg
}

func TestEveryVerbIsForwardedAsTypedAndRunsOnABox(t *testing.T) {
	var names []string
	for _, info := range boxVerbRegistry().Describe(false) {
		names = append(names, info.Command)
		if info.Where != "box" || (info.Remote != "passthrough" && info.Remote != "interactive") {
			t.Errorf("%s: %+v", info.Command, info)
		}
	}
	if got := strings.Join(names, "|"); got != strings.Join(rows, "|") {
		t.Errorf("help order: %s", got)
	}
}

func TestAGoFormWithNoRowIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Errorf("a Go form with no row was registered")
		}
	}()
	registerBoxVerbs(cli.NewRegistry(), cli.Simple(cli.Spec{Path: []string{"nope"}, Summary: "x", Where: cli.OnBox, Remote: cli.RemotePassthrough}, nil))
}

func TestAVerbWithoutABoxExplainsHowToReachOne(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(boxVerbRegistry(), "doctor"); code != 1 || !strings.Contains(h.Err.String(), `runs on a box. Run abox -b BOX doctor`) {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

// Every one of the 8 box verbs is in the binary's registry, in help's order (registerBoxVerbs skips missing ones).
func TestEveryBoxVerbIsRegistered(t *testing.T) {
	isVerb := map[string]bool{}
	for _, v := range rows {
		isVerb[v] = true
	}
	var names []string
	for _, info := range New(remote.NewClient(remote.NewResolver(sys.OSFS{NoSync: true}, func(string) string { return "" }))).Describe(false) {
		if !isVerb[info.Command] {
			continue
		}
		names = append(names, info.Command)
		if info.Where != "box" {
			t.Errorf("%s runs on %q, not on a box", info.Command, info.Where)
		}
	}
	if got, want := strings.Join(names, " "), strings.Join(rows, " "); got != want {
		t.Errorf("the box verbs are %q, want %q", got, want)
	}
}

// ext.CoreWords, the alias check's fallback when ext.CoreWord is unset, is the registry's own words.
func TestTheCoreWordsAreTheRegistrys(t *testing.T) {
	seen := map[string]bool{"help": true}
	for _, c := range New(nil).All() {
		seen[c.Path[0]] = true
	}
	want := slices.Sorted(maps.Keys(seen))
	if got := slices.Sorted(slices.Values(ext.CoreWords)); !slices.Equal(got, want) {
		t.Errorf("ext.CoreWords %q, the registry's %q", got, want)
	}
}

// Each core read a word or a setup may show (ext.CoreReads) is a read of the core catalog and runs a real command of
// the registry.
func TestTheCoreReadsAreCommands(t *testing.T) {
	paths := map[string]bool{}
	for _, c := range New(nil).All() {
		paths[strings.Join(c.Path, " ")] = true
	}
	for read, words := range ext.CoreReads {
		if !paths[strings.Join(words, " ")] {
			t.Errorf("ext.CoreReads[%s] is %q, which is no command of the registry", read, words)
		}
		if op, ok := ext.LookupPageOp(read); !ok || op.Write || op.Stream || op.Callback || op.NoPage {
			t.Errorf("ext.CoreReads has %s, which is no core read a page may ask (%+v, %v)", read, op, ok)
		}
	}
}
