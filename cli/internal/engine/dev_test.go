package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// devWorld: the ext-test world with the person's account (uid 1003); its home is made by home().
func devWorld(t *testing.T) (*extWorld, string) {
	t.Helper()
	w := newExtWorld(t)
	w.env[box.DevUIDEnv] = "1003"
	return w, w.root + "/home/abox-dev"
}

func mkhome(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
}

// checkDev: the person's record and environment hold its own home and uid, and nothing of the agents'.
func checkDev(t *testing.T, w *extWorld, dev string) {
	t.Helper()
	for _, home := range []string{w.home, dev} {
		if info, err := os.Stat(filepath.Join(home, ".config/ext-test")); err != nil || !info.IsDir() || info.Mode().Perm() != 0o755 {
			t.Errorf("agents.dirs in %s: %v %v", home, info, err)
		}
	}
	r := w.state()["ext-test"].All()
	if r.Agents == nil || r.Agents.Env["EXT_TEST_HOME"] != w.home+"/.config/ext-test" {
		t.Errorf("the agents' record: %+v", r.Agents)
	}
	if r.Dev == nil || !slices.Equal(r.Dev.Path, []string{w.p.Tree + "/tools/ext-test"}) ||
		r.Dev.Env["EXT_TEST_HOME"] != dev+"/.config/ext-test" || r.Dev.Env["EXT_TEST_LEVEL"] != "low" {
		t.Errorf("the person's record: %+v", r.Dev)
	}
	environ := ext.DevEnviron(w.state(), w.e.B.Dev(), w.p.Tree)
	if !slices.Contains(environ, "HOME="+dev) || !slices.Contains(environ, "USER=abox-dev") ||
		!slices.Contains(environ, "EXT_TEST_HOME="+dev+"/.config/ext-test") {
		t.Errorf("the person's environment: %q", environ)
	}
	for _, kv := range environ {
		if strings.Contains(kv, w.home) {
			t.Errorf("the agents' home in the person's environment: %q", kv)
		}
		path, ok := strings.CutPrefix(kv, "PATH=")
		if !ok {
			continue
		}
		if dirs := strings.Split(path, ":"); dirs[0] != w.p.Tree+"/tools/ext-test" {
			t.Errorf("the extensions' folders first: %q", dirs)
		}
		for _, d := range strings.Split(path, ":") {
			if !strings.HasPrefix(d, dev+"/") && !strings.HasPrefix(d, w.p.Tree+"/") && !slices.Contains([]string{"/usr/local/bin", "/usr/bin", "/bin"}, d) {
				t.Errorf("PATH folder %s is neither the person's nor root's", d)
			}
		}
	}
}

// An extension's agents block applies to the person's account too, with its own home and uid; a removal takes both
// records off (agents.dirs stay on the box in both homes, as the agents' always have).
func TestTheAgentsBlockIsThePersonsToo(t *testing.T) {
	w, dev := devWorld(t)
	mkhome(t, dev)
	w.mustApply(w.desired(extTestConfig))
	checkDev(t, w, dev)
	if err := w.e.Remove("ext-test", false); err != nil {
		t.Fatalf("remove: %v\n%s", err, w.text())
	}
	if _, ok := w.state()["ext-test"]; ok {
		t.Errorf("the record stayed: %+v", w.state()["ext-test"])
	}
	if path, env := w.state().Dev(); len(path)+len(env) != 0 {
		t.Errorf("the person's environment after the removal: %q %v", path, env)
	}
}
