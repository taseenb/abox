package box

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/testkey"
)

func TestWithinHost(t *testing.T) {
	for _, c := range []struct {
		host, domain string
		want         bool
	}{
		{"gitlab.example.com", "gitlab.example.com", true}, {"api.gitlab.example.com", "gitlab.example.com", true},
		{"*.gitlab.example.com", "gitlab.example.com", true}, {"Registry.GitLab.example.com", "gitlab.example.com", true},
		{"notgitlab.example.com", "gitlab.example.com", false}, {"gitlab.example.com.evil.example", "gitlab.example.com", false},
		{"registry.npmjs.org", "gitlab.example.com", false}, {"gitlab.example.com", "", false},
	} {
		if got := WithinHost(c.host, c.domain); got != c.want {
			t.Errorf("%q within %q: %v", c.host, c.domain, got)
		}
	}
}

func TestCredentialShaped(t *testing.T) {
	for v, want := range map[string]bool{
		testkey.Of("gitlab", "AbCdEfGhIjKlMnOpQrSt"): true, " " + testkey.Of("classic", "0123456789abcdefghijABCDE") + "\n": true, "staging": false, "https://example.com": false, "": false,
	} {
		if CredentialShaped(v) != want {
			t.Errorf("%q: %v", v, !want)
		}
	}
}
