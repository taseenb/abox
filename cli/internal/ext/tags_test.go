package ext

import "testing"

func TestNewerTagIsTheNewestVersionTagAboveTheRecordedOne(t *testing.T) {
	tags := []string{"v1.0.0", "v1.2.0", "v1.10.0", "v2.0.0-rc.1", "latest", "v1.9.9", "1.11.0", "v01.0.0", "v1.12"}
	for _, c := range []struct{ current, want string }{
		{"v1.0.0", "1.11.0"},
		{"1.11.0", ""},
		{"v1.11.0", ""},
		{"v2.0.0-beta.2", "v2.0.0-rc.1"},
		{"v2.0.0-rc.1", ""},
		{"main", ""},
		{"v1.0", ""},
	} {
		if got := NewerTag(c.current, tags); got != c.want {
			t.Errorf("NewerTag(%q) = %q, want %q", c.current, got, c.want)
		}
	}
	if got := NewerTag("v1.0.0-rc.1", []string{"v1.0.0-rc.2", "v1.0.0", "v1.0.0-rc.10"}); got != "v1.0.0" {
		t.Errorf("a release is above its pre-releases: %q", got)
	}
	if got := NewerTag("v1.0.0-rc.2", []string{"v1.0.0-rc.10", "v1.0.0-rc.9"}); got != "v1.0.0-rc.10" {
		t.Errorf("numeric pre-release parts compare as numbers: %q", got)
	}
	if TagVersion("v1.2.3") != "1.2.3" || TagVersion("1.2.3-rc.1") != "1.2.3-rc.1" || TagVersion("release-1") != "" {
		t.Error("TagVersion")
	}
}
