package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestAPresenceSaysTheHarnessAndTheUnitAndGoesWithItsUnit(t *testing.T) {
	root, files := t.TempDir(), sys.OSFS{NoSync: true}
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	c := TUI(nil, TUISpec{ID: "claude-code", Dev: dev, Root: root, Wrapper: "/x"}, "/home/abox-dev/work/secret-folder", []string{"-p", "a prompt"}, Term{})
	if err := Tell(files, root, c.Unit, os.Getgid(), PresenceOf("Claude", "acme/web", at)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(box.SessionsDir(root), c.Unit+".json")
	data, err := os.ReadFile(file)
	if want := `{"harness":"Claude","repo":"acme/web","started_at":"2026-12-26T10:00:00Z"}` + "\n"; err != nil || string(data) != want {
		t.Fatalf("%s %v, want %s", data, err, want)
	}
	for path, mode := range map[string]os.FileMode{box.SessionsDir(root): 0o750, file: 0o640} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v, want %v (%v)", path, info.Mode().Perm(), mode, err)
		}
	}
	if !slices.Contains(c.Args, "ExecStopPost=+/bin/rm -f "+file) || !strings.HasPrefix(c.Unit, "abox-dev-session-claude-code-") {
		t.Errorf("the unit %s does not remove it: %q", c.Unit, c.Args)
	}
	Untell(files, root, c.Unit)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	if p := PresenceOf("OpenCode", "shop", at); p.Project != "shop" || p.Repo != "" {
		t.Errorf("a project: %+v", p)
	}
}
