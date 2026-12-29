package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

type pong struct {
	Pong bool `json:"pong"`
}

func (pong) Human(w io.Writer, _ *render.Renderer) { fmt.Fprintln(w, "pong") }

type added struct {
	Slug string `json:"slug"`
	Base string `json:"base"`
	N    int    `json:"n"`
}

func (a added) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "added %s on %s\n", a.Slug, a.Base)
}

type raw struct{ Text string }

func (r raw) Human(w io.Writer, _ *render.Renderer) { fmt.Fprint(w, r.Text) }

type addReq struct {
	base, staged string
	n            int
}

type updateReq struct {
	source   string
	rollback bool
}

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(
		cli.Simple(cli.Spec{Path: []string{"ping"}, Summary: "answer pong", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[pong]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return pong{Pong: true}, nil }),
		cli.Simple(cli.Spec{Path: []string{"version"}, Summary: "print the version", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("abox test"), nil }),
		cli.Define(cli.Spec{Path: []string{"repos", "add"}, Args: "SLUG [--base BRANCH]", Summary: "add a repository", Long: "The repository must exist.\nIt is cloned on the next apply.",
			Examples: []string{"abox repos add owner/repo", "abox -b prod repos add owner/repo --base dev"},
			Where:    cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[added], Needs: cli.NeedRoot},
			func(fs *flag.FlagSet, r *addReq) {
				fs.StringVar(&r.base, "base", "main", "the base branch `BRANCH`")
				fs.IntVar(&r.n, "n", 0, "a number")
				fs.StringVar(&r.staged, "staged", "", cli.HiddenFlag+"the tree a client staged as `HEX`")
			},
			func(_ context.Context, _ *cli.Env, r *addReq, args []string) (cli.Result, error) {
				if len(args) != 1 {
					return nil, flow.Usagef("add needs exactly one SLUG, got %d", len(args))
				}
				if r.staged != "" {
					return cli.Say("staged %s", r.staged), nil
				}
				return added{Slug: args[0], Base: r.base, N: r.n}, nil
			}),
		cli.Simple(cli.Spec{Path: []string{"repos", "list"}, Summary: "list repositories", Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("no repositories"), nil }),
		cli.Define(cli.Spec{Path: []string{"web", "install"}, Args: "[DIR]", Summary: "install a UI build", Where: cli.OnBox, Remote: cli.RemotePassthrough, Needs: cli.NeedRoot | cli.NeedInstalled},
			func(fs *flag.FlagSet, r *updateReq) {
				fs.StringVar(&r.source, "source", "", "a directory on the box, or `-` for a tar on stdin")
				fs.BoolVar(&r.rollback, "rollback", false, "put the previous UI back")
			},
			func(_ context.Context, _ *cli.Env, r *updateReq, args []string) (cli.Result, error) {
				return cli.Say("source=%q rollback=%v args=%v", r.source, r.rollback, args), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"hostile"}, Summary: "print what an attacker wrote", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[raw]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) {
				return raw{Text: "\x1b[31mred\x1b[0m\rline\x9b \xc2\x9b end\a\x7f\n"}, nil
			}),
		cli.Simple(cli.Spec{Path: []string{"html"}, Summary: "print markup", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) {
				return cli.Say("<a href=\"x\">&</a>"), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"nothing"}, Summary: "return no result", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }),
		cli.Simple(cli.Spec{Path: []string{"fail"}, Args: "KIND", Summary: "fail in a chosen way", Where: cli.Anywhere, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(_ context.Context, _ *cli.Env, args []string) (cli.Result, error) {
				switch args[0] {
				case "usage":
					return nil, flow.Usagef("that was used wrongly")
				case "exit":
					return nil, &flow.ExitError{Code: 7, Err: errors.New("the child said no")}
				case "silent":
					return nil, flow.Exit(9)
				case "hostile":
					return nil, errors.New("\x1b[2Jboom")
				}
				return nil, errors.New("it failed")
			}),
		cli.Define(cli.Spec{Path: []string{"stream"}, Summary: "write as it goes", NoJSON: true, Where: cli.OnClient},
			nil, func(_ context.Context, e *cli.Env, _ *struct{}, _ []string) (cli.Result, error) {
				fmt.Fprintln(e.Out, "tick")
				e.Warnf("careful %s", "now")
				return nil, nil
			}),
		cli.Simple(cli.Spec{Path: []string{"needs", "tty"}, Summary: "wants a terminal", Where: cli.OnClient, Needs: cli.NeedTty},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("typed"), nil }),
		cli.Simple(cli.Spec{Path: []string{"logs"}, Summary: "tail the log of the box", Where: cli.OnBox, Remote: cli.RemotePassthrough, RawArgs: true, NoJSON: true},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("log lines"), nil }),
		cli.Simple(cli.Spec{Path: []string{"refresh"}, Summary: "refresh this machine, then the box", Where: cli.Both, Remote: cli.RemoteLocal, BoxOptional: true, NoJSON: true},
			func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
				return cli.Say("refreshed %s", e.BoxName), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"internal", "x"}, Hidden: true, Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("hidden"), nil }),
		cli.Simple(cli.Spec{Path: []string{"net", "ssh", "add"}, Args: "HOST", Summary: "trust a host's key", Where: cli.OnClient},
			func(_ context.Context, _ *cli.Env, args []string) (cli.Result, error) {
				return cli.Say("trusted %s", args[0]), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"net", "ssh", "list"}, Summary: "list the trusted hosts", Where: cli.OnClient},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("no hosts"), nil }),
	)
	reg.SetHelp(cli.HelpLayout{
		Headings: []cli.Heading{
			{Name: "Basics", Words: []string{"ping", "version", "nothing", "logs", "refresh"}, Common: []string{"ping", "version"}},
			{Name: "Setup", Words: []string{"repos", "web", "net"}, Common: []string{"repos", "net"}},
		},
		Groups: map[string]cli.Group{
			"repos":   {Summary: "the repositories", About: "The repositories the box serves. abox repos add adds one; repos list lists them."},
			"net":     {Summary: "this machine's network", About: "What this machine trusts."},
			"net ssh": {Summary: "the SSH hosts", About: "The SSH hosts this machine trusts: abox net ssh add HOST trusts one."},
		},
	})
	return reg
}

