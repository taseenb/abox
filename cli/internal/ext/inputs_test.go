package ext

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
)

func TestAUnitsInputsFollowItsTextTheDigestAndTheCiphertext(t *testing.T) {
	files := map[string]string{"/cred/a.cred": "one"}
	read := func(path string) ([]byte, error) {
		if v, ok := files[path]; ok {
			return []byte(v), nil
		}
		return nil, fs.ErrNotExist
	}
	text := "[Service]\nLoadCredentialEncrypted=a:/cred/a.cred\nLoadCredentialEncrypted=b:/cred/b.cred\n"
	in := func(text, digest string) string {
		t.Helper()
		v, err := UnitInputs(text, digest, read)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	base := in(text, "sha256:1")
	if in(text, "sha256:1") != base {
		t.Fatal("not stable")
	}
	if in(text+"Nice=1\n", "sha256:1") == base || in(text, "sha256:2") == base {
		t.Error("the text or the digest does not count")
	}
	files["/cred/a.cred"] = "two"
	resealed := in(text, "sha256:1")
	files["/cred/b.cred"] = "three" // b was absent
	if resealed == base || in(text, "sha256:1") == resealed {
		t.Error("a credential's ciphertext does not count")
	}
	if _, err := UnitInputs(text, "d", func(string) ([]byte, error) { return nil, fs.ErrPermission }); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a read that fails: %v", err)
	}
}

func TestOnlyARecordedInputThatDiffersRestarts(t *testing.T) {
	got := InputsChanged(map[string]string{"a.service": "1", "b.service": "1"},
		map[string]string{"a.service": "1", "b.service": "2", "c.service": "3"})
	if !slices.Equal(got, []string{"b.service"}) {
		t.Errorf("%q", got)
	}
	if got := InputsChanged(nil, map[string]string{"a.service": "1"}); got != nil {
		t.Errorf("an older record: %q", got)
	}
}
