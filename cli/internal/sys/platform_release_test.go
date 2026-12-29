//go:build !aboxtesthooks

package sys

import "testing"

// A release reads the host's own os-release, whatever ABOX_OS_RELEASE says.
func TestAReleaseReadsTheHostsOSRelease(t *testing.T) {
	if got := OSReleasePath(func(string) string { return "/x/os-release" }); got != "/etc/os-release" {
		t.Errorf("OSReleasePath = %q", got)
	}
}