func onABox(t *testing.T, vars map[string]string) map[string]string {
	t.Helper()
	all := map[string]string{"ABOX_ROOT": clitest.MakeBox(t, t.TempDir())}
	for k, v := range vars {
		all[k] = v
	}
	return all
}

func run(t *testing.T, vars map[string]string, args ...string) (code int, out, errOut string) {
	t.Helper()
	h := clitest.New(onABox(t, vars))
	code = h.Run(registry(), args...)
	return code, h.Out.String(), h.Err.String()
}

func TestNoArgumentsShowsTheRootHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"-v"}} {
		code, out, errOut := run(t, nil, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
		clitest.Golden(t, "help-top.txt", out)
	}
}

func TestHelpIsGeneratedAndStable(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		code, out, errOut := run(t, nil, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
		clitest.Golden(t, "help-top.txt", out)
	}
	if strings.Contains(func() string { _, out, _ := run(t, nil, "help"); return out }(), "internal x") {
		t.Fatal("a hidden command is listed in help")
	}
	for _, args := range [][]string{{"help", "repos", "add"}, {"repos", "add", "--help"}, {"repos", "add", "-h"}} {
		code, out, _ := run(t, nil, args...)
		if code != 0 {
			t.Fatalf("%v: code %d", args, code)
		}
		clitest.Golden(t, "help-repos-add.txt", out)
	}
	for _, args := range [][]string{{"help", "repos"}, {"repos"}, {"repos", "-h"}, {"repos", "--help"}, {"-v", "repos", "-h"}} {
		code, out, errOut := run(t, nil, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
		clitest.Golden(t, "help-group-repos.txt", out)
	}
	for _, args := range [][]string{{"help", "net", "ssh"}, {"net", "ssh"}, {"net", "ssh", "-h"}} {
		code, out, errOut := run(t, nil, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: code %d, stderr %q", args, code, errOut)
		}
		clitest.Golden(t, "help-group-net-ssh.txt", out)
	}
	code, out, _ := run(t, nil, "help", "all")
	if code != 0 {
		t.Fatalf("help all: %d", code)
	}
	clitest.Golden(t, "help-all.txt", out)
}

// A hidden flag parses, but neither help nor commands --json shows it (commands --all does).
func TestAHiddenFlagParsesButDoesNotShow(t *testing.T) {
	h := clitest.New(onABox(t, nil))
	h.Env.IsRoot = func() bool { return true }
	if code := h.Run(registry(), "repos", "add", "x/y", "--staged", "abc"); code != 0 || h.Out.String() != "staged abc\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
	}
	if _, out, _ := run(t, nil, "repos", "add", "-h"); strings.Contains(out, "staged") {
		t.Errorf("help shows the hidden flag:\n%s", out)
	}
	flags := func(infos []cli.CommandInfo) (names []string) {
		for _, info := range infos {
			if info.Command == "repos add" {
				for _, f := range info.Flags {
					names = append(names, f.Name)
				}
			}
		}
		return names
	}
	if got := strings.Join(flags(registry().Describe(false)), " "); got != "base json n" {
		t.Errorf("commands --json: %q", got)
	}
	if got := strings.Join(flags(registry().Describe(true)), " "); got != "base json n staged" {
		t.Errorf("commands --all --json: %q", got)
	}
}

