package apply

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// Before a box's first deploy (no deployed configuration), its admin tree is the planned configuration's harness's
// (the admin's, its home from instance.json or given), never the release's default: a box installed with no harness
// has none.
func TestTheAdminTreeBeforeTheFirstDeployIsThePlannedHarnesss(t *testing.T) {
	for _, c := range []struct{ name, planned, want string }{
		{"no harness", `{"extensions":{}}`, ""},
		{"only a repo host", `{"extensions":{"github":{}}}`, ""},
		{"no admin configuration", "", ""},
		{"opencode", `{"extensions":{"opencode":{}}}`, "opencode"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, `{}`)
			files, p := w.b.S.FS, w.b.P
			p.Tree = repo(t) // the release's catalog, whose default harness is opencode
			if err := os.Remove(p.ConfigDeployed); err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(w.root, "home", "admin")
			if c.planned != "" {
				if err := os.MkdirAll(filepath.Dir(box.AdminConfigPath(home)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(box.AdminConfigPath(home), []byte(c.planned+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// with the home given (the deploy's admin source), then with the home instance.json records
			want := ""
			if c.want != "" {
				want = filepath.Join(home, ".abox", c.want)
			}
			if got := AdminSourceOf(files, p, home); got != want {
				t.Errorf("the admin source %q: want %q", got, want)
			}
			if got := AdminDirOf(files, p); got != "" {
				t.Errorf("with no admin recorded, the admin dir %q: want none", got)
			}
			instance := `{"schema":"abox/instance@1","schema_version":1,"admin":{"name":"admin","home":"` + home + `"}}` + "\n"
			if err := os.WriteFile(p.Instance, []byte(instance), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := AdminDirOf(files, p); got != c.want {
				t.Errorf("the admin dir %q: want %q", got, c.want)
			}
		})
	}
}
