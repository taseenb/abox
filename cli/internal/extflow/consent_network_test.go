package extflow

import (
	"bytes"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// The consent and an update's diff name a service's network, and an update that changes nothing of it says nothing.
func TestTheConsentNamesTheNetworkAnUpdateAdds(t *testing.T) {
	manifest := func(network bool) *ext.Manifest {
		return &ext.Manifest{ID: "x", Version: "1.0.0", Name: "X",
			Services: map[string]ext.Service{"x": {Run: []string{"/bin/x"}, Network: network}, "y": {Run: []string{"/bin/y"}}}}
	}
	draw := func(m, old *ext.Manifest) string {
		c := ConsentOf(m, nil, ConsentSource{Kind: "dir", Location: "x"}, "", nil, nil)
		c.Diff = DiffOf(old, nil, m, nil, nil, nil)
		var out bytes.Buffer
		DrawConsent(&out, c)
		return out.String()
	}
	text := draw(manifest(true), manifest(false))
	for _, want := range []string{"abox-x.service (as its own account, with the network)", "the network for its service x",
		"Network  the services: no network -> with the network\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if text := draw(manifest(true), manifest(true)); strings.Contains(text, "\nNetwork ") {
		t.Errorf("an unchanged network:\n%s", text)
	}
}
