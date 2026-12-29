package meta_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/meta"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	meta.Register(reg)
	reg.Add(cli.Simple(cli.Spec{Path: []string{"internal", "probe"}, Hidden: true, Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
		func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }))
	return reg
}

func TestVersionIsOneLine(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "version"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if want := "abox " + buildinfo.Version + "\n"; h.Out.String() != want {
		t.Fatalf("got %q, want %q", h.Out.String(), want)
	}
}

func TestVersionJSONIsWhatAClientReads(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "version", "--json"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
	want := `{"version":"` + buildinfo.Version + `","api":1,"config_schema":4,"instance_schema":1}` + "\n"
	if h.Out.String() != want {
		t.Fatalf("got %q, want %q", h.Out.String(), want)
	}
	var v meta.VersionInfo
	if err := json.Unmarshal(h.Out.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.API != cli.APIVersion || v.ConfigSchema != box.ConfigSchemaVersion || v.InstanceSchema != box.InstanceSchemaVersion {
		t.Fatalf("%+v does not match the constants", v)
	}
}

func TestCommandsListsWhatTheClientNeedsToKnow(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "commands", "--json"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
	var list meta.CommandList
	if err := json.Unmarshal(h.Out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	names := map[string]cli.CommandInfo{}
	for _, c := range list.Commands {
		names[c.Command] = c
	}
	if _, ok := names["internal probe"]; ok {
		t.Fatal("a hidden command is listed without --all")
	}
	if c, ok := names["commands"]; !ok || !c.JSON || c.Remote != "decode" {
		t.Fatalf("commands must describe itself: %+v", c)
	}
	h = clitest.New(nil)
	h.Run(registry(), "commands", "--json", "--all")
	if !strings.Contains(h.Out.String(), `"command":"internal probe"`) {
		t.Fatalf("--all lists the hidden commands: %s", h.Out.String())
	}
}

func TestCommandsHumanTable(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "commands"); code != 0 {
		t.Fatalf("code %d", code)
	}
	clitest.Golden(t, "commands.txt", h.Out.String())
}

func TestCommandsTakesNoArguments(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "commands", "extra"); code != 2 {
		t.Fatalf("code %d, want 2", code)
	}
}

// The api number is cli.APIVersion on both sides.
func TestTheAPIVersionIsOne(t *testing.T) {
	if cli.APIVersion != 1 {
		t.Fatalf("cli.APIVersion is %d: bump it only when a --json result or the transport changes incompatibly", cli.APIVersion)
	}
}

// On a terminal with colour, abox version draws the badge (a hexagon's outline with a solid in it) with
// the line beside it. Anywhere a script may read it, it is the one line: a pipe, ABOX_COLOR in a pipe, NO_COLOR or a
// dumb terminal, and --json.
func TestVersionShowsTheBadgeOnAColourTerminalOnly(t *testing.T) {
	line := "abox " + buildinfo.Version + "\n"
	for _, c := range []struct {
		name string
		tty  bool
		vars map[string]string
		args []string
	}{
		{"a pipe", false, map[string]string{"TERM": "xterm-256color"}, nil},
		{"ABOX_COLOR in a pipe", false, map[string]string{"TERM": "xterm-256color", "ABOX_COLOR": "1"}, nil},
		{"NO_COLOR on a terminal", true, map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, nil},
		{"a dumb terminal", true, map[string]string{"TERM": "dumb"}, nil},
		{"--json on a terminal", true, map[string]string{"TERM": "xterm-256color"}, []string{"--json"}},
		{"a terminal", true, map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, nil},
	} {
		h := clitest.New(c.vars)
		h.Env.OutTTY = c.tty
		if code := h.Run(registry(), append([]string{"version"}, c.args...)...); code != 0 {
			t.Fatalf("%s: code %d %q", c.name, code, h.Err.String())
		}
		out := h.Out.String()
		switch c.name {
		case "--json on a terminal":
			if !strings.HasPrefix(out, `{"version":"`+buildinfo.Version+`"`) {
				t.Errorf("%s: %q", c.name, out)
			}
		case "a terminal":
			want := " ╱▔▔▔╲ \n▕ ▐█▌ ▏  abox " + buildinfo.Version + "\n ╲▁▁▁╱ \n"
			if got := ansi.Strip(out); got != want || !strings.Contains(out, "\x1b[") {
				t.Errorf("%s: %q (stripped %q), want %q in colour", c.name, out, got, want)
			}
		default:
			if out != line {
				t.Errorf("%s: %q, want %q", c.name, out, line)
			}
		}
	}
}

// A box's version is the box's words: on a terminal, and in a pipe that ABOX_COLOR paints (its writer filters nothing),
// its control characters are shown, never sent.
func TestVersionPaintsABoxsWordsSafely(t *testing.T) {
	hostile := "9.9.9\x1b]52;c;aGk=\x07\x1b[2J"
	for _, c := range []struct {
		name string
		vars map[string]string
		tty  bool
	}{
		{"a terminal", map[string]string{"TERM": "xterm-256color"}, true},
		{"ABOX_COLOR in a pipe", map[string]string{"TERM": "xterm-256color", "ABOX_COLOR": "1"}, false},
	} {
		var b strings.Builder
		p := ui.PaintFor(func(k string) string { return c.vars[k] }, c.tty)
		if p.Plain {
			t.Fatalf("%s: the paint is plain, so the unfiltered path is not tested", c.name)
		}
		meta.VersionInfo{Version: hostile}.Paint(&b, &render.Renderer{Color: true, Terminal: c.tty}, p)
		if strings.ContainsAny(b.String(), "\x07") || strings.Contains(b.String(), "\x1b]") || strings.Contains(b.String(), "\x1b[2J") ||
			!strings.Contains(ansi.Strip(b.String()), "abox 9.9.9") {
			t.Errorf("%s: %q", c.name, b.String())
		}
	}
}
