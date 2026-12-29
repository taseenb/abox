package box

import "testing"

// Zero when the file was stamped by another UTC day (the daemon is down or paused).
func TestSpendToday(t *testing.T) {
	today := "2026-11-13"
	for _, c := range []struct {
		name string
		doc  string
		want string
	}{
		{"today's spend", `{"spend_today_usd":0.42,"spend_day":"2026-11-13"}`, "0.42"},
		{"yesterday's is zero", `{"spend_today_usd":99,"spend_day":"2026-11-12"}`, "0"},
		{"no day is taken as written", `{"spend_today_usd":0.42}`, "0.42"},
		{"no spend", `{"spend_day":"2026-11-13"}`, ""},
		{"a null spend", `{"spend_today_usd":null,"spend_day":"2026-11-13"}`, ""},
		{"zero is a figure", `{"spend_today_usd":0,"spend_day":"2026-11-13"}`, "0"},
		{"under a cent keeps its places", `{"spend_today_usd":0.0071,"spend_day":"2026-11-13"}`, "0.0071"},
		{"a string is printed as written", `{"spend_today_usd":"0.50","spend_day":"2026-11-13"}`, "0.50"},
	} {
		doc, err := ReadStatusDoc([]byte(c.doc))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := doc.SpendToday(today); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPhase2Present(t *testing.T) {
	p := resolve(t, map[string]string{"ABOX_ROOT": "/r"}, nil)
	paths := Phase2Paths(p)
	if len(paths) != 2 {
		t.Fatalf("%d paths, want 2: %v", len(paths), paths)
	}
	for _, staged := range paths {
		exists := func(path string) bool { return path == staged }
		if !Phase2Present(p, exists) {
			t.Errorf("%s does not count as Phase 2", staged)
		}
	}
	if Phase2Present(p, func(string) bool { return false }) {
		t.Error("an unwired tree counts as Phase 2")
	}
}
