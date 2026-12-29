package config

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// recorder is a box whose state is the far side's and whose write is only noted.
type recorder struct {
	far
	put []string
}

func (r *recorder) write(_ context.Context, a ops.ConfigWriteArgs) (*ops.ConfigWritten, error) {
	r.put = append(r.put, slices.Collect(maps.Keys(a.Put))...)
	return &ops.ConfigWritten{Applied: true}, nil
}

// The box names the harness's admin folder: any other folder than a harness's own is refused, and none of its files is
// sent.
func TestSyncReadsOnlyAHarnessesOwnFolder(t *testing.T) {
	for dir, ok := range map[string]bool{"opencode": true, "../keys": false, "..": false, ".": false, "a/b": false, "/keys": false,
		"state": false, "backups": false, "skills": false, "prompts": false, "cache": false, "drafts": false} {
		home := t.TempDir()
		for _, file := range []string{"keys/id", ".abox/a/b/x", ".abox/state/other/config.json", ".abox/skills/x/SKILL.md", ".abox/opencode/agent/x.md"} {
			at := filepath.Join(home, filepath.FromSlash(file))
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(at, []byte("mine\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		h := clitest.New(map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_RUNTIME_DIR": home})
		h.Env.BoxName = "prod"
		state, _ := json.Marshal(ops.ConfigSyncState{AdminDir: dir, Files: syncstate.Manifest{}, Content: map[string][]byte{}})
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(string(state))
		rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
		s := &recorder{far: far{e: h.Env, client: rc, box: remote.Box{Name: "prod", Dest: "admin@box.example.com"}}}
		_, err := runSync(context.Background(), h.Env, where{home: home}, s, &syncRequest{yes: true})
		if (err == nil) != ok || (len(s.put) > 0) != ok {
			t.Errorf("%q: sent %q, %v", dir, s.put, err)
		}
	}
}
