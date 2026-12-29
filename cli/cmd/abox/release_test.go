//go:build !aboxtesthooks

package main

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

func TestAReleaseHasNoInternalCommand(t *testing.T) {
	for _, c := range testRegistry().All() {
		if c.Path[0] == "internal" {
			t.Errorf("a release registers %q", strings.Join(c.Path, " "))
		}
	}
	h := clitest.New(nil)
	if code := h.Run(testRegistry(), "internal", "paths"); code != 2 || !strings.Contains(h.Err.String(), "unknown command") {
		t.Errorf("internal paths: exit %d %q", code, h.Err.String())
	}
}
