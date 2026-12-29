package render

import "testing"

// The default box's hints are `abox VERB`; another box's name it.
func TestHintForTheDefaultBoxNamesNoBox(t *testing.T) {
	cases := []struct {
		r    *Renderer
		want string
	}{
		{&Renderer{Box: "box-1", BoxIsDefault: true}, "abox doctor"},
		{&Renderer{Box: "box-1"}, "abox -b box-1 doctor"},
		{&Renderer{}, "sudo abox doctor"},
	}
	for _, c := range cases {
		if got := c.r.Hint(true, "doctor"); got != c.want {
			t.Errorf("Hint(%+v) = %q, want %q", *c.r, got, c.want)
		}
	}
}