func TestUsageErrorsExitTwo(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown command", []string{"bogus"}, "unknown command: bogus"},
		{"an unknown subcommand", []string{"repos", "bogus"}, "unknown command: repos bogus\ntry: abox help repos\n"},
		{"an unknown nested subcommand", []string{"net", "ssh", "bogus"}, "unknown command: net ssh bogus\ntry: abox help net ssh\n"},
		{"a group with an option", []string{"repos", "--json"}, "repos needs a command\ntry: abox help repos\n"},
		{"a hidden group", []string{"internal"}, "unknown command: internal\ntry: abox help\n"},
		{"a flag first", []string{"--json"}, "unknown option: --json"},
		{"an unknown option", []string{"ping", "--nope"}, "unknown option: --nope"},
		{"an argument no command asked for", []string{"ping", "extra"}, `ping takes no arguments, got "extra"`},
		{"a flag without its value", []string{"web", "install", "--source"}, "option --source needs a value"},
		{"a bad number", []string{"repos", "add", "x/y", "--n", "many"}, `bad value "many" for -n`},
		{"a one-letter option without its value", []string{"repos", "add", "x/y", "-n"}, "option -n needs a value"},
		{"help for nothing", []string{"help", "bogus"}, "no such command: bogus"},
		{"a command's own complaint", []string{"repos", "add"}, "add needs exactly one SLUG"},
	}
	for _, c := range cases {
		vars := map[string]string{"ABOX_TEST": "1"}
		code, out, errOut := run(t, vars, c.args...)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: code %d, stdout %q, stderr %q (want %q)", c.name, code, out, errOut, c.want)
		}
	}
	_, _, errOut := run(t, map[string]string{"ABOX_TEST": "1"}, "repos", "add")
	if !strings.Contains(errOut, "usage: abox repos add [options] SLUG") {
		t.Errorf("a command's usage error must show its usage line, got %q", errOut)
	}
}

