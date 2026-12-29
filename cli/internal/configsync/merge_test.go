package configsync

import (
	"slices"
	"testing"
)

// The merged file is local's, edited (its layout kept: Edited).
func TestMergeConfigPerKey(t *testing.T) {
	base := `{"a": 1, "b": {"x": 1, "y": 2}, "c": [1], "gone": true}`
	for _, c := range []struct {
		name, local, box, want string
		conflicts              []string
	}{
		{"one side each", `{"a": 2, "b": {"x": 1, "y": 2}, "c": [1], "gone": true}`, `{"a": 1, "b": {"x": 1, "y": 3}, "c": [1]}`,
			`{"a": 2, "b": {"x": 1, "y": 3}, "c": [1]}`, nil},
		{"both inside an object", `{"a": 1, "b": {"x": 5, "y": 2}, "c": [1], "gone": true}`, `{"a": 1, "b": {"x": 1, "y": 2, "z": 0}, "c": [1], "gone": true}`,
			`{"a": 1, "b": {"x": 5, "y": 2, "z": 0}, "c": [1], "gone": true}`, nil},
		{"same key differently", `{"a": 2, "b": {"x": 7}, "c": [2]}`, `{"a": 3, "b": {"x": 8}, "c": [1, 2]}`, "", []string{"a", "b.x", "c"}},
		{"removed here, changed there", `{"a": 1, "b": {"x": 1, "y": 2}, "c": [1]}`, `{"a": 1, "b": {"x": 1, "y": 2}, "c": [1], "gone": false}`, "", []string{"gone"}},
	} {
		got, conflicts, ok := MergeConfig([]byte(base), []byte(c.local), []byte(c.box))
		if !ok || string(got) != c.want || !slices.Equal(conflicts, c.conflicts) {
			t.Errorf("%s: %v %q %v", c.name, ok, got, conflicts)
		}
	}
	if _, _, ok := MergeConfig([]byte(base), []byte(`[1]`), []byte(`{}`)); ok {
		t.Error("an array was merged as an object")
	}
	if _, _, ok := MergeConfig([]byte(base), []byte(`{"a": 1} {"a": 2}`), []byte(`{}`)); ok {
		t.Error("a file with data after its object was merged")
	}
	// an object on one side and a scalar on the other, both changed: a conflict, never a merge into nothing
	got, conflicts, ok := MergeConfig([]byte(base), []byte(`{"b": {"x": 9}}`), []byte(`{"b": 5}`))
	if !ok || got != nil || !slices.Equal(conflicts, []string{"b"}) {
		t.Errorf("object against a scalar: %v %v", ok, conflicts)
	}
	// a tab-indented local file keeps its tabs and key order; the box's new key comes after its neighbours
	local := "{\n\t\"c\": [1],\n\t\"a\": 2,\n\t\"b\": {\"x\": 1, \"y\": 2},\n\t\"gone\": true\n}\n"
	got, conflicts, ok = MergeConfig([]byte(base), []byte(local), []byte("{\n  \"a\": 1,\n  \"b\": {\"x\": 1, \"y\": 2, \"w\": 4},\n  \"c\": [1],\n  \"gone\": true\n}"))
	if want := "{\n\t\"c\": [1],\n\t\"a\": 2,\n\t\"b\": {\"x\": 1, \"y\": 2, \"w\": 4},\n\t\"gone\": true\n}\n"; !ok || len(conflicts) > 0 || string(got) != want {
		t.Errorf("tabs: %v %v %q", ok, conflicts, got)
	}
}
