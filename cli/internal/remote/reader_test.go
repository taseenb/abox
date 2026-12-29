package remote

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// Without gh, GitHub's 404 names the mirror route (ABOX_RELEASE_BASE, after sudo since sudo drops the environment).
func TestThe404sMirrorRouteSetsTheBaseWhereTheCommandSeesIt(t *testing.T) {
	const base = "ABOX_RELEASE_BASE=http://127.0.0.1:PORT/download "
	for again, want := range map[string]string{
		"sudo abox update": "run sudo " + base + "abox update",
		"abox update":      "run " + base + "abox update",
		"":                 "run " + base + "the same command",
	} {
		runner := &systest.FakeRunner{}
		runner.On("gh", "auth", "status").Exits(1)
		s := sessionWith(&systest.FakeReleases{}, nil)
		s.Runner = runner
		_, err := NewReleaseReader(s, again).Latest(context.Background())
		if !errors.Is(err, sys.ErrReleaseNotFound) {
			t.Fatalf("%q: %v", again, err)
		}
		if msg := err.Error(); !strings.Contains(msg, want) || strings.Contains(msg, "download sudo") {
			t.Errorf("%q: %q has no %q", again, msg, want)
		}
	}
}

func TestOlderOrdersReleaseVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.7.4", "0.7.5", true}, {"0.7.5", "0.7.4", false}, {"0.7.5", "0.7.5", false},
		{"0.7.9", "0.7.10", true}, {"0.9.0", "0.10.0", true}, {"1.0.0", "0.10.0", false},
		{"0.7.6-dev", "0.7.6", true}, {"0.7.6", "0.7.6-dev", false}, {"0.7.5", "0.7.6-dev", true},
		{"abox 0.7.5", "0.7.4", false}, {"0.7.4", "abox 0.7.5", true}, {"v0.7.4", "v0.7.5", true},
		{"dev", "0.7.5", false}, {"0.7.5", "dev", false}, {"", "0.7.5", false},
	} {
		if got := Older(c.a, c.b); got != c.want {
			t.Errorf("Older(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
