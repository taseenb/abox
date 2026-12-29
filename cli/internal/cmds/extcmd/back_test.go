package extcmd

import (
	"strings"
	"testing"
)

// ext update --back swaps in the tree the update replaced, with the plan and consent of an update; ext status says the
// previous tree is kept.
func TestUpdateBackSwapsThePreviousTreeIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	v1 := w.installedDigest()
	if code, out, errOut := w.run(answers("y"), "ext", "update", "outside-hello", "--from", fixtureV2(t)); code != 0 {
		t.Fatalf("update: %d %s %s", code, out, errOut)
	}
	// the fake apply records nothing: the status's JSON (its words: extflow's TestStatusSaysAPreviousTreeIsKept)
	code, out, errOut := w.run(nil, "ext", "status", "outside-hello", "--json")
	if !strings.Contains(out, `"previous":{"version":"1.0.0","kept_at":"`) {
		t.Errorf("status: %d %s %s", code, out, errOut)
	}
	code, out, errOut = w.run(answers("y"), "ext", "update", "outside-hello", "--back")
	if code != 0 || w.installedDigest() != v1 {
		t.Fatalf("--back: %d %s %s (tree %s)", code, out, errOut, w.installedDigest())
	}
	for _, want := range []string{"Outside extension outside-hello 2.0.0 -> 1.0.0: Outside hello\n",
		"Going back to 1.0.0 (the tree kept from before the update of ", "✓ Updated outside-hello 2.0.0 -> 1.0.0"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if _, out, _ := w.run(nil, "ext", "status", "outside-hello", "--json"); !strings.Contains(out, `"previous":{"version":"2.0.0",`) {
		t.Errorf("status after --back: %d %s", code, out)
	}
}

func TestUpdateBackRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"--back", "--ref", "v1"}, 2, "--back goes back to the tree kept from before the last update, so it does not take --ref, --from, --path or --staged"},
		{[]string{"--back"}, 1, "outside-hello has no previous tree: none was kept, or an apply after the update settled it. Run sudo abox ext update outside-hello --ref REF to fetch a ref"},
	} {
		code, out, errOut := w.run(nil, append([]string{"ext", "update", "outside-hello"}, c.args...)...)
		if code != c.code || !strings.Contains(out+errOut, c.says) {
			t.Errorf("%q: %d %s %s", c.args, code, out, errOut)
		}
	}
}
