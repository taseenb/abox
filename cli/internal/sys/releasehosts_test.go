package sys

import (
	"net/url"
	"testing"
)

func TestRedirectsStayInTheClassOfTheFirstURL(t *testing.T) {
	hosts := ReleaseHosts
	u := func(s string) *url.URL { p, _ := url.Parse(s); return p }
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"https://github.com/a", "https://objects.githubusercontent.com/b", true},
		{"https://github.com/a", "https://release-assets.githubusercontent.com/b", true},
		{"https://github.com/a", "https://evil.example.com/b", false},
		{"https://github.com/a", "http://objects.githubusercontent.com/b", false}, // a downgrade
		{"https://github.com/a", "http://127.0.0.1:9/b", false},                   // a way into this machine
		{"https://github.com/a", "https://127.0.0.1/b", false},
		{"http://127.0.0.1:9/a", "http://127.0.0.1:9/b", true},
		{"http://127.0.0.1:9/a", "https://github.com/b", false},
	} {
		err := checkRedirect(u(c.from), u(c.to), hosts)
		if (err == nil) != c.ok {
			t.Errorf("%s -> %s: ok=%v, got %v", c.from, c.to, c.ok, err)
		}
	}
}

func TestHostNamesAreComparedWithoutCase(t *testing.T) {
	for raw, ok := range map[string]bool{"https://GitHub.com/x": true, "https://OBJECTS.githubusercontent.com/x": true, "https://GITHUB.COM.evil.example/x": false, "http://LOCALHOST:8/x": true} {
		u, _ := url.Parse(raw)
		if err := checkReleaseURL(u, ReleaseHosts); (err == nil) != ok {
			t.Errorf("%s: ok=%v, got %v", raw, ok, err)
		}
	}
}
