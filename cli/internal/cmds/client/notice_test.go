package client

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A box's status gets this machine's part; a stale config digest is one sync owed, which status says among its warnings
// (nothing on stderr); in sync none; under --json the notice is the answer's field; a box that sends no digests owes
// nothing.
func TestAStatusGetsThisMachinesPartAndTheSyncsOwed(t *testing.T) {
	home := t.TempDir()
	h := clitest.New(map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config")})
	file := filepath.Join(home, ".abox", "config.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mine := syncstate.Manifest{"config.json": syncstate.Hash([]byte("{}\n"))}
	if err := syncstate.Save(sys.OSFS{NoSync: true}, configsync.ClientStateFile(home, "prod"), mine); err != nil {
		t.Fatal(err)
	}
	client := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	box := remote.Box{Name: "prod", Dest: "admin@box.example.com"}
	status := func(config string) *diag.StatusData {
		return &diag.StatusData{Sync: &diag.StatusSync{Config: config, Skills: syncstate.Manifest{}.Digest()}}
	}

	sd := status(mine.Digest())
	statusClient(h.Env, client, box, sd)
	if len(sd.Sync.Owed) != 0 || sd.Sync.Notice != "" {
		t.Fatalf("in sync: %+v", sd.Sync)
	}
	c := sd.Client
	if c == nil || c.Version != buildinfo.Version || c.Box != "prod" || c.Dest != "admin@box.example.com" || c.Config != file ||
		c.Home != home || c.Boxes != filepath.Join(home, ".config", "abox", "boxes.json") {
		t.Fatalf("this machine's part: %+v", c)
	}

	sd = status(syncstate.Manifest{"config.json": "other"}.Digest())
	statusClient(h.Env, client, box, sd)
	if !reflect.DeepEqual(sd.Sync.Owed, []configsync.Owed{{What: "config", Where: "on the box"}}) ||
		sd.Sync.Notice != "config: changed on the box: abox -b prod config sync" || h.Err.String() != "" {
		t.Fatalf("stale: %+v, stderr %q", sd.Sync, h.Err.String())
	}
	if got := diag.Render(sd, nil).Text; !strings.Contains(got, "\n! Config changed on the box. Run sudo abox config sync\n") {
		t.Errorf("the owed sync is not a warning:\n%s", got)
	}

	// a folder that is no harness's own is never read, so nothing is owed for it
	sd = status("other")
	sd.Sync.AdminDir = "../.ssh"
	statusClient(h.Env, client, box, sd)
	if len(sd.Sync.Owed) != 0 || sd.Client == nil {
		t.Fatalf("another folder: %+v", sd.Sync)
	}

	// no digests: nothing is owed
	sd = &diag.StatusData{}
	statusClient(h.Env, client, box, sd)
	if sd.Sync != nil || sd.Client == nil {
		t.Fatalf("no digests: %+v", sd)
	}
}
