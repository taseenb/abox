package client

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	synced  = "{\n  \"limits\": {}\n}\n"
	changed = "{\n  \"limits\": {},\n  \"extensions\": {\"h\": {\"models\": {\"default\": \"acme/coder\"}}}\n}\n"
)

// pullHome: a HOME whose ~/.abox/config.json is here; with record, the last sync with prod says synced was the file.
func pullHome(t *testing.T, here string, record bool) string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".abox", "config.json"), []byte(here), 0o600); err != nil {
		t.Fatal(err)
	}
	if record {
		m := syncstate.Manifest{configsync.KeyConfig: syncstate.Hash([]byte(synced))}
		if err := syncstate.Save(sys.OSFS{NoSync: true}, configsync.ClientStateFile(home, "prod"), m); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// pullClient: a client of box prod with HOME home, a command "change" that may change the box's config (PullsConfig),
// one that does not, and "pick" that may with a word and only shows without one (harness default); the box's config
// show answers boxConfig.
func pullClient(t *testing.T, home, boxConfig string) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": home, "USER": "t"})
	boxes, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := boxes.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := boxes.Save(); err != nil {
		t.Fatal(err)
	}
	Install(h.Env, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	reg := cli.NewRegistry()
	none := func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }
	reg.Add(cli.Simple(cli.Spec{Path: []string{"change"}, Summary: "c", Where: cli.OnBox, Remote: cli.RemoteInteractive, PullsConfig: true}, none),
		cli.Simple(cli.Spec{Path: []string{"look"}, Summary: "l", Where: cli.OnBox, Remote: cli.RemoteInteractive}, none),
		cli.Simple(cli.Spec{Path: []string{"pick"}, Args: "[ID]", Summary: "p", Where: cli.OnBox, Remote: cli.RemoteInteractive, PullsConfig: true,
			ShowsWithoutArgs: true}, none))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Describe(), "config show") }).Prints(boxConfig)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })
	return h, reg
}

func shows(h *clitest.Harness) int {
	n := 0
	for _, c := range h.Runner.Calls() {
		if strings.HasPrefix(c, "ssh ") && strings.Contains(c, "config show") {
			n++
		}
	}
	return n
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// After a command that may change the box's config.json, run from this machine, its copy follows the box's (as the
// admin: no sudo), so its status owes no sync; changed here too, one line names config sync; a machine that never
// synced with the box, or a command that changes nothing, asks nothing more.
func TestTheClientPullsItsConfigAfterItsOwnChange(t *testing.T) {
	home := pullHome(t, synced, true)
	h, reg := pullClient(t, home, changed)
	if code := h.Run(reg, "-b", "prod", "change"); code != 0 || !strings.Contains(h.Out.String(), "✓ ~/.abox/config.json brought up to date with the box") ||
		read(t, filepath.Join(home, ".abox", "config.json")) != changed {
		t.Fatalf("exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	for _, c := range h.Runner.Calls() {
		if strings.Contains(c, "config show") && strings.Contains(c, "sudo") {
			t.Errorf("the pull asks sudo: %s", c)
		}
		// config show prints the file itself and takes no --json (a box refuses it)
		if strings.Contains(c, "config show") && strings.Contains(c, "--json") {
			t.Errorf("the pull asks config show --json: %s", c)
		}
	}
	box := syncstate.Manifest{configsync.KeyConfig: syncstate.Hash([]byte(changed))} // the box's digest in its status
	if owed := configsync.OwedSyncs(sys.OSFS{}, home, "prod", "", box.Digest(), ""); len(owed) != 0 {
		t.Errorf("a sync is owed after the pull: %v", owed)
	}

	home = pullHome(t, "{}\n", true)
	h, reg = pullClient(t, home, changed)
	if code := h.Run(reg, "-b", "prod", "change"); code != 0 || read(t, filepath.Join(home, ".abox", "config.json")) != "{}\n" ||
		!strings.Contains(h.Out.String(), "! ~/.abox/config.json changed here too, so the box's was not brought here: abox config sync") {
		t.Fatalf("changed here: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}

	h, reg = pullClient(t, pullHome(t, synced, false), changed)
	if code := h.Run(reg, "-b", "prod", "change"); code != 0 || shows(h) != 0 || h.Out.String() != "" {
		t.Fatalf("never synced: exit %d: %q %v", code, h.Out.String(), h.Runner.Calls())
	}
	h, reg = pullClient(t, pullHome(t, synced, true), changed)
	if code := h.Run(reg, "-b", "prod", "look"); code != 0 || shows(h) != 0 {
		t.Fatalf("a command that changes nothing: exit %d: %v", code, h.Runner.Calls())
	}
}

// A command that only shows without a word (harness default) pulls nothing then, --json or not; with a word it may
// change the box's config, so the client's copy follows it (a bare harness default pulled).
func TestTheClientPullsNothingAfterABareShow(t *testing.T) {
	for _, args := range [][]string{{"pick"}, {"pick", "--json"}} {
		h, reg := pullClient(t, pullHome(t, synced, true), changed)
		if code := h.Run(reg, append([]string{"-b", "prod"}, args...)...); code != 0 || shows(h) != 0 {
			t.Errorf("%v: exit %d: %v", args, code, h.Runner.Calls())
		}
	}
	h, reg := pullClient(t, pullHome(t, synced, true), changed)
	if code := h.Run(reg, "-b", "prod", "pick", "opencode"); code != 0 || shows(h) != 1 {
		t.Errorf("with a word: exit %d: %v", code, h.Runner.Calls())
	}
}
