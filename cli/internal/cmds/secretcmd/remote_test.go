package secretcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestTheClientSendsTheValuesOnStandardInputOnly(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	Register(reg, rc)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })

	h.Env.In = strings.NewReader(stripeValue + "\n")
	if code := h.Run(reg, "-b", "prod", "secret", "set", "acme/web", "STRIPE_SECRET_KEY"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("APP_MODE=staging\nSTRIPE_SECRET_KEY="+otherValue+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := h.Run(reg, "-b", "prod", "secret", "import", "acme/web", "--from", file, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	var puts []systest.FakeCall
	for _, c := range h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" && strings.Contains(c.Cmd.Describe(), "secret put acme/web") && !strings.Contains(c.Cmd.Describe(), "--abox-sudo-listing--") {
			puts = append(puts, c)
		}
	}
	if len(puts) != 2 {
		t.Fatalf("%d puts in %q", len(puts), h.Runner.Calls())
	}
	if line := puts[0].Cmd.Describe(); !strings.Contains(line, "sudo -n abox") || !strings.Contains(line, "STRIPE_SECRET_KEY=secret:api.stripe.com") {
		t.Errorf("set: %s", line)
	}
	if puts[0].Stdin.Text() != "STRIPE_SECRET_KEY="+stripeValue+"\n" {
		t.Errorf("set's standard input: %d bytes", len(puts[0].Stdin))
	}
	// --yes skips unknown APP_MODE; the catalog's secret goes
	if strings.Contains(puts[1].Stdin.Text(), "APP_MODE=") || !strings.Contains(puts[1].Stdin.Text(), "STRIPE_SECRET_KEY="+otherValue+"\n") {
		t.Errorf("import's standard input: %d bytes", len(puts[1].Stdin))
	}
	for _, c := range h.Runner.Calls() {
		if strings.Contains(c, stripeValue) || strings.Contains(c, otherValue) || strings.Contains(c, "staging") {
			t.Errorf("a value is in a command line: %s", c)
		}
	}
	if out := h.Out.String() + h.Err.String(); strings.Contains(out, stripeValue) || strings.Contains(out, otherValue) {
		t.Error("a value was printed")
	}
}

// From a client on a terminal, import without a repository reads the box's (`secret list --json`, no root) and asks
// here; the values go on `secret put`'s standard input, the box's spinner relayed to this terminal.
func TestAClientAsksForTheRepositoryHere(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "abs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	Register(reg, rc)
	list := func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Describe(), "secret list --json") }
	h.Runner.OnCmd(list).Prints(`{"values": [], "repos": ["acme/api", "acme/web"]}`)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })
	file := filepath.Join(t.TempDir(), "app.env")
	if err := os.WriteFile(file, []byte("STRIPE_SECRET_KEY="+stripeValue+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader("\x1b[B\r")
	if code := h.Run(reg, "-b", "prod", "secret", "import", "--from", file, "--yes"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	var lists, puts []systest.FakeCall
	for _, c := range h.Runner.Recorded() {
		switch line := c.Cmd.Describe(); {
		case c.Cmd.Name != "ssh" || strings.Contains(line, "--abox-sudo-listing--"):
		case list(c.Cmd):
			lists = append(lists, c)
		case strings.Contains(line, "secret put"):
			puts = append(puts, c)
		}
	}
	if len(lists) != 1 || strings.Contains(lists[0].Cmd.Describe(), "sudo") {
		t.Fatalf("the list: %q", h.Runner.Calls())
	}
	if len(puts) != 1 || !strings.Contains(puts[0].Cmd.Describe(), "--client-term secret put acme/web STRIPE_SECRET_KEY=secret:api.stripe.com") ||
		puts[0].Stdin.Text() != "STRIPE_SECRET_KEY="+stripeValue+"\n" {
		t.Fatalf("the put: %q", h.Runner.Calls())
	}
	for _, c := range h.Runner.Calls() {
		if strings.Contains(c, stripeValue) {
			t.Errorf("the value is in a command line: %s", c)
		}
	}
	if strings.Contains(h.Out.String()+h.Err.String(), stripeValue) {
		t.Error("the value was printed")
	}
}
