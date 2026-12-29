package sys

import (
	"strings"
	"testing"
)

func TestTransientArgs(t *testing.T) {
	got := strings.Join(TransientArgs(Transient{
		UID: "abox", GID: "abox",
		Properties: []string{"LoadCredentialEncrypted=held:/c/held.cred", "NoNewPrivileges=yes", "PrivateTmp=yes"},
		Setenv:     []string{"HOME=/home/abox"},
		Exec:       []string{"/opt/abox/bin/gh-cred", "repo", "clone", "o/r", "/w/o__r", "--", "--quiet"},
	}), " ")
	want := "--wait --pipe --collect --quiet --uid=abox --gid=abox --property=LoadCredentialEncrypted=held:/c/held.cred " +
		"--property=NoNewPrivileges=yes --property=PrivateTmp=yes --property=UMask=0077 --setenv=HOME=/home/abox /opt/abox/bin/gh-cred repo clone o/r " +
		"/w/o__r -- --quiet"
	if got != want {
		t.Errorf("clone:\n got %s\nwant %s", got, want)
	}
	if got := strings.Join(TransientArgs(Transient{Unit: "u", Exec: []string{"p"}}), " "); got != "--wait --pipe --collect --quiet --unit=u --property=UMask=0077 p" {
		t.Errorf("bare: %s", got)
	}
	if got := strings.Join(TransientArgs(Transient{Properties: []string{"UMask=0027"}, Exec: []string{"p"}}), " "); got != "--wait --pipe --collect --quiet --property=UMask=0027 p" {
		t.Errorf("own umask: %s", got)
	}
}