func TestFlagsAndArgumentsMayBeMixed(t *testing.T) {
	vars := map[string]string{"ABOX_TEST": "1"}
	for _, args := range [][]string{
		{"repos", "add", "o/r", "--base", "dev"},
		{"repos", "add", "--base", "dev", "o/r"},
		{"repos", "add", "o/r", "--base=dev"},
		{"repos", "add", "o/r", "-base", "dev"},
	} {
		code, out, errOut := run(t, vars, args...)
		if code != 0 || out != "added o/r on dev\n" || errOut != "" {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	code, out, _ := run(t, vars, "repos", "add", "--", "--odd")
	if code != 0 || out != "added --odd on main\n" {
		t.Errorf("after --: code %d, stdout %q", code, out)
	}
}

func TestAValueMayLookLikeAnOption(t *testing.T) {
	vars := map[string]string{"ABOX_TEST": "1", "X": "1"}
	h := clitest.New(onABox(t, vars))
	if code := h.Run(registry(), "web", "install", "--source", "-", "--rollback", "dir"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
	if want := `source="-" rollback=true args=[dir]`; strings.TrimSpace(h.Out.String()) != want {
		t.Fatalf("got %q, want %q", h.Out.String(), want)
	}
}

func TestJSONIsOneCompactObject(t *testing.T) {
	code, out, errOut := run(t, nil, "ping", "--json")
	if code != 0 || errOut != "" || out != "{\"pong\":true}\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("not one JSON object on one line: %q (%v)", out, err)
	}
	if code, out, _ := run(t, nil, "html", "--json"); code != 0 || out != "{\"message\":\"<a href=\\\"x\\\">&</a>\"}\n" {
		t.Fatalf("JSON must not HTML-escape: code %d, %q", code, out)
	}
	if code, out, _ := run(t, nil, "nothing", "--json"); code != 0 || out != "{}\n" {
		t.Fatalf("no result in JSON is {}: code %d, %q", code, out)
	}
	if code, out, _ := run(t, nil, "nothing"); code != 0 || out != "" {
		t.Fatalf("no result in human mode prints nothing: code %d, %q", code, out)
	}
}

func TestJSONFailuresSpeakOnStderrOnly(t *testing.T) {
	code, out, errOut := run(t, nil, "fail", "x", "--json")
	if code != 1 || out != "" || errOut != "abox: it failed\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestACommandWithoutJSONRefusesTheFlag(t *testing.T) {
	code, _, errOut := run(t, nil, "stream", "--json")
	if code != 2 || !strings.Contains(errOut, "unknown option: --json") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	code, out, errOut := run(t, nil, "stream")
	if code != 0 || out != "tick\n" || errOut != "abox: warning: careful now\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestHostileTextNeverReachesTheTerminal(t *testing.T) {
	_, out, _ := run(t, nil, "hostile")
	if out != "?[31mred?[0m?line\x9b ? end??\n" {
		t.Fatalf("got %q", out)
	}
	_, _, errOut := run(t, nil, "fail", "hostile")
	if strings.ContainsRune(errOut, 0x1b) || errOut != "abox: ?[2Jboom\n" {
		t.Fatalf("an error message is filtered too: %q", errOut)
	}
	_, out, _ = run(t, nil, "hostile", "--json")
	if !strings.Contains(out, `\u001b[31mred`) {
		t.Fatalf("JSON keeps the text, escaped: %q", out)
	}
	// encoding/json escapes only C0: DEL and C1 (escape introducers in xterm and VTE) must not come out raw
	if strings.Contains(out, "\xc2\x9b") || strings.ContainsRune(out, 0x7f) || !strings.Contains(out, `\u009b`) || !strings.Contains(out, `\u007f`) {
		t.Fatalf("DEL and the C1 controls must be escaped in JSON output: %q", out)
	}
	var back struct{ Text string }
	if err := json.Unmarshal([]byte(out), &back); err != nil || !strings.Contains(back.Text, "\u009b end\a\x7f\n") {
		t.Fatalf("the escaped JSON must still decode to the same text: %q %v", back.Text, err)
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"fail", "plain"}, 1, "abox: it failed\n"},
		{[]string{"fail", "usage"}, 2, "abox: that was used wrongly\nusage: abox fail [options] KIND\n"},
		{[]string{"fail", "exit"}, 7, "abox: the child said no\n"},
		{[]string{"fail", "silent"}, 9, ""},
	}
	for _, c := range cases {
		code, out, errOut := run(t, nil, c.args...)
		if code != c.code || out != "" || errOut != c.err {
			t.Errorf("%v: code %d stdout %q stderr %q; want %d and %q", c.args, code, out, errOut, c.code, c.err)
		}
	}
}

