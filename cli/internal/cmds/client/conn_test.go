package client_test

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
)

func newWorld(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abc")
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
	registry.ClearDefault() // these worlds test a box named by -b; the default box has its own tests (cmds/client, cli)
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	client.RegisterDisconnect(reg, rc)
	return h, reg
}

func isControl(op string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool {
		for i, a := range c.Args {
			if a == "-O" && i+1 < len(c.Args) && c.Args[i+1] == op {
				return c.Name == "ssh"
			}
		}
		return false
	}
}

func TestDisconnectEndsTheConnectionOfTheChosenBox(t *testing.T) {
	h, reg := newWorld(t)
	h.Runner.OnCmd(isControl("check")).Complains("Master running (pid=4242)\r\n")
	h.Runner.OnCmd(isControl("exit")).Complains("Exit request sent.\r\n")
	if code := h.Run(reg, "-b", "prod", "disconnect"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if got := h.Out.String(); got != "the shared connection to prod is closed\n" {
		t.Fatalf("%q", got)
	}
}

func TestDisconnectWithNothingOpenSaysSo(t *testing.T) {
	h, reg := newWorld(t)
	h.Runner.OnCmd(isControl("check")).Exits(255).Complains("Control socket connect(x): No such file or directory\r\n")
	if code := h.Run(reg, "-b", "prod", "disconnect"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if got := h.Out.String(); got != "no connection is open to prod\n" {
		t.Fatalf("%q", got)
	}
}

func TestDisconnectNeedsABox(t *testing.T) {
	h, reg := newWorld(t)
	if code := h.Run(reg, "disconnect"); code != 2 || !strings.Contains(h.Err.String(), "needs a box") {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if len(h.Runner.Calls()) != 0 {
		t.Fatal("nothing may run without a box")
	}
}

func TestDisconnectIsListedAsABoxCommandThatRunsOnThisMachine(t *testing.T) {
	_, reg := newWorld(t)
	var found bool
	for _, c := range reg.All() {
		if c.Name() == "disconnect" {
			found = true
			if c.Remote != cli.RemoteLocal || c.Where != cli.OnBox || !c.NoJSON {
				t.Fatalf("%+v", c.Spec)
			}
		}
	}
	if !found {
		t.Fatal("not registered")
	}
}
