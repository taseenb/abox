package ops

import "testing"

// A run named by its last 8 hex digits is the one run whose id ends with them; a full id passes as is.
func TestResolveRun(t *testing.T) {
	a, b, c := "20261117100000000-0123abcd", "20261117110000000-4567ef01", "20261118090000000-4567ef01"
	ids := []string{a, b, b, c, "r1-0123abcd"}
	for _, x := range []struct{ arg, want, err string }{
		{a, a, ""},
		{"20261119000000000-ffffffff", "20261119000000000-ffffffff", ""},
		{"0123abcd", a, ""},
		{"deadbeef", "", "no run ends with deadbeef"},
		{"4567ef01", "", "4567ef01 matches 2 runs: " + b + ", " + c + ". Name the full id"},
		{"0123ABCD", "", "RUN is not a run id: 17 digits, a dash and 8 hex digits, or its last 8 hex digits. Run abox history to list them"},
		{"abcd", "", "RUN is not a run id: 17 digits, a dash and 8 hex digits, or its last 8 hex digits. Run abox history to list them"},
	} {
		got, err := ResolveRun(x.arg, ids)
		if got != x.want || (err == nil) != (x.err == "") || (err != nil && err.Error() != x.err) {
			t.Errorf("%s: %q %v", x.arg, got, err)
		}
		if err != nil && x.arg != "0123ABCD" && x.arg != "abcd" && KindOf(err) != KindRefused {
			t.Errorf("%s: kind %v", x.arg, KindOf(err))
		}
	}
	if _, err := taskTarget("", "0123abcd"); err == nil || KindOf(err) != KindBadRequest {
		t.Errorf("agentd is sent full ids only: %v", err)
	}
}