func TestNeedsAreCheckedByTheFramework(t *testing.T) {
	code, _, errOut := run(t, nil, "repos", "add", "o/r")
	if code != 1 || !strings.Contains(errOut, "this needs root. Run it with sudo abox repos add") {
		t.Fatalf("not root: code %d, stderr %q", code, errOut)
	}
	if code, _, _ := run(t, map[string]string{"ABOX_TEST": "1"}, "repos", "add", "o/r"); code != 0 {
		t.Fatalf("ABOX_TEST=1 stands in for root: code %d", code)
	}
	h := clitest.New(onABox(t, nil))
	h.Env.IsRoot = func() bool { return true }
	if code := h.Run(registry(), "repos", "add", "o/r"); code != 0 {
		t.Fatalf("root: code %d, stderr %q", code, h.Err.String())
	}
	dir := t.TempDir()
	root := map[string]string{"ABOX_TEST": "1", "ABOX_ROOT": dir}
	code, _, errOut = run(t, root, "web", "install")
	if code != 1 || !strings.Contains(errOut, `"web install" runs on a box`) {
		t.Fatalf("no manifest: code %d, stderr %q", code, errOut)
	}
	if err := os.MkdirAll(dir+"/etc/abox", 0o755); err != nil {
		t.Fatal(err)
	}
	for manifest, valid := range map[string]bool{
		`{"schema":"abox/instance@1","schema_version":1}`:   true,
		`{"schema":"abox/instance@1","schema_version":1.0}`: false,
		`{"schema":"abox/instance@1","schema_version":2}`:   false,
		`{"schema":"abox/instance@2","schema_version":1}`:   false,
		`{"schema_version":1}`:                              false,
		`[1]`:                                               false,
		`not json`:                                          false,
	} {
		if err := os.WriteFile(dir+"/etc/abox/instance.json", []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, errOut = run(t, root, "web", "install")
		if valid != (code == 0) {
			t.Errorf("manifest %s: code %d, stderr %q (valid: %v)", manifest, code, errOut, valid)
		}
	}
	h = clitest.New(root)
	h.Env.Installed = func() error { return errors.New("abox is not installed (no valid /etc/abox/instance.json)") }
	if code := h.Run(registry(), "web", "install"); code != 1 || !strings.Contains(h.Err.String(), "abox is not installed") {
		t.Fatalf("not installed: code %d, stderr %q", code, h.Err.String())
	}
	if code, _, errOut := run(t, nil, "needs", "tty"); code != 1 || !strings.Contains(errOut, "this command needs a terminal, but standard input is not one") {
		t.Fatalf("no tty: code %d, stderr %q", code, errOut)
	}
	h = clitest.New(nil)
	h.Env.InTTY = true
	if code := h.Run(registry(), "needs", "tty"); code != 0 {
		t.Fatalf("tty: code %d", code)
	}
}

func TestVersionFlagRunsTheVersionCommand(t *testing.T) {
	code, out, _ := run(t, nil, "--version")
	if code != 0 || out != "abox test\n" {
		t.Fatalf("code %d, stdout %q", code, out)
	}
}

func TestHiddenCommandsRunButDoNotShow(t *testing.T) {
	if code, out, _ := run(t, map[string]string{"ABOX_TEST": "1"}, "internal", "x"); code != 0 || out != "hidden\n" {
		t.Fatalf("code %d, stdout %q", code, out)
	}
}

func TestDescribeIsTheIntrospectionContract(t *testing.T) {
	reg := registry()
	infos := reg.Describe(false)
	for _, info := range infos {
		if info.Hidden || info.Command == "internal x" {
			t.Fatalf("a hidden command was described: %+v", info)
		}
		if info.Needs == nil || info.Flags == nil {
			t.Fatalf("needs and flags are always lists, never null: %+v", info)
		}
	}
	if all := reg.Describe(true); len(all) != len(infos)+1 {
		t.Fatalf("--all adds the hidden command: %d vs %d", len(all), len(infos))
	}
	encoded, err := json.MarshalIndent(infos, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	clitest.Golden(t, "describe.json", string(encoded)+"\n")
}

func TestRegistryRejectsWhatItMustNot(t *testing.T) {
	ok := func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }
	cases := []struct {
		name string
		cmd  *cli.Command
		want string
	}{
		{"no path", cli.Simple(cli.Spec{Summary: "x"}, ok), "no path"},
		{"an upper-case word", cli.Simple(cli.Spec{Path: []string{"Web"}, Summary: "x"}, ok), "not a lower-case word"},
		{"a space in a word", cli.Simple(cli.Spec{Path: []string{"a b"}, Summary: "x"}, ok), "not a lower-case word"},
		{"help", cli.Simple(cli.Spec{Path: []string{"help"}, Summary: "x"}, ok), "help is built in"},
		{"no summary", cli.Simple(cli.Spec{Path: []string{"x"}}, ok), "needs a summary"},
		{"a box command with no remote form", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnBox}, ok), "must declare how the client runs it remotely"},
		{"a client command with a remote form", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnClient, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice]}, ok), "has no remote form"},
		{"a client command that needs root", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnClient, Needs: cli.NeedRoot}, ok), "cannot need root"},
		{"decode with no decoder", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnBox, Remote: cli.RemoteDecode}, ok), "needs a Decode function"},
		{"raw arguments on a decoded verb", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice], RawArgs: true}, ok), "RawArgs is for verbs the client only forwards"},
		{"an optional box on a forwarded verb", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnBox, Remote: cli.RemotePassthrough, BoxOptional: true}, ok), "BoxForm and BoxOptional are for a RemoteLocal command"},
		{"RemoteLocal on a client command", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.OnClient, Remote: cli.RemoteLocal}, ok), "RemoteLocal is for a command that takes a box"},
		{"both, forwarded", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.Both, Remote: cli.RemotePassthrough}, ok), "a Both command runs its own code here"},
		{"both, with a box always", cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x", Where: cli.Both, Remote: cli.RemoteLocal}, ok), "a Both command runs its own code here"},
		{"not built with Define", &cli.Command{Spec: cli.Spec{Path: []string{"x"}, Summary: "x"}}, "not built with Define"},
	}
	for _, c := range cases {
		func() {
			defer func() {
				got := fmt.Sprint(recover())
				if !strings.Contains(got, c.want) {
					t.Errorf("%s: panic %q, want it to contain %q", c.name, got, c.want)
				}
			}()
			cli.NewRegistry().Add(c.cmd)
			t.Errorf("%s: was accepted", c.name)
		}()
	}
	func() {
		defer func() {
			if got := fmt.Sprint(recover()); !strings.Contains(got, "registered twice") {
				t.Errorf("duplicate: panic %q", got)
			}
		}()
		reg := cli.NewRegistry()
		reg.Add(cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "x"}, ok), cli.Simple(cli.Spec{Path: []string{"x"}, Summary: "y"}, ok))
	}()
}

