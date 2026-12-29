package sys

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadCredentialDropsEveryLineBreak(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gh_token")
	if err := os.WriteFile(path, []byte("ab\r\ncd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadCredential(OSFS{}, path)
	if err != nil || string(s.Reveal()) != "abcd" {
		t.Fatalf("%v", err)
	}
	if _, err := ReadCredential(OSFS{}, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing credential was read")
	}
}

func TestReadCredentialTextKeepsTheLinesButNotTheLastBreak(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gh_app_key")
	if err := os.WriteFile(path, []byte("app_id=1\n-----BEGIN X-----\nab\n-----END X-----\r\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadCredentialText(OSFS{}, path)
	if err != nil || string(s.Reveal()) != "app_id=1\n-----BEGIN X-----\nab\n-----END X-----" {
		t.Fatalf("%q %v", s.Reveal(), err)
	}
	if _, err := ReadCredentialText(OSFS{}, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing credential was read")
	}
	big := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(big, make([]byte, credentialLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCredentialText(OSFS{}, big); err == nil {
		t.Error("an oversized credential was read")
	}
}
