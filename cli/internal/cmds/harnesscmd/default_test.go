package harnesscmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/harnesscmd"
)

// defaultWorld: a box on the release's opencode, the release's harnesses in its tree, the admin's file naming no default.
func defaultWorld(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	return defaultWorldWith(t, `"extensions": {"opencode": {"models": {"default": "acme/coder"}}}`)
}

// defaultWorldWith: defaultWorld with keys as the admin's file's last keys (its extensions, and its harness if any).
func defaultWorldWith(t *testing.T, keys string) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.ActiveHarness(t, root, clitest.ReleaseHarness("opencode"), "abox-opencode.service")
	clitest.WithHarness(t, root, "opencode")
	clitest.WithHarness(t, root, "claude-code")
	home := filepath.Join(root, "home", "tester")
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"),
		[]byte(`{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {}, `+
			keys+`}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "USER": "tester"})
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	reg := cli.NewRegistry()
	harnesscmd.Register(reg)
	return h, reg
}

// harness default names the default (text and JSON); an id or alias of the default says so; one not installed is refused
// with its ext add; a word that is no harness is a usage error.
func TestHarnessDefaultShowsAndRefuses(t *testing.T) {
	h, reg := defaultWorld(t)
	if code := h.Run(reg, "harness", "default"); code != 0 || h.Out.String() != "Runs that name no harness use OpenCode (opencode).\n" {
		t.Fatalf("exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "default", "--json"); code != 0 || !strings.Contains(h.Out.String(), `"default":"opencode"`) ||
		!strings.Contains(h.Out.String(), `{"id":"claude-code","name":"Claude","installed":false,"default":false}`) {
		t.Fatalf("--json: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "default", "opencode"); code != 0 || h.Out.String() != "Runs that name no harness already use OpenCode (opencode).\n" {
		t.Fatalf("the default again: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	for _, word := range []string{"claude-code", "claude"} {
		h, reg = defaultWorld(t)
		if code := h.Run(reg, "harness", "default", word, "--yes"); code != 1 ||
			!strings.Contains(h.Err.String(), "claude-code is not installed. Run sudo abox ext add claude-code") {
			t.Fatalf("%s: exit %d: %q %q", word, code, h.Out.String(), h.Err.String())
		}
	}
	// with no terminal and no --yes, a harness not installed is still refused with its ext add (it said "no terminal to
	// ask" and named the --yes that would be refused)
	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "default", "claude-code"); code != 1 ||
		!strings.Contains(h.Err.String(), "claude-code is not installed. Run sudo abox ext add claude-code") || strings.Contains(h.Err.String(), "terminal") {
		t.Fatalf("no terminal: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "default", "nope"); code != 2 || !strings.Contains(h.Err.String(), "nope is not a harness. The harnesses: ") {
		t.Fatalf("nope: exit %d: %q", code, h.Err.String())
	}
}

// A held harness with no model is not made the default: the refusal names the model set that gives it one, before any
// question (with or without --yes); the listing says it runs nothing and names that model set.
func TestAHarnessWithNoModelIsNotMadeTheDefault(t *testing.T) {
	const exts = `"harness": "opencode", "extensions": {"claude-code": {}, "opencode": {"models": {"default": "acme/coder"}}}`
	for _, args := range [][]string{{"harness", "default", "claude-code"}, {"harness", "default", "claude", "--yes"}} {
		h, reg := defaultWorldWith(t, exts)
		if code := h.Run(reg, args...); code != 1 || h.Out.String() != "" || !strings.Contains(h.Err.String(),
			"claude-code has no model, so the runs that name no harness would run nothing. Run sudo abox model set --harness claude-code default PROVIDER/MODEL first") ||
			strings.Contains(h.Err.String(), "terminal") {
			t.Fatalf("%v: exit %d: %q %q", args, code, h.Out.String(), h.Err.String())
		}
	}
	h, reg := defaultWorldWith(t, exts)
	if code := h.Run(reg, "harness", "default"); code != 0 || h.Out.String() != "Runs that name no harness use OpenCode (opencode).\n"+
		"Claude (claude-code) is installed with no model, so it runs nothing. Run sudo abox model set --harness claude-code default <provider/model> to give it one\n" {
		t.Fatalf("listing: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = defaultWorldWith(t, `"harness": "opencode", "extensions": {"claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5"}}, `+
		`"opencode": {"models": {"default": "acme/coder"}}}`)
	if code := h.Run(reg, "harness", "default"); code != 0 || !strings.HasSuffix(h.Out.String(),
		"Claude (claude-code) is installed. Run sudo abox harness default claude-code to use it for them\n") {
		t.Fatalf("listing with a model: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
}

// From a client, harness default runs with sudo on the box: showing needs no root, but setting applies a plan
// (opverb.Apply needs root). It pulls the box's config after a change, not after a bare show.
func TestTheClientRunsHarnessDefaultWithSudo(t *testing.T) {
	reg := cli.NewRegistry()
	harnesscmd.Register(reg)
	var c *cli.Command
	for _, k := range reg.All() {
		if strings.Join(k.Path, " ") == "harness default" {
			c = k
		}
	}
	if c == nil {
		t.Fatal("no harness default")
	}
	if !c.SudoOnBox || c.Needs&cli.NeedRoot != 0 || c.Remote != cli.RemoteInteractive || !c.PullsConfig || !c.ShowsWithoutArgs {
		t.Errorf("harness default: %+v", c.Spec)
	}
}
