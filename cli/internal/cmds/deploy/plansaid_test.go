package deploy

import (
	"bytes"
	"testing"
)

// The upgrade's output after its plan drops the preflight's line and its warning rows, once, however the box's bytes
// arrive; a first line of anything else passes whole, and a line without its end is written at Close.
func TestTheUpgradeSaysThePreflightThePlanSaidOnce(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"its line and rows": {"✓ Preflight · 17 ok, 1 warning (0.1 s)\n  [warn] disk — 2 GiB free\n✓ Snapshot · /x\n  [warn] not a row now\nNext: sudo abox doctor\n",
			"✓ Snapshot · /x\n  [warn] not a row now\nNext: sudo abox doctor\n"},
		"once":        {"✓ Preflight · 17 ok\n✓ Preflight · 17 ok\n", "✓ Preflight · 17 ok\n"},
		"a failure":   {"✗ Preflight · 1 failed\n  [fail] commands — missing: sudo\n", "✗ Preflight · 1 failed\n  [fail] commands — missing: sudo\n"},
		"another box": {"Upgrade complete: abox 0.4.0 -> 0.5.0\n✓ Preflight · 17 ok\n", "Upgrade complete: abox 0.4.0 -> 0.5.0\n✓ Preflight · 17 ok\n"},
		"no line end": {"✓ Preflight · 17 ok\nNext: sudo abox doctor", "Next: sudo abox doctor"},
	} {
		for _, size := range []int{1, 3, 7, 1 << 10} {
			var out bytes.Buffer
			p := &planSaid{w: &out}
			for in := []byte(c.in); len(in) > 0; {
				n := min(size, len(in))
				if _, err := p.Write(in[:n]); err != nil {
					t.Fatal(err)
				}
				in = in[n:]
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			if out.String() != c.want {
				t.Errorf("%s, writes of %d: %q, want %q", name, size, out.String(), c.want)
			}
		}
	}
}
