package self_test

import (
	"errors"
	"strings"
	"testing"
)

// A downgrade goes to the box first: when the box refuses (a project the older release does not know), this machine's
// abox stays as it is and nothing is downloaded for it.
func TestADowngradeTheBoxRefusesLeavesThisMachinesAbox(t *testing.T) {
	w := newWorld(t, "0.5.1")
	w.knows(true)
	w.publish("0.5.0", binary("older"))
	w.newBinaryRuns("0.5.0")
	w.boxErr = errors.New("the configuration has projects, which abox 0.5.0 does not know. Nothing was changed")
	if code := w.run("update", "--version", "0.5.0", "--yes"); code != 1 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox") != string(binary("old")) || strings.Join(w.files(t), ",") != "abox" {
		t.Fatalf("this machine's abox was replaced although the box refused: %v", w.files(t))
	}
	if len(w.upgrades) != 1 || w.upgrades[0].Version != "0.5.0" || !w.upgrades[0].Yes {
		t.Fatalf("%+v", w.upgrades)
	}
	if !strings.Contains(w.h.Err.String(), "does not know. Nothing was changed") {
		t.Fatalf("the box's refusal: %q", w.h.Err.String())
	}
}

// A downgrade the box takes: the box first, then this machine's abox; an upgrade keeps this machine first.
func TestADowngradeReplacesThisMachinesAboxAfterTheBox(t *testing.T) {
	w := newWorld(t, "0.5.1")
	w.knows(true)
	w.publish("0.5.0", binary("older"))
	w.newBinaryRuns("0.5.0")
	if code := w.run("update", "--version", "0.5.0", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.atUpgrade) != 1 || w.atUpgrade[0] != string(binary("old")) || w.read(t, "abox") != string(binary("older")) {
		t.Fatalf("the box's upgrade saw %q; this machine's abox is %q", w.atUpgrade, w.read(t, "abox"))
	}

	w = newWorld(t, "0.5.0")
	w.knows(true)
	w.publish("0.5.1", binary("new"))
	w.newBinaryRuns("0.5.1")
	if code := w.run("update", "--version", "0.5.1", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if len(w.atUpgrade) != 1 || w.atUpgrade[0] != string(binary("new")) {
		t.Fatalf("an upgrade replaces this machine's abox before the box's: %q", w.atUpgrade)
	}
}
