package ops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// prefsWorld: the session world whose rig records each command and writes the person's files in home (its own
// writer, as the box's).
func prefsWorld(t *testing.T) (*sessionWorld, string, *[]string) {
	t.Helper()
	w := newSessionWorld(t)
	writeFile(t, w.global, "")
	home := t.TempDir()
	calls := &[]string{}
	prev := sessionRigOf
	sessionRigOf = func(ctx context.Context, d Deps) (sessionRig, error) {
		rig, err := prev(ctx, d)
		inner := rig.Run
		rig.Run = func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
			*calls = append(*calls, dir+": "+strings.Join(args, " "))
			return inner(ctx, dir, stdin, args...)
		}
		rig.WriteHome = homeWriter(ctx, d, box.DevAccount{User: "abox-dev", Group: "abox-dev", UID: "1003", Home: home})
		return rig, err
	}
	return w, home, calls
}

// The identity is set once for the person's account (git config --global, run by the rig: as the person), and the
// tui.json is written in their home (0600); the audit names the fields, never their values.
func TestSessionPrefsSetsTheIdentityAndWritesTheFile(t *testing.T) {
	w, home, calls := prefsWorld(t)
	tui := `{"theme":"tokyonight"}`
	a := SessionPrefsArgs{GitName: "Ada Lovelace", GitEmail: "ada@example.test",
		Files: map[string]string{".config/opencode/tui.json": base64.StdEncoding.EncodeToString([]byte(tui))}}
	res, err := sessionPrefs(context.Background(), w.d, a)
	if err != nil || !slices.Equal(res.Set, []string{"user.name", "user.email", ".config/opencode/tui.json"}) {
		t.Fatalf("prefs: %+v %v", res, err)
	}
	want := []string{"/: git config --global user.name Ada Lovelace", "/: git config --global user.email ada@example.test"}
	if !slices.Equal(*calls, want) {
		t.Errorf("the git calls: %q", *calls)
	}
	global, _ := os.ReadFile(w.global)
	if !strings.Contains(string(global), "name = Ada Lovelace") || !strings.Contains(string(global), "email = ada@example.test") {
		t.Errorf("the person's global config: %s", global)
	}
	path := filepath.Join(home, ".config", "opencode", "tui.json")
	got, err := os.ReadFile(path)
	if err != nil || string(got) != tui {
		t.Fatalf("tui.json: %q %v", got, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("tui.json's mode: %v", fi.Mode())
	}
	audit, _ := json.Marshal(prefsAudit(a))
	if string(audit) != `{"files":[".config/opencode/tui.json"],"git_email":true,"git_name":true}` {
		t.Errorf("the audit: %s", audit)
	}
	if op := Must("session.prefs"); !op.Root || !op.Write || !op.CLIOnly || !op.NoPage || !op.Sensitive {
		t.Errorf("the op's flags: %+v", op)
	}
	// a first clone then finds the identity
	if _, err := PrepareSession(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api"}); err != nil {
		t.Fatalf("a first open after prefs: %v", err)
	}
}

func TestSessionPrefsRefusals(t *testing.T) {
	w, home, calls := prefsWorld(t)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for name, a := range map[string]SessionPrefsArgs{
		"no name":        {GitEmail: "a@b.test"},
		"no email":       {GitName: "Ada"},
		"a blank name":   {GitName: "  ", GitEmail: "a@b.test"},
		"two lines":      {GitName: "Ada\nEve", GitEmail: "a@b.test"},
		"another file":   {GitName: "Ada", GitEmail: "a@b.test", Files: map[string]string{".bashrc": b64("{}")}},
		"not base64":     {GitName: "Ada", GitEmail: "a@b.test", Files: map[string]string{".config/opencode/tui.json": "!!"}},
		"not JSON":       {GitName: "Ada", GitEmail: "a@b.test", Files: map[string]string{".config/opencode/tui.json": b64("{")}},
		"more than 16 K": {GitName: "Ada", GitEmail: "a@b.test", Files: map[string]string{".config/opencode/tui.json": b64(`"` + strings.Repeat("a", MaxPrefsFile) + `"`)}},
	} {
		if _, err := sessionPrefs(context.Background(), w.d, a); KindOf(err) != KindBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("a refused request ran: %q", *calls)
	}
	if _, err := os.Stat(filepath.Join(home, ".config")); !os.IsNotExist(err) {
		t.Errorf("a refused request wrote: %v", err)
	}
}
