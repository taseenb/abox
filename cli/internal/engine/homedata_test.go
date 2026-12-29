package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// homeTree: an extension with its data in the agents' home and data hooks.
func homeTree() map[string][]byte {
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"dirs": ["/var/lib/hello"]`, `"dirs": ["~/.local/share/hello"]`, 1))
	return files
}

func homeWorld(t *testing.T) (w *extWorld, m *ext.Manifest, folder string) {
	t.Helper()
	w = newExtWorld(t)
	w.addOutside("hello", homeTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	return w, w.e.Cat["hello"], filepath.Join(w.home, ".local/share/hello")
}

// A data hook with its folders in the agents' home runs as the agents, in a sandbox where these folders are the homes'
// one content.
func TestAHookOfDataInTheAgentsHomeRunsAsThem(t *testing.T) {
	w, m, folder := homeWorld(t)
	code := 0
	runs := w.sandboxed(&code)
	dest := filepath.Join(w.root, "dump")
	if ok, err := w.e.BackupData(m, dest); !ok || err != nil {
		t.Fatal(ok, err)
	}
	_, props, _, _ := transient(t, (*runs)[0])
	for key, want := range map[string]string{"User": "abox-agent", "Group": "abox-agent", "ProtectHome": "tmpfs", "PrivatePIDs": "<none>",
		"ProtectProc": "invisible", "BindPaths": "-" + w.root + "/run/hello -" + folder + " " + dest + ":" + ext.SandboxDump} {
		if got := prop(props, key); got != want {
			t.Errorf("%s=%s, want %s", key, got, want)
		}
	}
	hidden := strings.Fields(prop(props, "InaccessiblePaths"))
	if slices.Contains(hidden, "-"+w.home) || !slices.Contains(hidden, "-"+w.p.Home) {
		t.Errorf("hidden: %q", hidden)
	}
	if there(t, folder) {
		t.Error("a backup made the folder")
	}
}

// A restore makes the folders that are missing, gives the hook a copy and leaves the source as it was.
func TestARestoreIntoTheAgentsHomeMakesTheFolderAndLendsACopy(t *testing.T) {
	w, m, folder := homeWorld(t)
	src := filepath.Join(t.TempDir(), "src")
	writeTestFile(t, filepath.Join(src, "sub/db"), "rows", 0o600)
	var lent string
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		_, props, _, _ := transient(t, c.Args)
		for _, f := range strings.Fields(prop(props, "BindPaths")) {
			if at, ok := strings.CutSuffix(f, ":"+ext.SandboxDump); ok {
				lent = at
			}
		}
		if data, err := os.ReadFile(filepath.Join(lent, "sub/db")); err != nil || string(data) != "rows" || prop(props, "User") != "abox-agent" {
			t.Errorf("the hook's copy: %q %v", data, err)
		}
		if info, err := os.Stat(filepath.Dir(lent)); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the folder above the copy: %v %v", info, err)
		}
		if info, err := os.Stat(folder); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the data folder: %v %v", info, err)
		}
		return sys.Result{}
	})
	if ok, err := w.e.RestoreData(m, src); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if lent == "" || lent == src || there(t, lent) || !there(t, filepath.Join(src, "sub/db")) {
		t.Errorf("the copy %q is left, or the source went", lent)
	}
}

// The agents own the folders above their data. No hook runs over a link there, and none over a source that a link of
// another account leads to.
func TestAHookOfDataInTheAgentsHomeFollowsNoLink(t *testing.T) {
	for _, at := range []string{".local/share/hello", ".local/share", ".local"} {
		w, m, _ := homeWorld(t)
		code := 0
		runs := w.sandboxed(&code)
		closed := t.TempDir()
		link := filepath.Join(w.home, at)
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(closed, link); err != nil {
			t.Fatal(err)
		}
		src := t.TempDir()
		writeTestFile(t, filepath.Join(src, "db"), "rows", 0o600)
		_, berr := w.e.BackupData(m, filepath.Join(w.root, "dump"))
		_, rerr := w.e.RestoreData(m, src)
		if berr == nil || rerr == nil || len(*runs) != 0 {
			t.Errorf("%s: backup %v, restore %v, runs %q", at, berr, rerr, *runs)
		}
		if made, _ := os.ReadDir(closed); len(made) != 0 {
			t.Errorf("%s: made through the link: %v", at, made)
		}
	}
	if os.Getuid() == 0 {
		return // a link of root's is the admin's own
	}
	w, m, _ := homeWorld(t)
	src := t.TempDir()
	writeTestFile(t, filepath.Join(src, "db"), "rows", 0o600)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.RestoreData(m, link); err == nil || !strings.Contains(err.Error(), "a link that root did not make") {
		t.Errorf("a source behind a link: %v", err)
	}
}

// What a hook leaves in the dump folder is made root's; a link there fails the backup.
func TestALinkInTheDumpFailsTheBackup(t *testing.T) {
	w, m, _ := homeWorld(t)
	dest := filepath.Join(w.root, "dump")
	w.run.On("systemd-run").Responds(func(sys.Cmd) sys.Result {
		_ = os.Symlink("/etc/passwd", filepath.Join(dest, "db"))
		return sys.Result{}
	})
	if _, err := w.e.BackupData(m, dest); err == nil || !strings.Contains(err.Error(), "is not a regular file or a folder") {
		t.Errorf("%v", err)
	}
}
