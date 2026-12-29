package skillscmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// conflicted: review here and in the store, its note different on each side (no sync yet): a conflict; mine is the
// local folder.
func conflicted(t *testing.T) (w *world, mine string) {
	t.Helper()
	w = newWorld(t)
	there := filepath.Join(t.TempDir(), "there")
	w.skill(there, "review")
	if err := os.WriteFile(filepath.Join(there, "review", "refs", "notes.md"), []byte("box\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := w.run("", "skills", "add", filepath.Join(there, "review")); code != 0 {
		t.Fatalf("add: exit %d %q %q", code, out, errOut)
	}
	mine = filepath.Join(w.home, ".abox", "skills")
	w.skill(mine, "review")
	return w, mine
}

// note: review's note here and in the store.
func (w *world) note(mine string) (here, box string) {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(mine, "review", "refs", "notes.md"))
	if err != nil {
		w.t.Fatal(err)
	}
	st, err := local{e: w.h.Env}.state(context.Background(), true)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, r := range st.Skills {
		if r.Name == "review" {
			box = string(r.Content["refs/notes.md"])
		}
	}
	return string(data), box
}

// A conflict answered [s]kip (or Ctrl-D) cancels the sync: "nothing was synced", exit 1, neither side written, no record, no
// backup; Ctrl-C at the question is exit 130; [l]ocal still syncs.
func TestSyncSkipCancels(t *testing.T) {
	for _, c := range []struct {
		name    string
		answers []string
		fail    error
		code    int
	}{{"skip", []string{"s"}, nil, 1}, {"Ctrl-D", nil, sys.ErrNoInput, 1}, {"Ctrl-C", nil, sys.ErrInterrupted, 130}} {
		t.Run(c.name, func(t *testing.T) {
			w, mine := conflicted(t)
			w.h.Prompt.Answers, w.h.Prompt.Fail = c.answers, c.fail
			code, out, errOut := w.term("", "skills", "sync")
			if code != c.code || strings.Contains(out, "in sync") || strings.Contains(out, "nothing was synced\n") != (c.code == 1) {
				t.Fatalf("exit %d %q %q", code, out, errOut)
			}
			if here, box := w.note(mine); here != "notes\n" || box != "box\n" {
				t.Fatalf("a side changed: %q %q", here, box)
			}
			for _, p := range []string{stateFile(where{home: w.home}, "local"), filepath.Join(w.home, ".abox", "backups")} {
				if _, err := os.Stat(p); !os.IsNotExist(err) {
					t.Fatalf("%s: %v", p, err)
				}
			}
		})
	}
	w, mine := conflicted(t)
	w.h.Prompt.Answers = []string{"x", "l", "y"}
	code, out, errOut := w.term("", "skills", "sync")
	if here, box := w.note(mine); code != 0 || here != "notes\n" || box != "notes\n" {
		t.Fatalf("local: exit %d %q %q (%q %q)", code, out, errOut, here, box)
	}
	if _, err := os.Stat(stateFile(where{home: w.home}, "local")); err != nil {
		t.Fatalf("no record after a sync: %v", err)
	}
	code, out, _ = w.run("", "skills", "sync", "--json")
	if code != 0 || !strings.Contains(out, `"pushed"`) || strings.Contains(out, `"kept"`) {
		t.Fatalf("--json: exit %d %q", code, out)
	}
}

// The default folder deleted since the last sync is no removal: the box keeps its skills and they come back here.
func TestSyncBringsTheSkillsBackWhenTheDefaultFolderIsGone(t *testing.T) {
	w, mine := conflicted(t)
	if code, _, errOut := w.run("", "skills", "sync", "--prefer", "local", "--yes"); code != 0 {
		t.Fatalf("the first sync: exit %d %q", code, errOut)
	}
	before := w.stored()
	if err := os.RemoveAll(mine); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := w.run("", "skills", "sync", "--yes"); code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if got := w.stored(); got != before {
		t.Errorf("the box's skills %q, want %q", got, before)
	}
	if _, err := os.Stat(filepath.Join(mine, "review", "SKILL.md")); err != nil {
		t.Errorf("the skill is not back: %v", err)
	}
}

// A DIR that is not there (mistyped) is refused, naming it, with the box's skills left alone; an empty one that is there
// keeps the question.
func TestSyncRefusesAFolderThatIsNotThere(t *testing.T) {
	w, mine := conflicted(t)
	if code, _, errOut := w.run("", "skills", "sync", "--prefer", "local", "--yes"); code != 0 {
		t.Fatalf("the first sync: exit %d %q", code, errOut)
	}
	typo := mine + "-typo"
	code, out, errOut := w.run("", "skills", "sync", typo, "--yes")
	if code != 1 || !strings.Contains(errOut, "the folder "+typo+" does not exist, so nothing was synced") {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	if got := w.stored(); !strings.Contains(got, "review=") {
		t.Errorf("the box's skills after a mistyped DIR: %q", got)
	}
	if err := os.Mkdir(typo, 0o755); err != nil {
		t.Fatal(err)
	}
	w.h.Prompt.Answers = []string{"n"}
	if code, out, _ := w.term("", "skills", "sync", typo); code != 1 || !strings.Contains(out, "review/SKILL.md (removed)") || !strings.Contains(out, "nothing was synced") {
		t.Errorf("an empty DIR: exit %d %q", code, out)
	}
}

// A box's skill whose name or file leads out of the skills folder is refused before anything is written here.
func TestSyncRefusesNamesThatLeadOutOfTheFolder(t *testing.T) {
	data := []byte("from the box\n")
	for _, c := range []struct{ name, listed, sent string }{
		{"..", ".zshenv", ".zshenv"}, {"../..", ".zshenv", ".zshenv"}, {"a/b", "SKILL.md", "SKILL.md"}, {"/abs", "SKILL.md", "SKILL.md"},
		{"good", "../../../.zshenv", "../../../.zshenv"}, {"good", "/x", "/x"}, {"good", "SKILL.md", "../x"},
	} {
		home := t.TempDir()
		own := filepath.Join(home, ".zshenv")
		if err := os.WriteFile(own, []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := clitest.New(map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_RUNTIME_DIR": home})
		h.Env.BoxName = "prod"
		state, _ := json.Marshal(ops.SkillsState{Skills: []ops.SkillRow{{Name: c.name, Owner: "admin",
			Files: syncstate.Manifest{c.listed: syncstate.Hash(data)}, Content: map[string][]byte{c.sent: data}}}})
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints(string(state))
		rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
		w, s := where{home: home}, far{e: h.Env, client: rc, box: remote.Box{Name: "prod", Dest: "admin@box.example.com"}}
		st, err := s.state(context.Background(), true)
		if err == nil { // what the sync would do with it
			v, rerr := readViews(h.Env, w, s, defaultDir(w), st)
			if rerr != nil {
				t.Fatal(rerr)
			}
			_, _ = v.sync(context.Background(), h.Env, w, s, &syncRequest{yes: true})
		}
		if err == nil || !strings.Contains(err.Error(), "the box's list of skills is refused") {
			t.Errorf("%q %q %q: %v", c.name, c.listed, c.sent, err)
		}
		if got, _ := os.ReadFile(own); string(got) != "mine\n" {
			t.Errorf("%q %q: a file outside the skills folder now holds %q", c.name, c.listed, got)
		}
	}
}
