package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cmds/config"
)

// tabbed: the fixture re-indented with tabs, its keys as written (not sorted): a layout no abox writer makes.
func tabbed(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := json.Indent(&b, bytes.TrimSpace(data), "", "\t"); err != nil {
		t.Fatal(err)
	}
	return append(b.Bytes(), '\n')
}

// A box-side change of one value (its file re-formatted as the box's own writers format it) comes here as an edit of the
// admin's file: the tabs and the key order stay; a sync with nothing to move leaves the file and its time as they are.
func TestConfigSyncKeepsTheAdminsLayout(t *testing.T) {
	w := syncWorld(t)
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	mine := tabbed(t, w.readBytes(w.src))
	w.write(w.src, mine, 0o600)
	w.write(deployed, mine, 0o644)
	w.record()

	var v map[string]any
	if err := json.Unmarshal(mine, &v); err != nil {
		t.Fatal(err)
	}
	v["mentions"].(map[string]any)["prefix"] = "/box"
	boxs, _ := json.MarshalIndent(v, "", "  ") // two spaces, keys sorted
	w.write(deployed, append(boxs, '\n'), 0o644)
	want := bytes.Replace(mine, []byte(`"prefix": "/abox"`), []byte(`"prefix": "/box"`), 1)
	if bytes.Equal(want, mine) {
		t.Fatal("the fixture has no /abox prefix")
	}
	if code, out, errOut := w.run("config", "sync", "--yes"); code != 0 {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if got := w.readBytes(w.src); !bytes.Equal(got, want) {
		t.Fatalf("the admin's file lost its layout:\n%s", got)
	}
	if got := w.readBytes(deployed); !bytes.Equal(got, want) {
		t.Fatalf("the box's copy is not the admin's:\n%s", got)
	}

	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(w.src, old, old); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := w.run("config", "sync", "--yes"); code != 0 || !strings.Contains(out, "are in sync") {
		t.Fatalf("again: exit %d %q %q", code, out, errOut)
	}
	info, err := os.Stat(w.src)
	if err != nil || !info.ModTime().Equal(old) || !bytes.Equal(w.readBytes(w.src), want) {
		t.Fatalf("a sync with nothing to move touched the admin's file: %v %v", info.ModTime(), err)
	}
}

// A box whose copy differs from the admin's in its layout only gets the admin's (nothing is written here).
func TestConfigSyncSendsALayoutOnlyDifference(t *testing.T) {
	w := syncWorld(t)
	deployed := filepath.Join(w.root, "etc", "abox", "config.json")
	mine := tabbed(t, w.readBytes(w.src))
	w.write(w.src, mine, 0o600)
	w.write(deployed, mine, 0o644)
	w.record()
	var b bytes.Buffer
	if err := json.Indent(&b, bytes.TrimSpace(mine), "", "    "); err != nil {
		t.Fatal(err)
	}
	w.write(deployed, b.Bytes(), 0o644)
	code, out, errOut := w.run("config", "sync", "--yes")
	if code != 0 || !strings.Contains(out, "config: sent 1 file to the box and brought 0") || !bytes.Equal(w.readBytes(w.src), mine) ||
		!bytes.Equal(w.readBytes(deployed), mine) {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
}

// quietWorld: a sync world whose apply says a long line (an info helper's), and fails when failApply is set.
func quietWorld(t *testing.T) (*world, *bool) {
	t.Helper()
	w := syncWorld(t)
	fail := new(bool)
	t.Cleanup(config.SetApplyStep(func(_ context.Context, b *apply.Box, source string) error {
		b.Started = true
		b.Info("deployed %s (the apply's log)", source)
		if *fail {
			return errors.New("the fake apply failed")
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		return os.WriteFile(b.P.ConfigDeployed, data, 0o644)
	}))
	return w, fail
}

// The sync says its steps and a summary; the apply's log is the details: with -v as it comes, after a failure under
// "Details:".
func TestConfigSyncIsQuiet(t *testing.T) {
	w, fail := quietWorld(t)
	change := func(prefix string) {
		w.write(w.src, []byte(strings.Replace(w.read(w.src), `"prefix": "/abox"`, `"prefix": "`+prefix+`"`, 1)), 0o600)
	}
	change("/one")
	code, out, errOut := w.run("config", "sync", "--yes")
	if code != 0 || !strings.Contains(out, "✓ Applied · nothing to restart\n") || !strings.Contains(out, "config: sent 1 file to the box and brought 0") ||
		strings.Contains(out+errOut, "the apply's log") {
		t.Fatalf("quiet: exit %d %q %q", code, out, errOut)
	}
	w.write(w.src, []byte(strings.Replace(w.read(w.src), `"/one"`, `"/abox"`, 1)), 0o600)
	code, out, errOut = w.run("-v", "config", "sync", "--yes")
	if code != 0 || !strings.Contains(out, "the apply's log") || !strings.Contains(out, "✓ Applied") {
		t.Fatalf("-v: exit %d %q %q", code, out, errOut)
	}
	change("/two")
	*fail = true
	code, out, errOut = w.run("config", "sync", "--yes")
	if code != 1 || !strings.Contains(out, "✗ The configuration was not applied") || !strings.Contains(errOut, "Details:\n") ||
		!strings.Contains(errOut, "the apply's log") {
		t.Fatalf("a failure: exit %d %q %q", code, out, errOut)
	}
}

// --dry-run shows what the apply would change (asked for): the plan's lines are not held back.
func TestConfigSyncDryRunShowsThePlan(t *testing.T) {
	w := syncWorld(t)
	w.record()
	code, out, errOut := w.run("config", "sync", "--dry-run")
	if code != 0 || !strings.Contains(out, "dry run: nothing will be changed") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
}
