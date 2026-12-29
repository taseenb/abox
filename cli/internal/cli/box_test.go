package cli_test

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
)

type remoteCall struct {
	box  string
	path string
	args []string
}

func boxHarness(vars map[string]string) (*clitest.Harness, *[]remoteCall) {
	var calls []remoteCall
	h := clitest.New(vars)
	h.Env.KnownBox = func(name string) (bool, error) {
		switch name {
		case "prod", "home", "ping": // "ping" names a box and a command: the command must win
			return true, nil
		case "broken":
			return false, errors.New("the box registry is damaged")
		}
		return false, nil
	}
	h.Env.BoxNames = func() ([]string, error) { return []string{"home", "ping", "prod"}, nil }
	h.Env.Remote = func(_ context.Context, _ *cli.Env, box string, c *cli.Command, args []string) (cli.Result, error) {
		calls = append(calls, remoteCall{box, c.Name(), args})
		switch c.Name() {
		case "ping":
			return c.Decode([]byte(`{"pong":true}`))
		case "repos list":
			return c.Decode([]byte(`{"message":"2 repositories on the box"}`))
		case "logs":
			return nil, flow.Exit(7)
		}
		return nil, nil
	}
	return h, &calls
}

func TestABoxIsChosenByAFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--box", "prod", "repos", "list"},
		{"-b", "prod", "repos", "list"},
		{"--box=prod", "repos", "list"},
	} {
		h, calls := boxHarness(nil)
		if code := h.Run(registry(), args...); code != 0 || h.Out.String() != "2 repositories on the box\n" {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, h.Out.String(), h.Err.String())
		}
		if len(*calls) != 1 || (*calls)[0].box != "prod" || (*calls)[0].path != "repos list" || len((*calls)[0].args) != 0 {
			t.Errorf("%v: remote saw %+v", args, *calls)
		}
	}
}

// A bare box name is not a form: a later command could take it over, and a typo would read as an unknown command.
func TestABareBoxWordIsNotABox(t *testing.T) {
	h, calls := boxHarness(nil)
	code := h.Run(registry(), "prod", "repos", "list")
	if code != 2 || h.Out.Len() != 0 || len(*calls) != 0 {
		t.Fatalf("code %d, stdout %q, calls %+v", code, h.Out.String(), *calls)
	}
	for _, want := range []string{"unknown command: prod", `"prod" is a registered box`, "abox -b prod VERB"} {
		if !strings.Contains(h.Err.String(), want) {
			t.Errorf("stderr %q lacks %q", h.Err.String(), want)
		}
	}
	h, _ = boxHarness(nil)
	h.Run(registry(), "bogus")
	if strings.Contains(h.Err.String(), "registered box") {
		t.Errorf("a hint for a word that is no box: %q", h.Err.String())
	}
	h, calls = boxHarness(nil)
	if code := h.Run(registry(), "--box", "prod", "home", "repos", "list"); code != 2 || len(*calls) != 0 || strings.Contains(h.Err.String(), "registered box") {
		t.Fatalf("code %d, stderr %q, calls %+v", code, h.Err.String(), *calls)
	}
}

func TestACommandWordIsAlwaysTheCommand(t *testing.T) {
	h, calls := boxHarness(nil)
	if code := h.Run(registry(), "ping"); code != 0 || h.Out.String() != "pong\n" || len(*calls) != 0 {
		t.Fatalf("`abox ping` is the command, run here: code %d, stdout %q, calls %+v", code, h.Out.String(), *calls)
	}
}