func TestColourFollowsThePolicy(t *testing.T) {
	var seen *render.Renderer
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"c"}, Summary: "x"}, func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		seen = e.Render
		return nil, nil
	}))
	h := clitest.New(nil)
	h.Env.OutTTY = true
	h.Run(reg, "c")
	if !seen.Color {
		t.Error("a terminal gets colour")
	}
	h = clitest.New(map[string]string{"NO_COLOR": "1"})
	h.Env.OutTTY = true
	h.Run(reg, "c")
	if seen.Color {
		t.Error("NO_COLOR turns colour off")
	}
}

func TestTheRealEnvironmentHasEveryAdapter(t *testing.T) {
	env := cli.OSEnv()
	s := env.Session
	if env.Executable == nil {
		t.Fatal("OSEnv cannot tell where the binary is")
	}
	if path, err := env.Executable(); err != nil || path == "" {
		t.Fatalf("%q %v", path, err)
	}
	switch {
	case s.FS == nil, s.Runner == nil, s.Prompt == nil, s.Net == nil, s.Releases == nil, s.Getenv == nil, s.Now == nil:
		t.Fatalf("an adapter is missing from OSEnv: %+v", s)
	}
}

// ABOX_TEST=1 runs write throwaway worlds: the real filesystem skips syncs there, and only there.
func TestTheRealFilesystemSyncsOutsideTheTestRuns(t *testing.T) {
	for _, c := range []struct {
		value  string
		noSync bool
	}{{"", false}, {"0", false}, {"1", true}} {
		t.Setenv("ABOX_TEST", c.value)
		if fs, ok := cli.OSEnv().Session.FS.(sys.OSFS); !ok || fs.NoSync != c.noSync {
			t.Errorf("ABOX_TEST=%q: %#v, want NoSync %v", c.value, cli.OSEnv().Session.FS, c.noSync)
		}
	}
}

type countingWriter struct {
	writes int
	bytes.Buffer
}

func (c *countingWriter) Write(p []byte) (int, error) { c.writes++; return c.Buffer.Write(p) }

// One write: `abox --help | grep -q X` under pipefail would otherwise fail with a broken pipe.
func TestHelpAndAResultAreOneWrite(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help"}, {"help", "repos", "add"}, {"repos", "add", "--help"}, {"repos", "list"}, {"hostile"}} {
		h := clitest.New(onABox(t, nil))
		out := &countingWriter{}
		h.Env.Out = out
		if code := h.Run(registry(), args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, h.Err.String())
		}
		if out.writes != 1 || out.Len() == 0 {
			t.Errorf("%v: %d writes", args, out.writes)
		}
	}
}
