package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/config"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// clientSync: a client whose box prod answers config state with boxConfig (the box's side) and accepts config write;
// home holds this machine's ~/.abox.
func clientSync(t *testing.T, boxConfig string) (h *clitest.Harness, reg *cli.Registry, home string) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg, home := t.TempDir(), t.TempDir()
	h = clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": home, "USER": "t"})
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
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg = cli.NewRegistry()
	config.Register(reg, rc)
	state, _ := json.Marshal(ops.ConfigSyncState{Digest: "d", Files: syncstate.Manifest{configsync.KeyConfig: syncstate.Hash([]byte(boxConfig))},
		Content: map[string][]byte{configsync.KeyConfig: []byte(boxConfig)}})
	written, _ := json.Marshal(ops.ConfigWritten{Written: []string{configsync.KeyConfig}, Applied: true})
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Describe(), "config state") }).Prints(string(state))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && strings.Contains(c.Describe(), "config write") }).Prints(string(written))
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" })
	return h, reg, home
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// configWrites: the config write requests that ran (sudo's probe carries the words and runs nothing).
func configWrites(h *clitest.Harness) int {
	n := 0
	for _, c := range h.Runner.Recorded() {
		d := c.Cmd.Describe()
		if c.Cmd.Name == "ssh" && strings.Contains(d, "config write") && !strings.Contains(d, "--abox-sudo-listing--") {
			n++
		}
	}
	return n
}

// From a client the per-key merge's base is this machine's copy of the last sync's config.json, taken only when its hash
// is the record's (baseConfigOf): a stale copy merges nothing, so a file changed on both sides stays a conflict.
func TestAClientsStaleBaseIsNotMerged(t *testing.T) {
	const base, local, box = `{"a": 1, "b": 1}`, `{"a": 2, "b": 1}`, `{"a": 1, "b": 2}`
	for _, c := range []struct {
		name, kept string
		merged     bool
	}{{"the last sync's copy", base, true}, {"a stale copy", base + "\n", false}} {
		t.Run(c.name, func(t *testing.T) {
			h, reg, home := clientSync(t, box)
			writeFile(t, filepath.Join(home, ".abox", "config.json"), local)
			if err := syncstate.Save(h.Env.FS, configsync.ClientStateFile(home, "prod"),
				syncstate.Manifest{configsync.KeyConfig: syncstate.Hash([]byte(base))}); err != nil {
				t.Fatal(err)
			}
			writeFile(t, configsync.ClientBaseFile(home, "prod"), c.kept)
			code := h.Run(reg, "-b", "prod", "config", "sync", "--yes")
			out, errOut := h.Out.String(), h.Err.String()
			if !c.merged {
				if code != 1 || !strings.Contains(errOut, "--prefer local|box") || strings.Contains(out, "merged") || configWrites(h) != 0 {
					t.Fatalf("a stale base: exit %d %q %q", code, out, errOut)
				}
				return
			}
			got, _ := os.ReadFile(filepath.Join(home, ".abox", "config.json"))
			if code != 0 || !strings.Contains(out, "its keys were merged one by one") || string(got) != `{"a": 2, "b": 2}` || configWrites(h) != 1 {
				t.Fatalf("the last sync's base: exit %d %q %q %s", code, out, errOut, got)
			}
		})
	}
}

// From a client -v reaches the box once, on both of its halves (the box's apply log is then said as it comes).
func TestAClientsSyncSendsVerboseOnce(t *testing.T) {
	const same = `{"a": 1}`
	h, reg, home := clientSync(t, same)
	writeFile(t, filepath.Join(home, ".abox", "config.json"), same)
	if code := h.Run(reg, "-v", "-b", "prod", "config", "sync", "--yes"); code != 0 {
		t.Fatalf("exit %d %q %q", code, h.Out.String(), h.Err.String())
	}
	for _, verb := range []string{"config state", "config write"} {
		n := 0
		for _, c := range h.Runner.Recorded() {
			if d := c.Cmd.Describe(); c.Cmd.Name == "ssh" && strings.Contains(d, verb) && !strings.Contains(d, "--abox-sudo-listing--") {
				n++
				if words := d[strings.LastIndex(d, "' sh ")+5:]; !strings.HasPrefix(words, "-v "+verb) || strings.Count(words, "-v") != 1 {
					t.Errorf("%s: %s", verb, d)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s ran %d times", verb, n)
		}
	}
}