func TestArgumentsAfterTheCommandReachTheBoxUntouched(t *testing.T) {
	h, calls := boxHarness(nil)
	if code := h.Run(registry(), "-b", "prod", "repos", "add", "o/r", "--base", "dev"); code != 0 {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
	if got := (*calls)[0]; strings.Join(got.args, " ") != "o/r --base dev" {
		t.Fatalf("remote saw %+v", got)
	}
}

func TestDecodedResultsAreRenderedAsIfRunHere(t *testing.T) {
	h, _ := boxHarness(nil)
	if code := h.Run(registry(), "-b", "prod", "ping", "--json"); code != 0 || h.Out.String() != "{\"pong\":true}\n" {
		t.Fatalf("code %d, stdout %q", code, h.Out.String())
	}
	h, _ = boxHarness(nil)
	if code := h.Run(registry(), "-b", "prod", "ping"); code != 0 || h.Out.String() != "pong\n" {
		t.Fatalf("code %d, stdout %q", code, h.Out.String())
	}
}

func TestPassthroughVerbsAreNotParsedHereAndKeepTheBoxsExitCode(t *testing.T) {
	h, calls := boxHarness(nil)
	code := h.Run(registry(), "-b", "prod", "logs", "-f", "-n", "5", "--whatever")
	if code != 7 {
		t.Fatalf("the box's exit code passes through: %d (stderr %q)", code, h.Err.String())
	}
	if got := (*calls)[0]; strings.Join(got.args, " ") != "-f -n 5 --whatever" {
		t.Fatalf("raw arguments: %+v", got)
	}
	h, calls = boxHarness(nil)
	h.Run(registry(), "-b", "prod", "logs", "--help")
	if len(*calls) != 1 || (*calls)[0].args[0] != "--help" {
		t.Fatalf("%+v", *calls)
	}
}

func TestBoxMistakesAreUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown box by flag", []string{"--box", "nope", "repos", "list"}, `unknown box "nope". The registered boxes are home, ping, prod`},
		{"a flag with no name", []string{"--box"}, "needs a box name"},
		{"a flag and no command", []string{"--box", "prod"}, "needs a command"},
		{"a client command given a box", []string{"-b", "prod", "stream"}, "runs on this machine"},
		{"an unknown command on a box", []string{"-b", "prod", "bogus"}, "unknown command: bogus"},
	}
	for _, c := range cases {
		h, calls := boxHarness(nil)
		if code := h.Run(registry(), c.args...); code != 2 || !strings.Contains(h.Err.String(), c.want) || h.Out.Len() != 0 || len(*calls) != 0 {
			t.Errorf("%s: code %d, stdout %q, stderr %q, calls %+v; want 2 and %q", c.name, code, h.Out.String(), h.Err.String(), *calls, c.want)
		}
	}
}

