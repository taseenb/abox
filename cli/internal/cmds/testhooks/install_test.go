//go:build aboxtesthooks

package testhooks_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/testhooks"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(testhooks.Commands()...)
	return reg
}

func TestTheHooksAreHiddenFromHelp(t *testing.T) {
	h := clitest.New(map[string]string{})
	h.Run(registry(), "help")
	if strings.Contains(h.Out.String(), "internal") {
		t.Errorf("help lists the internal namespace:\n%s", h.Out.String())
	}
}

func TestInternalInstanceRunsTheWriters(t *testing.T) {
	root := t.TempDir()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(registry(), "internal", "instance", "--", "init", "tester", "/home/tester"); code != 0 {
		t.Fatalf("init: %d %s", code, h.Err.String())
	}
	file := filepath.Join(root, "etc", "credstore.encrypted", "abox-provider-groq.cred")
	h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(registry(), "internal", "instance", "--", "add-secret", "provider_groq", file, "created"); code != 0 {
		t.Fatalf("add-secret: %d %s", code, h.Err.String())
	}
	data, err := os.ReadFile(filepath.Join(root, "etc", "abox", "instance.json"))
	if err != nil || !strings.Contains(string(data), `"provider_groq"`) {
		t.Fatalf("%s %v", data, err)
	}
	for _, args := range [][]string{{"internal", "instance"}, {"internal", "instance", "--", "nope"},
		{"internal", "instance", "--", "init", "tester"}} {
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
		if code := h.Run(registry(), args...); code != 2 || !strings.HasPrefix(h.Err.String(), "abox: ") {
			t.Errorf("%v: %d %q", args, code, h.Err.String())
		}
	}
}

// ensure exits 1 when apt failed, printing nothing; a step's failure exits 2 after its words.
func TestInternalInstallPackages(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "PATH": root}
	h := clitest.New(env)
	h.Runner.On("dpkg-query").Exits(1)
	h.Runner.On("apt-get", "update").Exits(100)
	if code := h.Run(registry(), "internal", "install", "--", "packages", "ensure", "fake-tool"); code != 1 || h.Out.Len()+h.Err.Len() != 0 {
		t.Errorf("ensure: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(env)
	if code := h.Run(registry(), "internal", "install", "--", "packages", "ensure"); code != 0 || len(h.Runner.Calls()) != 0 {
		t.Errorf("ensure with no names: %d %q", code, h.Runner.Calls())
	}
	h = clitest.New(env)
	to := filepath.Join(root, "opt", "abox", "opencode")
	if code := h.Run(registry(), "internal", "install", "--", "packages", "npm", "@opencode/cli-linux-x64", "2.4.1", "sha512-x", to); code != 0 {
		t.Errorf("npm: %d %q", code, h.Err.String())
	}
	if data, _ := os.ReadFile(filepath.Join(to, "bin", "opencode")); !strings.Contains(string(data), "opencode v2.4.1") {
		t.Errorf("npm: the test build's shim %q", data)
	}
	for _, args := range [][]string{{"packages"}, {"packages", "nope"}, {"packages", "opencode"}, {"packages", "npm", "x"},
		{"runtime"}, {"runtime", "nope"}, {"runtime", "node", "x"}, {"services", "nope"}} {
		h := clitest.New(env)
		if code := h.Run(registry(), append([]string{"internal", "install", "--"}, args...)...); code != 2 || !strings.HasPrefix(h.Err.String(), "abox: ") {
			t.Errorf("%v: %d %q", args, code, h.Err.String())
		}
	}
}

// After INT, TERM or HUP a step starts nothing new and exits 130.
func TestInternalInstallStepsStopAfterASignal(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "PATH": root}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := clitest.New(env)
	h.Runner.On("dpkg-query").Exits(1)
	h.Runner.On("apt-get")
	if code := h.RunContext(ctx, registry(), "internal", "install", "--", "packages", "ensure", "fake-tool"); code != 130 || len(h.Runner.Calls()) != 0 {
		t.Errorf("ensure after a signal: %d %q %q", code, h.Runner.Calls(), h.Err.String())
	}
	h = clitest.New(env)
	if code := h.RunContext(ctx, registry(), "internal", "install", "--", "runtime", "smoke"); code != 130 || len(h.Runner.Calls()) != 0 {
		t.Errorf("smoke after a signal: %d %q", code, h.Runner.Calls())
	}
}

