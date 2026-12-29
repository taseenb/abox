package diag_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	diagcmd "github.com/taseenb/abox/cli/internal/cmds/diag"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// clientWorld: box prod registered; the box answers through the ssh stubs.
func clientWorld(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	reg, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	reg.ClearDefault()
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	client.Install(h.Env, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	r := cli.NewRegistry()
	r.Add(diagcmd.Commands()...)
	return h, r
}

func lastArg(c sys.Cmd) string { return c.Args[len(c.Args)-1] }

const boxStatus = `{"version":"0.18.2","at":"2026-11-29T10:00:00Z","manifest":{"path":"/etc/abox/instance.json","state":"ok"},` +
	`"tools":"/opt/abox","deployed":{"path":"/etc/abox/config.json","state":"valid"},"model":{"ref":"p/m","provider":"p","key_sealed":false},` +
	`"phase":2,"units":[],"paused":false,"paused_file":"/x","status_file":"missing"}`

// From a client status runs with sudo on the box (the run state is root's) and its hints are the client's commands.
func TestStatusFromAClientRunsAsRootAndHintsTheClientsCommands(t *testing.T) {
	h, reg := clientWorld(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(lastArg(c), "exec sudo -n abox") && strings.HasSuffix(lastArg(c), " sh status --json")
	}).Prints(boxStatus + "\n")
	if code := h.Run(reg, "-b", "prod", "status"); code != 0 {
		t.Fatalf("exit %d, stderr %q, calls %v", code, h.Err.String(), h.Runner.Calls())
	}
	out := h.Out.String()
	for _, want := range []string{"\nTHIS MACHINE\n  Client      abox ", "\nBOX  prod · admin@box.example.com · abox 0.18.2\n",
		"\n✗ No key for provider p, which the default model uses. Run abox -b prod provider login p\n", "Next: abox -b prod doctor\n",
		"More detail: abox -b prod status -v\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sudo abox") || h.Err.String() != "" {
		t.Errorf("a client printed a box's command, or a note:\n%s\nstderr %q", out, h.Err.String())
	}
}

// -v reaches the box (its answer is the same JSON) and the client prints the details.
func TestStatusVerboseFromAClientPrintsTheDetails(t *testing.T) {
	h, reg := clientWorld(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.HasSuffix(lastArg(c), " sh -v status --json") // -v once, before the verb
	}).Prints(boxStatus + "\n")
	if code := h.Run(reg, "-b", "prod", "status", "-v"); code != 0 {
		t.Fatalf("exit %d, stderr %q, calls %v", code, h.Err.String(), h.Runner.Calls())
	}
	if out := h.Out.String(); !strings.Contains(out, "\nDETAILS\n  Tools:      /opt/abox\n  Manifest:   /etc/abox/instance.json\n") {
		t.Errorf("no details:\n%s", out)
	}
}

func TestAnInvalidManifestFromAClientIsShownAndExitsOne(t *testing.T) {
	h, reg := clientWorld(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.HasSuffix(lastArg(c), " sh status --json") }).
		Prints(`{"version":"0.18.2","at":"2026-11-29T10:00:00Z","manifest":{"path":"/etc/abox/instance.json","state":"invalid"},"tools":"","deployed":{"path":"","state":""},"phase":0,"units":null,"paused":false,"paused_file":"","status_file":""}` + "\n").Exits(1)
	if code := h.Run(reg, "-b", "prod", "status"); code != 1 {
		t.Fatalf("exit %d, stderr %q", code, h.Err.String())
	}
	if !strings.Contains(h.Out.String(), "INVALID manifest /etc/abox/instance.json") {
		t.Errorf("stdout %q, stderr %q", h.Out.String(), h.Err.String())
	}
}
