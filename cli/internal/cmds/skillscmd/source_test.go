package skillscmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Root's clone on a box is in a new folder right below /tmp, whatever is there already.
func TestABoxsCloneHasAFolderOfItsOwn(t *testing.T) {
	w := newWorld(t)
	tmp := filepath.Join(w.root, "tmp")
	if err := os.MkdirAll(filepath.Join(tmp, "abox-skills-cache"), 0o777); err != nil {
		t.Fatal(err)
	}
	var parent string
	var mode os.FileMode
	w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" }).Responds(func(c sys.Cmd) sys.Result {
		clone := filepath.Dir(c.Args[len(c.Args)-1])
		if info, err := os.Stat(clone); err == nil {
			parent, mode = filepath.Dir(clone), info.Mode().Perm()
		}
		return sys.Result{ExitCode: 1}
	})
	if code, _, _ := w.run("", "skills", "add", "https://git.example.com/a/b"); code != 1 || parent != tmp || mode != 0o700 {
		t.Errorf("exit %d: cloned below %q (%v), want a new folder right below %q", code, parent, mode, tmp)
	}
}

// A URL with a password never reaches git, the screen or an error; an SSH URL's user is no secret.
func TestAddRefusesAPasswordInTheURL(t *testing.T) {
	word := strings.Repeat("invented", 2)
	for _, c := range []struct {
		url     string
		refused bool
	}{
		{"https://user:" + word + "@git.example.com/a/b", true}, {"https://" + word + "@git.example.com/a/b#sub", true},
		{"ssh://git:" + word + "@git.example.com/a/b", true}, {"ssh://git@git.example.com/a/b", false}, {"https://git.example.com/a@b/c", false},
	} {
		w := newWorld(t)
		if err := os.MkdirAll(filepath.Join(w.root, "tmp"), 0o777); err != nil {
			t.Fatal(err)
		}
		w.h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" }).Exits(1)
		code, out, errOut := w.run("", "skills", "add", c.url)
		ran := slices.ContainsFunc(w.h.Runner.Calls(), func(s string) bool { return strings.HasPrefix(s, "git ") })
		if code != 1 || ran == c.refused || strings.Contains(errOut, "must not hold a user or a password") != c.refused {
			t.Errorf("%s: exit %d, git ran: %v, %q", c.url, code, ran, errOut)
		}
		if strings.Contains(out+errOut, word) {
			t.Errorf("%s: the password is shown: %q %q", c.url, out, errOut)
		}
	}
}
