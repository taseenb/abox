package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The client's words are never aliases; non-role words stay local; an alias word is at most 32 letters.
func TestAnAliasWordIsNeverACommandAndNeverATypoToTheBox(t *testing.T) {
	long32, long33 := "a"+strings.Repeat("b", 31), "a"+strings.Repeat("b", 32)
	saved := knownAlias
	knownAlias = func(w string) bool {
		return w == "claude" || w == "status" || w == "harness" || w == long32 || w == long33
	}
	t.Cleanup(func() { knownAlias = saved })
	reg := NewRegistry()
	reg.Add(Simple(Spec{Path: AliasPath, Summary: "a", Where: OnBox, Remote: RemoteInteractive, Hidden: true}, nil))
	reg.Add(Simple(Spec{Path: []string{"status"}, Summary: "s", Where: OnBox, Remote: RemoteInteractive}, nil))
	for _, args := range [][]string{{"status", "login"}, {"status"}, {"harness", "login"}, {"claude", "logn"},
		{"claude", "--key"}, {long33, "login"}} {
		if got, ok := aliasForm(reg, leadingWords(args), args); ok {
			t.Errorf("%q forwarded as %q", args, got)
		}
	}
	if _, ok := aliasForm(reg, []string{long32, "login"}, []string{long32, "login"}); !ok {
		t.Error("a 32-letter alias is not forwarded")
	}
	// only the group of the alias command is registered (no `harness alias`): nothing to forward to
	only := NewRegistry()
	only.Add(Simple(Spec{Path: []string{"harness"}, Summary: "h", Where: OnBox, Remote: RemoteInteractive}, nil))
	if got, ok := aliasForm(only, []string{"claude", "login"}, []string{"claude", "login"}); ok {
		t.Errorf("forwarded as %q with no alias command", got)
	}
}

// On a box an alias has a box (the box itself) with no --box and no default; off a box it has none.
func TestAnAliasOnABoxHasItsBox(t *testing.T) {
	for _, onABox := range []bool{true, false} {
		root := t.TempDir()
		getenv := func(k string) string { return map[string]string{"ABOX_ROOT": root}[k] }
		p, err := box.PathsFromEnv(getenv, nil)
		if err != nil {
			t.Fatal(err)
		}
		if onABox {
			if err := os.MkdirAll(filepath.Dir(p.Instance), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.Instance, []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		e := &Env{FS: sys.OSFS{NoSync: true}, Getenv: getenv}
		if e.OnABox() != onABox || e.aliasHasABox("") != onABox {
			t.Errorf("on a box %v: OnABox %v, aliasHasABox %v", onABox, e.OnABox(), e.aliasHasABox(""))
		}
		// a test's answer wins over the files (clitest's machine is no box in the release build)
		e.BoxHere = func() bool { return !onABox }
		if e.OnABox() == onABox {
			t.Errorf("on a box %v: BoxHere did not answer OnABox", onABox)
		}
	}
}