// applyBox: an installed box with a systemd directory; templates from this checkout (ABOX_SRC).
func applyBox(t *testing.T) (*clitest.Harness, string, string) {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "etc", "systemd", "system"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_SRC": src, "TMPDIR": t.TempDir()}), root, src
}

// A step that cannot be done exits 2 with its reason, never 0.
func TestInternalApplyIsTheSuitesContract(t *testing.T) {
	h, root, src := applyBox(t)
	reg := registry()
	run := func(args ...string) (int, string, string) {
		h.Out.Reset()
		h.Err.Reset()
		code := h.Run(reg, append([]string{"internal", "apply", "--"}, args...)...)
		return code, h.Out.String(), h.Err.String()
	}
	if code, out, errOut := run("render-unit", filepath.Join(src, "systemd", "abox-web.service")); code != 0 || errOut != "" ||
		!strings.Contains(out, "[Service]") || strings.Contains(out, "__ABOX_") {
		t.Errorf("render-unit: %d %q %q", code, out, errOut)
	}
	if code, out, _ := run("render-unit", filepath.Join(root, "..", "nope")); code != 2 || out != "" {
		t.Errorf("a missing template: %d", code)
	}
	if code, _, errOut := run("manifest", "phase2"); code != 0 || errOut != "" {
		t.Errorf("manifest phase2: %d %q", code, errOut)
	}
	for _, gone := range [][]string{{"manifest"}, {"manifest", "phase3"}, {"opencode"}, {"units", "service"},
		{"unit", "abox-web.service"}, {"opencode-check", "x.jsonc"}, {"config"}, {"retire-timer"}, {"wait-server"}} {
		if code, _, errOut := run(gone...); code != 2 || !strings.Contains(errOut, "unknown operation") {
			t.Errorf("%v: %d %q", gone, code, errOut)
		}
	}
}

// Anything but 0 (yes) or 1 (no) is a stop: a key the binary could not look for must not count as missing.
func TestAProviderAnswerThatCannotBeGivenIsNotANo(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(registry(), "internal", "providers", "--", "has-key", "deepseek"); code != 1 {
		t.Fatalf("a missing key: exit %d %q, want 1 (no)", code, h.Err.String())
	}
	broken := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_HARNESS_PORT": "not-a-port"})
	if code := broken.Run(registry(), "internal", "providers", "--", "has-key", "deepseek"); code < 2 || broken.Err.String() == "" {
		t.Errorf("a broken environment: exit %d (%q), want 2 or more and a reason", code, broken.Err.String())
	}
}

func TestInternalProvidersReadsTheConfiguration(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	cfg := `{"extensions": {"opencode": {"models": {"default": "deepseek/flash", "small": "groq/s"}}}}`
	run := func(stdin string, args ...string) (int, string) {
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
		h.Env.In = strings.NewReader(stdin)
		code := h.Run(registry(), append([]string{"internal", "providers", "--"}, args...)...)
		return code, h.Out.String()
	}
	if code, out := run(cfg, "default-id"); code != 0 || out != "deepseek" {
		t.Errorf("default-id: %d %q", code, out)
	}
	if code, out := run("", "cred-name", "groq"); code != 0 || out != "provider_groq" {
		t.Errorf("cred-name: %d %q", code, out)
	}
	if code, out := run(cfg, "models-configured"); code != 0 || out != "default\tdeepseek/flash\nsmall\tgroq/s\n" {
		t.Errorf("models-configured: %d %q", code, out)
	}
	if code, _ := run("not json", "default-id"); code != 2 {
		t.Errorf("a configuration that is not JSON: %d", code)
	}
	if code, _ := run(cfg, "nope"); code != 2 {
		t.Errorf("an unknown operation: %d", code)
	}
}