func TestABoxRegistryThatCannotBeReadIsAFailure(t *testing.T) {
	h, _ := boxHarness(nil)
	if code := h.Run(registry(), "-b", "broken", "repos", "list"); code != 1 || !strings.Contains(h.Err.String(), "registry is damaged") {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
}

func TestWithoutARemoteTheBuildSaysSo(t *testing.T) {
	h, _ := boxHarness(nil)
	h.Env.Remote = nil
	if code := h.Run(registry(), "-b", "prod", "repos", "list"); code != 1 || !strings.Contains(h.Err.String(), "cannot reach a box") {
		t.Fatalf("code %d, stderr %q", code, h.Err.String())
	}
}

func TestABOXBOXIsADefaultForBoxVerbsOnly(t *testing.T) {
	vars := map[string]string{"ABOX_BOX": "prod"}
	h, calls := boxHarness(vars)
	if code := h.Run(registry(), "repos", "list"); code != 0 || len(*calls) != 1 || (*calls)[0].box != "prod" {
		t.Fatalf("a box verb goes to the default box: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
	h, calls = boxHarness(vars)
	if code := h.Run(registry(), "version"); code != 0 || h.Out.String() != "abox test\n" || len(*calls) != 0 {
		t.Fatalf("`abox version` stays this machine's: code %d, stdout %q, calls %+v", code, h.Out.String(), *calls)
	}
	h, calls = boxHarness(vars)
	if code := h.Run(registry(), "stream"); code != 0 || len(*calls) != 0 {
		t.Fatalf("a client command stays here: code %d, calls %+v", code, *calls)
	}
	h, calls = boxHarness(vars)
	if code := h.Run(registry(), "-b", "home", "repos", "list"); code != 0 || (*calls)[0].box != "home" {
		t.Fatalf("an explicit box wins over ABOX_BOX: code %d, calls %+v", code, *calls)
	}
	h, _ = boxHarness(map[string]string{"ABOX_BOX": "nope"})
	if code := h.Run(registry(), "repos", "list"); code != 2 || !strings.Contains(h.Err.String(), `unknown box "nope"`) {
		t.Fatalf("an unknown default box: code %d, stderr %q", code, h.Err.String())
	}
}

func inDir(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if content != "" {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestABOXBOXInTheWorkingDirectoryIsTheLastDefault(t *testing.T) {
	for _, c := range []struct{ name, dotenv, box string }{
		{"plain", "ABOX_BOX=prod\n", "prod"},
		{"no trailing newline", "ABOX_BOX=prod", "prod"},
		{"export", "export ABOX_BOX=prod\n", "prod"},
		{"double quotes", `ABOX_BOX="prod"` + "\n", "prod"},
		{"single quotes", "ABOX_BOX='prod'\n", "prod"},
		{"a trailing comment", "ABOX_BOX=prod # the main one\n", "prod"},
		{"spaces around the equals sign", "  ABOX_BOX = home  \n", "home"},
		{"among other keys", "TOKEN=abc\n\n# note\nABOX_BOX=home\nOTHER=x\n", "home"},
		{"windows line ends", "ABOX_BOX=prod\r\n", "prod"},
		{"the last line wins", "ABOX_BOX=prod\nABOX_BOX=home\n", "home"},
		{"a commented line", "# ABOX_BOX=prod\n", ""},
		{"another key with the name inside", "NOT_ABOX_BOX=prod\nABOX_BOX_X=prod\n", ""},
		{"an empty value", "ABOX_BOX=\n", ""},
		{"no file", "", ""},
	} {
		inDir(t, c.dotenv)
		h, calls := boxHarness(nil)
		code := h.Run(registry(), "repos", "list")
		if c.box == "" {
			if len(*calls) != 0 || strings.Contains(h.Err.String(), ".env") {
				t.Errorf("%s: nothing may reach a box: code %d, calls %+v, stderr %q", c.name, code, *calls, h.Err.String())
			}
			continue
		}
		note := "abox: box " + c.box + " (ABOX_BOX in ./.env)\n"
		if code != 0 || len(*calls) != 1 || (*calls)[0].box != c.box || strings.Count(h.Err.String(), note) != 1 {
			t.Errorf("%s: code %d, calls %+v, stderr %q; want box %s and the note %q once", c.name, code, *calls, h.Err.String(), c.box, note)
		}
	}
}

func TestTheFlagAndTheEnvironmentBeatTheFile(t *testing.T) {
	inDir(t, "ABOX_BOX=prod\n")
	h, calls := boxHarness(map[string]string{"ABOX_BOX": "home"})
	if code := h.Run(registry(), "repos", "list"); code != 0 || (*calls)[0].box != "home" || strings.Contains(h.Err.String(), ".env") {
		t.Fatalf("the environment beats the file, and says nothing about it: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
	h, calls = boxHarness(map[string]string{"ABOX_BOX": "home"})
	if code := h.Run(registry(), "-b", "ping", "repos", "list"); code != 0 || (*calls)[0].box != "ping" {
		t.Fatalf("the flag beats both: code %d, calls %+v", code, *calls)
	}
	h, calls = boxHarness(nil)
	if code := h.Run(registry(), "--box", "ping", "repos", "list"); code != 0 || (*calls)[0].box != "ping" || strings.Contains(h.Err.String(), ".env") {
		t.Fatalf("the flag beats the file, and says nothing about it: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
}

// A project's .env must not turn `abox version` into a box command; no other key is read.
func TestTheFileIsADefaultForBoxVerbsOnly(t *testing.T) {
	inDir(t, "ABOX_BOX=prod\n")
	for _, args := range [][]string{{"version"}, {"stream"}, {"ping"}} {
		h, calls := boxHarness(nil)
		if code := h.Run(registry(), args...); code != 0 || len(*calls) != 0 || strings.Contains(h.Err.String(), ".env") {
			t.Errorf("%v stays here: code %d, calls %+v, stderr %q", args, code, *calls, h.Err.String())
		}
	}
}

func TestAnUnknownBoxNamesWhereItCameFrom(t *testing.T) {
	inDir(t, "ABOX_BOX=nope\n")
	h, calls := boxHarness(nil)
	code := h.Run(registry(), "repos", "list")
	for _, want := range []string{`unknown box "nope"`, "ABOX_BOX in ./.env", "The registered boxes are home, ping, prod"} {
		if code != 2 || len(*calls) != 0 || !strings.Contains(h.Err.String(), want) {
			t.Errorf("file: code %d, calls %+v, stderr %q; want %q", code, *calls, h.Err.String(), want)
		}
	}
	inDir(t, "")
	h, _ = boxHarness(map[string]string{"ABOX_BOX": "nope"})
	if code := h.Run(registry(), "repos", "list"); code != 2 || !strings.Contains(h.Err.String(), "ABOX_BOX in the environment") {
		t.Errorf("variable: code %d, stderr %q", code, h.Err.String())
	}
	h, _ = boxHarness(nil)
	h.Env.BoxNames = func() ([]string, error) { return nil, nil }
	if code := h.Run(registry(), "-b", "nope", "repos", "list"); code != 2 || !strings.Contains(h.Err.String(), "abox add NAME user@host") {
		t.Errorf("empty registry: code %d, stderr %q", code, h.Err.String())
	}
}

func TestOnlyAPlainSmallFileInTheWorkingDirectoryCounts(t *testing.T) {
	line := "ABOX_BOX=prod\n"
	skipped := map[string]func(dir string){
		"a directory": func(dir string) { _ = os.Mkdir(filepath.Join(dir, ".env"), 0o700) },
		"a file over 64 KiB": func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, ".env"), []byte(strings.Repeat("# padding\n", 7000)+line), 0o600)
		},
		"the parent directory's file": func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, ".env"), []byte(line), 0o600)
			sub := filepath.Join(dir, "sub")
			_ = os.Mkdir(sub, 0o700)
			t.Chdir(sub)
		},
	}
	for name, setup := range skipped {
		dir := inDir(t, "")
		setup(dir)
		h, calls := boxHarness(nil)
		h.Run(registry(), "repos", "list")
		if len(*calls) != 0 || strings.Contains(h.Err.String(), ".env") {
			t.Errorf("%s must be ignored: calls %+v, stderr %q", name, *calls, h.Err.String())
		}
	}
	dir := inDir(t, "")
	if err := os.WriteFile(filepath.Join(dir, "shared.env"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("shared.env", filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	h, calls := boxHarness(nil)
	if code := h.Run(registry(), "repos", "list"); code != 0 || len(*calls) != 1 || (*calls)[0].box != "prod" {
		t.Errorf("a symlink to a plain file: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
}

func TestABothCommandRunsHereThenForTheChosenBox(t *testing.T) {
	inDir(t, "")
	for _, c := range []struct {
		name    string
		args    []string
		def     string
		out     string
		errText string
	}{
		{"no box", []string{"refresh"}, "", "refreshed \n", ""},
		{"the default box", []string{"refresh"}, "home", "refreshed home\n", "abox: box home (default)\n"},
		{"the flag", []string{"-b", "ping", "refresh"}, "home", "refreshed ping\n", ""},
	} {
		h, calls := boxHarness(nil)
		if c.def != "" {
			def := c.def
			h.Env.DefaultBox = func() (string, error) { return def, nil }
		}
		if code := h.Run(registry(), c.args...); code != 0 || len(*calls) != 0 || h.Out.String() != c.out || h.Err.String() != c.errText {
			t.Errorf("%s: code %d, calls %+v, stdout %q, stderr %q", c.name, code, *calls, h.Out.String(), h.Err.String())
		}
	}
}

func TestTheDefaultBoxComesLast(t *testing.T) {
	inDir(t, "")
	h, calls := boxHarness(nil)
	h.Env.DefaultBox = func() (string, error) { return "home", nil }
	if code := h.Run(registry(), "repos", "list"); code != 0 || len(*calls) != 1 || (*calls)[0].box != "home" || h.Err.String() != "abox: box home (default)\n" {
		t.Fatalf("default: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
	inDir(t, "ABOX_BOX=prod\n")
	h, calls = boxHarness(nil)
	h.Env.DefaultBox = func() (string, error) { return "home", nil }
	if code := h.Run(registry(), "repos", "list"); code != 0 || (*calls)[0].box != "prod" || strings.Contains(h.Err.String(), "default") {
		t.Fatalf("the file beats the default: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
	inDir(t, "")
	h, calls = boxHarness(map[string]string{"ABOX_BOX": "prod"})
	h.Env.DefaultBox = func() (string, error) { return "home", nil }
	if code := h.Run(registry(), "repos", "list"); code != 0 || (*calls)[0].box != "prod" {
		t.Fatalf("the environment beats the default: code %d, calls %+v", code, *calls)
	}
	h, calls = boxHarness(nil)
	h.Env.DefaultBox = func() (string, error) { return "home", nil }
	if code := h.Run(registry(), "-b", "ping", "repos", "list"); code != 0 || (*calls)[0].box != "ping" || h.Err.Len() != 0 {
		t.Fatalf("the flag beats the default: code %d, calls %+v, stderr %q", code, *calls, h.Err.String())
	}
	h, calls = boxHarness(nil)
	h.Env.DefaultBox = func() (string, error) { return "home", nil }
	if code := h.Run(registry(), "version"); code != 0 || len(*calls) != 0 {
		t.Fatalf("a client verb stays here: code %d, calls %+v", code, *calls)
	}
}

// A forwarded verb's --json is the box's: the client adds nothing, not even an empty object.
func TestAForwardedVerbsJSONIsTheBoxs(t *testing.T) {
	h, calls := boxHarness(nil)
	if code := h.Run(registry(), "-b", "prod", "web", "install", "--json"); code != 0 || h.Out.String() != "" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
	}
	if len(*calls) != 1 || len((*calls)[0].args) != 1 || (*calls)[0].args[0] != "--json" {
		t.Errorf("remote saw %+v", *calls)
	}
}

// Help reaches no box, so it names none; a usage error neither.
func TestHelpNamesNoDefaultBox(t *testing.T) {
	inDir(t, "")
	for _, args := range [][]string{{"repos", "list", "--help"}, {"repos", "list", "-h"}, {"repos", "list", "--no-such"}} {
		h, calls := boxHarness(nil)
		h.Env.DefaultBox = func() (string, error) { return "home", nil }
		h.Run(registry(), args...)
		if len(*calls) != 0 || strings.Contains(h.Err.String()+h.Out.String(), "abox: box home") {
			t.Errorf("%v: calls %+v, stdout %q, stderr %q", args, *calls, h.Out.String(), h.Err.String())
		}
	}
}

// A ClientHintFlag verb carries this machine's command for the box: `abox -b BOX ` for a non-default box.
func TestAClientHintFlagCarriesThisMachinesCommand(t *testing.T) {
	h, calls := boxHarness(nil)
	reg := cli.NewRegistry()
	reg.Add(cli.Define(cli.Spec{Path: []string{"hinted"}, Summary: "h", Where: cli.OnBox, Remote: cli.RemoteInteractive,
		NoJSON: true, ClientHintFlag: "hint"}, func(fs *flag.FlagSet, r *string) { fs.StringVar(r, "hint", "", "") }, nil))
	if code := h.Run(reg, "-b", "prod", "hinted"); code != 0 {
		t.Fatalf("code %d: %s", code, h.Err.String())
	}
	if len(*calls) != 1 || strings.Join((*calls)[0].args, "|") != "--hint=abox -b prod " {
		t.Fatalf("remote saw %+v", *calls)
	}
}

// With no box chosen (no -b, no default, this machine no box), a word that may be an extension's says it needs a box,
// as a harness's alias does; a box chosen asks the box; help all stays abox's own page.
func TestAnExtensionWordWithNoBoxSaysItNeedsABox(t *testing.T) {
	var asked []string
	word := func(_ context.Context, _ *cli.Env, box string, args []string, _ bool) error {
		asked = append(asked, box+":"+strings.Join(args, " "))
		return nil
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"github"}, "abox: github is not one of abox's commands. If an extension adds it, it needs a box. Run abox -b BOX github, or set ABOX_BOX, or run abox default NAME to set a default box\n"},
		{[]string{"github", "setup"}, "abox: github is not one of abox's commands. If an extension adds it, it needs a box. Run abox -b BOX github, or set ABOX_BOX"},
		{[]string{"help", "github"}, "abox: github is not one of abox's commands. If an extension adds it, it needs a box. Run abox -b BOX help github, or set ABOX_BOX"},
	} {
		h, calls := boxHarness(nil)
		h.Env.Word = word
		if code := h.Run(registry(), c.args...); code != 2 || !strings.Contains(h.Err.String(), c.want) || len(*calls) != 0 || len(asked) != 0 {
			t.Errorf("%v: code %d, stderr %q, calls %+v, asked %q", c.args, code, h.Err.String(), *calls, asked)
		}
	}
	h, _ := boxHarness(nil)
	h.Env.Word = word
	if code := h.Run(registry(), "-b", "prod", "github", "setup"); code != 0 || strings.Join(asked, "|") != "prod:github setup" {
		t.Errorf("-b prod github setup: code %d, stderr %q, asked %q", code, h.Err.String(), asked)
	}
	h, _ = boxHarness(nil)
	h.Env.Word = word
	if code := h.Run(registry(), "help", "all"); code != 0 || len(asked) != 1 || strings.Contains(h.Err.String(), "needs a box") {
		t.Errorf("help all: code %d, stderr %q, asked %q", code, h.Err.String(), asked)
	}
}
