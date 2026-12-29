package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/commands"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// abox's own registry, as the binary builds it.
func aboxRegistry() *cli.Registry {
	return commands.New(remote.NewClient(remote.NewResolver(sys.OSFS{NoSync: true}, func(string) string { return "" })))
}

func runAbox(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	h := clitest.New(nil)
	code = h.Run(aboxRegistry(), args...)
	return code, h.Out.String(), h.Err.String()
}

// Every visible top-level word is under one heading, and every group has its summary and its paragraph.
func TestHelpCoversEveryCommand(t *testing.T) {
	if gaps := aboxRegistry().HelpGaps(); len(gaps) > 0 {
		t.Errorf("the help layout (cli/internal/cli/groups.go) lacks:\n%s", strings.Join(gaps, "\n"))
	}
}

// HelpGaps names each gap of a layout: a heading's word with no visible command, a word under no heading, a group with
// a summary but no paragraph (or none of either).
func TestHelpGapsNamesEachGap(t *testing.T) {
	reg := cli.NewRegistry()
	say := func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("ok"), nil }
	reg.Add(cli.Simple(cli.Spec{Path: []string{"ping"}, Summary: "ping"}, say),
		cli.Simple(cli.Spec{Path: []string{"tune"}, Summary: "tune"}, say),
		cli.Simple(cli.Spec{Path: []string{"net", "add"}, Summary: "add a host"}, say),
		cli.Simple(cli.Spec{Path: []string{"disk", "list"}, Summary: "list the disks"}, say))
	reg.SetHelp(cli.HelpLayout{
		Headings: []cli.Heading{{Name: "Basics", Words: []string{"ping", "gone", "net", "disk"}, Common: []string{"ping"}}},
		Groups:   map[string]cli.Group{"net": {Summary: "the network"}},
	})
	got := strings.Join(reg.HelpGaps(), "\n")
	for _, want := range []string{"gone (under Basics) names no visible command", "tune is under no heading",
		"the group net has no summary or no description", "the group disk has no summary or no description"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

// rootLines: the root page's most lines: each heading holds what a first session needs.
const rootLines = 36

// The root page is short; no help page is wider than 100 columns; help all cuts no summary (a synopsis wider than its
// column takes a line of its own, its summary under the column).
func TestAboxsHelpPages(t *testing.T) {
	pages := []struct {
		golden string
		forms  [][]string
	}{
		{"abox-root.txt", [][]string{nil, {"help"}, {"-h"}, {"--help"}}},
		{"abox-all.txt", [][]string{{"help", "all"}}},
		{"abox-secret.txt", [][]string{{"secret"}, {"secret", "-h"}, {"secret", "--help"}, {"help", "secret"}}},
		{"abox-repos-host.txt", [][]string{{"repos", "host", "-h"}, {"help", "repos", "host"}}},
		{"abox-model.txt", [][]string{{"model", "-h"}, {"model", "--help"}, {"help", "model"}}},
		{"abox-web.txt", [][]string{{"web", "-h"}, {"help", "web"}}},
	}
	for _, p := range pages {
		for _, args := range p.forms {
			code, out, errOut := runAbox(t, args...)
			if code != 0 || errOut != "" {
				t.Fatalf("abox %v: exit %d, stderr %q", args, code, errOut)
			}
			clitest.Golden(t, p.golden, out)
			for _, line := range strings.Split(out, "\n") {
				if n := len([]rune(line)); n > 100 {
					t.Errorf("abox %v: a line of %d columns: %q", args, n, line)
				}
			}
			if p.golden == "abox-root.txt" && strings.Count(out, "\n") > rootLines {
				t.Errorf("the root page has %d lines", strings.Count(out, "\n"))
			}
			if p.golden == "abox-all.txt" && strings.Contains(out, "…") {
				t.Errorf("help all cuts a summary:\n%s", out)
			}
		}
	}
	for _, want := range []string{"\ncommands:\n  model show ", "\noptions:\n"} {
		if _, out, _ := runAbox(t, "model", "-h"); !strings.Contains(out, want) {
			t.Errorf("model -h lacks %q", want)
		}
	}
}

// Every command's help fits 100 columns, and no hidden flag shows in it.
func TestEveryCommandsHelpFits(t *testing.T) {
	for _, c := range aboxRegistry().All() {
		if c.Hidden {
			continue
		}
		code, out, errOut := runAbox(t, append([]string{"help"}, strings.Fields(c.Name())...)...)
		if code != 0 || errOut != "" {
			t.Fatalf("abox help %s: exit %d, stderr %q", c.Name(), code, errOut)
		}
		for _, line := range strings.Split(out, "\n") {
			if n := len([]rune(line)); n > 100 {
				t.Errorf("abox help %s: a line of %d columns: %q", c.Name(), n, line)
			}
		}
		for _, hidden := range []string{"--staged", "--alias", cli.HiddenFlag} {
			if strings.Contains(out, hidden) {
				t.Errorf("abox help %s shows %s", c.Name(), hidden)
			}
		}
	}
}

// A group's unknown word is a usage error naming the group's help.
func TestAnUnknownSubcommandNamesItsGroupsHelp(t *testing.T) {
	for _, args := range [][]string{{"secret", "bogus"}, {"secret", "--json"}} {
		code, out, errOut := runAbox(t, args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "try: abox help "+args[0]+"\n") {
			t.Errorf("abox %v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}
