package ext

import (
	"strings"
	"testing"
)

var dockerKeySHA = strings.Repeat("ab", 32)

func dockerLikeRepo() *AptRepository {
	return &AptRepository{URL: "https://download.docker.com/linux/{{os.id}}", Key: "https://download.docker.com/linux/{{os.id}}/gpg",
		KeySHA256: dockerKeySHA, Suite: "{{os.codename}}", Components: []string{"stable"}, Distros: []string{"ubuntu", "debian"}}
}

func TestARepositoryIsFilledForTheBoxOrRefused(t *testing.T) {
	s, err := dockerLikeRepo().Resolve(OSRelease{ID: "debian", Codename: "bookworm"})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Line("arm64", "/etc/apt/keyrings/docker.asc"); got !=
		"deb [arch=arm64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian bookworm stable\n" {
		t.Errorf("line: %q", got)
	}
	if s.Key != "https://download.docker.com/linux/debian/gpg" {
		t.Errorf("key: %s", s.Key)
	}
	for os, want := range map[OSRelease]string{
		{ID: "fedora", Codename: "x"}: `has packages for ubuntu and debian, not for this box's "fedora"`,
		{ID: "ubuntu"}:                "needs {{os.codename}}, which this box's /etc/os-release does not give",
	} {
		if _, err := dockerLikeRepo().Resolve(os); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", os, err, want)
		}
	}
}

func TestTheRepositoryRules(t *testing.T) {
	for _, tc := range []struct {
		edit func(r *AptRepository)
		want string
	}{
		{func(r *AptRepository) {}, ""},
		{func(r *AptRepository) { r.Key = "http://x/gpg" }, "packages.apt_repository.key must be an https URL"},
		{func(r *AptRepository) { r.URL = "https://x/{{options.a}}" }, "only {{os.id}} and {{os.codename}} fill a repository"},
		{func(r *AptRepository) { r.KeySHA256 = "abc" }, "key_sha256 must be 64 lowercase hex digits"},
		{func(r *AptRepository) { r.Suite = "a b" }, `suite "a b" is not a suite`},
		{func(r *AptRepository) { r.Components = nil }, "components is empty"},
		{func(r *AptRepository) { r.Components = []string{"-x"} }, `"-x" is not a component`},
		{func(r *AptRepository) { r.Distros = []string{"Ubuntu"} }, `"Ubuntu" is not an os-release ID`},
	} {
		r := dockerLikeRepo()
		tc.edit(r)
		var p problems
		checkRepository(&p, r)
		got := strings.Join(p.list, "\n")
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
