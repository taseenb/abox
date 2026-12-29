package remote

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func sha(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }

func releaseTree(t *testing.T, version string) []byte {
	t.Helper()
	tree, err := PackSource(context.Background(), osSession(), writeTree(t, version, nil), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	return tree.Data
}

func releaseURL(version, name string) string {
	return releaseBase + "/v" + version + "/" + name
}

// binaryLine: the line of SHA256SUMS for writeTree's binary.
func binaryLine(version string) string {
	return sha(elfAmd64) + "  " + BoxBinary(version, ArchAmd64) + "\n"
}

// fakeRelease serves the tree and sums, which gets the binary's line where it has none.
func fakeRelease(version string, data []byte, sums string) *systest.FakeReleases {
	if !strings.Contains(sums, BoxBinary(version, ArchAmd64)) {
		sums += binaryLine(version)
	}
	return &systest.FakeReleases{Files: map[string][]byte{
		releaseURL(version, "SHA256SUMS"):                   []byte(sums),
		releaseURL(version, "abox-"+version+"-tree.tar.gz"): data,
	}}
}

func sessionWith(f sys.Releases, env map[string]string) sys.Session {
	return sys.Session{Releases: f, Getenv: func(k string) string { return env[k] }}
}

func TestAReleaseIsFetchedAndVerifiedBeforeAnythingIsSent(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	f := fakeRelease("1.2.3", data, sha(data)+"  abox-1.2.3-tree.tar.gz\n"+binaryLine("1.2.3"))
	tree, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Version != "1.2.3" || !bytes.Equal(tree.Data, data) || tree.Files != 7 || tree.Label != "release v1.2.3" {
		t.Fatalf("%+v", tree)
	}
	// the checksums first: a release that does not list its tree is refused before the large download
	want := []string{releaseURL("1.2.3", "SHA256SUMS"), releaseURL("1.2.3", "abox-1.2.3-tree.tar.gz")}
	if strings.Join(f.Fetched, "|") != strings.Join(want, "|") {
		t.Fatalf("%v", f.Fetched)
	}
}

func TestAChecksumThatDoesNotMatchRefusesTheTree(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	f := fakeRelease("1.2.3", data, strings.Repeat("a", 64)+"  abox-1.2.3-tree.tar.gz\n")
	tree, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64)
	if err == nil || !strings.Contains(err.Error(), "does not match SHA256SUMS") || len(tree.Data) != 0 {
		t.Fatalf("%v %+v", err, tree)
	}
}

func TestTheChecksumFileMustListTheTree(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	for name, sums := range map[string]string{
		"empty":                         "",
		"another file":                  sha(data) + "  abox_1.2.3_linux_amd64\n",
		"a name that merely ends alike": sha(data) + "  other-abox-1.2.3-tree.tar.gz\n",
		"a short hash":                  "abc123  abox-1.2.3-tree.tar.gz\n",
		"not hex":                       strings.Repeat("z", 64) + "  abox-1.2.3-tree.tar.gz\n",
	} {
		f := fakeRelease("1.2.3", data, sums)
		if _, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64); err == nil || !strings.Contains(err.Error(), "does not list") {
			t.Errorf("%s: %v", name, err)
		}
		if len(f.Fetched) != 1 {
			t.Errorf("%s: the tree was downloaded although the release does not vouch for it: %v", name, f.Fetched)
		}
	}
}

func TestTheChecksumFileMayBeWrittenEitherWay(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	for name, sums := range map[string]string{
		"sha256sum":    sha(data) + "  abox-1.2.3-tree.tar.gz\n",
		"binary mark":  sha(data) + " *abox-1.2.3-tree.tar.gz\n",
		"CRLF":         sha(data) + "  abox-1.2.3-tree.tar.gz\r\n",
		"upper case":   strings.ToUpper(sha(data)) + "  abox-1.2.3-tree.tar.gz\n",
		"among others": "# comment\n\n" + strings.Repeat("1", 64) + "  other\n" + sha(data) + "  abox-1.2.3-tree.tar.gz\n",
	} {
		if _, err := FetchRelease(context.Background(), sessionWith(fakeRelease("1.2.3", data, sums), nil), "1.2.3", ArchAmd64); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func tarball(t *testing.T, files []tar.Header, bodies map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := range files {
		h := files[i]
		body := bodies[h.Name]
		h.Size = int64(len(body))
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A checksum proves the file is the published one, not a safe tree for root's installer: the shape is checked too.
func TestATreeThatIsNotTheReleaseItClaimsIsRefused(t *testing.T) {
	ok := []tar.Header{{Name: "install.sh", Mode: 0o755}, {Name: "lib/install.sh", Mode: 0o755}, {Name: "bin/abox", Mode: 0o755}, {Name: "VERSION", Mode: 0o644},
		{Name: TreeBinary("1.2.3", ArchAmd64), Mode: 0o755}}
	bodies := map[string]string{"install.sh": "x", "lib/install.sh": "x", "bin/abox": "x", "VERSION": "1.2.3\n", TreeBinary("1.2.3", ArchAmd64): string(elfAmd64)}
	with := func(extra ...tar.Header) []tar.Header { return append(append([]tar.Header{}, ok...), extra...) }
	cases := map[string]struct {
		data []byte
		want string
	}{
		"another version":    {tarball(t, ok, map[string]string{"install.sh": "x", "lib/install.sh": "x", "bin/abox": "x", "VERSION": "0.4.0\n"}), "VERSION file holds 0.4.0"},
		"a folder around it": {tarball(t, []tar.Header{{Name: "abox-1.2.3/install.sh"}, {Name: "abox-1.2.3/lib/install.sh"}, {Name: "abox-1.2.3/bin/abox"}, {Name: "abox-1.2.3/VERSION"}}, nil), "install.sh"},
		"no installer":       {tarball(t, []tar.Header{{Name: "bin/abox"}, {Name: "VERSION"}}, bodies), "lib/install.sh"},
		"a path out":         {tarball(t, with(tar.Header{Name: "../evil"}), bodies), "unusual path"},
		"an absolute path":   {tarball(t, with(tar.Header{Name: "/etc/cron.d/evil"}), bodies), "unusual path"},
		"a path out, inside": {tarball(t, with(tar.Header{Name: "a/../../evil"}), bodies), "unusual path"},
		"a symbolic link":    {tarball(t, with(tar.Header{Name: "lib/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}), bodies), "not a plain file"},
		"a hard link":        {tarball(t, with(tar.Header{Name: "lib/hard", Typeflag: tar.TypeLink, Linkname: "VERSION"}), bodies), "not a plain file"},
		"a device":           {tarball(t, with(tar.Header{Name: "dev", Typeflag: tar.TypeChar}), bodies), "not a plain file"},
		"not a gzip":         {[]byte("plain text"), "not a gzip"},
		"gzip of not a tar":  {gz(t, "plain text"), "not a tar"},
	}
	for name, c := range cases {
		f := fakeRelease("1.2.3", c.data, sha(c.data)+"  abox-1.2.3-tree.tar.gz\n")
		tree, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64)
		if err == nil || !strings.Contains(err.Error(), c.want) || len(tree.Data) != 0 {
			t.Errorf("%s: want an error that says %q, got %v", name, c.want, err)
		}
	}
	good := tarball(t, with(tar.Header{Name: "web/", Typeflag: tar.TypeDir, Mode: 0o755}), bodies)
	if _, err := FetchRelease(context.Background(), sessionWith(fakeRelease("1.2.3", good, sha(good)+"  abox-1.2.3-tree.tar.gz\n"), nil), "1.2.3", ArchAmd64); err != nil {
		t.Fatalf("a directory entry is part of a tree: %v", err)
	}
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.Bytes()
}

func TestOnlyAVersionIsEverPutInAURL(t *testing.T) {
	for _, bad := range []string{"", "v", "0.5", "../x", "1.2.3/../../x", "1.2.3 ", " 1.2.3", "1.2.3\n", "latest", "1.2.3?x=1", "1.2.3#x", "1.2.3/", "v v1.2.3", "-1.0.0"} {
		f := &systest.FakeReleases{}
		if _, err := FetchRelease(context.Background(), sessionWith(f, nil), bad, ArchAmd64); err == nil || !strings.Contains(err.Error(), "not a release version") {
			t.Errorf("%q: %v", bad, err)
		}
		if len(f.Fetched) != 0 {
			t.Errorf("%q: something was fetched: %v", bad, f.Fetched)
		}
	}
	for in, want := range map[string]string{"1.2.3": "1.2.3", "v1.2.3": "1.2.3", "1.2.3-rc.1": "1.2.3-rc.1", "v1.20.3": "1.20.3"} {
		got, err := ReleaseVersion(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func TestTheReleaseBaseMayOnlyBeThisMachine(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	local := "http://127.0.0.1:8123/"
	f := &systest.FakeReleases{Files: map[string][]byte{
		"http://127.0.0.1:8123/v1.2.3/SHA256SUMS":             []byte(sha(data) + "  abox-1.2.3-tree.tar.gz\n" + binaryLine("1.2.3")),
		"http://127.0.0.1:8123/v1.2.3/abox-1.2.3-tree.tar.gz": data,
	}}
	if _, err := FetchRelease(context.Background(), sessionWith(f, map[string]string{"ABOX_RELEASE_BASE": local}), "1.2.3", ArchAmd64); err != nil {
		t.Fatalf("a directory served on this machine: %v (%v)", err, f.Fetched)
	}
	for _, base := range []string{"https://mirror.example.com/releases", "http://github.com/x", "https://127.0.0.1.evil.example.com", "file:///tmp", "127.0.0.1:8123", "http://user:pw@127.0.0.1/x"} {
		f := &systest.FakeReleases{}
		if _, err := FetchRelease(context.Background(), sessionWith(f, map[string]string{"ABOX_RELEASE_BASE": base}), "1.2.3", ArchAmd64); err == nil || !strings.Contains(err.Error(), "ABOX_RELEASE_BASE") {
			t.Errorf("%q: %v", base, err)
		}
		if len(f.Fetched) != 0 {
			t.Errorf("%q: fetched %v", base, f.Fetched)
		}
	}
}

func TestARealDownloadFromALocallyServedDirectory(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "v1.2.3"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, "v1.2.3", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("abox-1.2.3-tree.tar.gz", data)
	write("SHA256SUMS", []byte(sha(data)+"  abox-1.2.3-tree.tar.gz\n"+binaryLine("1.2.3")))
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	s := sessionWith(sys.OSReleases{}, map[string]string{"ABOX_RELEASE_BASE": srv.URL})
	tree, err := FetchRelease(context.Background(), s, "v1.2.3", ArchAmd64)
	if err != nil || tree.Version != "1.2.3" || !bytes.Equal(tree.Data, data) {
		t.Fatalf("%v %+v", err, tree)
	}
	write("abox-1.2.3-tree.tar.gz", append(append([]byte{}, data...), 'x'))
	if _, err := FetchRelease(context.Background(), s, "1.2.3", ArchAmd64); err == nil || !strings.Contains(err.Error(), "does not match SHA256SUMS") {
		t.Fatalf("%v", err)
	}
	if _, err := FetchRelease(context.Background(), s, "9.9.9", ArchAmd64); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("%v", err)
	}
}

func TestADownloadedChecksumFileHasACap(t *testing.T) {
	data := releaseTree(t, "1.2.3")
	f := fakeRelease("1.2.3", data, strings.Repeat("# padding\n", 200_000))
	if _, err := FetchRelease(context.Background(), sessionWith(f, nil), "1.2.3", ArchAmd64); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("%v", err)
	}
}

func TestAnyReleaseFileIsVerifiedAgainstTheSameTagsChecksums(t *testing.T) {
	bin := []byte("\x7fELF a binary")
	name := "abox_1.2.3_linux_arm64"
	url := func(file string) string { return releaseURL("1.2.3", file) }
	f := &systest.FakeReleases{Files: map[string][]byte{url("SHA256SUMS"): []byte(sha(bin) + "  " + name + "\n"), url(name): bin}}
	got, err := FetchAsset(context.Background(), sessionWith(f, nil), "v1.2.3", name, 1<<20)
	if err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("%q %v", got, err)
	}
	if strings.Join(f.Fetched, "|") != url("SHA256SUMS")+"|"+url(name) {
		t.Fatalf("%v", f.Fetched)
	}
	f = &systest.FakeReleases{Files: map[string][]byte{url("SHA256SUMS"): []byte(strings.Repeat("a", 64) + "  " + name + "\n"), url(name): bin}}
	if got, err := FetchAsset(context.Background(), sessionWith(f, nil), "1.2.3", name, 1<<20); err == nil || len(got) != 0 || !strings.Contains(err.Error(), "does not match SHA256SUMS") {
		t.Fatalf("%q %v", got, err)
	}
	f = &systest.FakeReleases{Files: map[string][]byte{url("SHA256SUMS"): []byte(sha(bin) + "  something-else\n"), url(name): bin}}
	if _, err := FetchAsset(context.Background(), sessionWith(f, nil), "1.2.3", name, 1<<20); err == nil || !strings.Contains(err.Error(), "does not list") || len(f.Fetched) != 1 {
		t.Fatalf("%v %v", err, f.Fetched)
	}
	f = &systest.FakeReleases{Files: map[string][]byte{url("SHA256SUMS"): []byte(sha(bin) + "  " + name + "\n"), url(name): bin}}
	if _, err := FetchAsset(context.Background(), sessionWith(f, nil), "1.2.3", name, 4); err == nil || !strings.Contains(err.Error(), "more than 4 bytes") {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"", "../x", "a/b", "a b", "x?y", "x#y", ".."} {
		f := &systest.FakeReleases{}
		if _, err := FetchAsset(context.Background(), sessionWith(f, nil), "1.2.3", bad, 1<<20); err == nil || len(f.Fetched) != 0 {
			t.Errorf("%q: %v %v", bad, err, f.Fetched)
		}
	}
}

func TestTheLatestReleaseIsFoundFromGitHubsRedirect(t *testing.T) {
	f := &systest.FakeReleases{Redirects: map[string]string{"https://github.com/taseenb/abox/releases/latest": "https://github.com/taseenb/abox/releases/tag/v1.2.3"}}
	if v, err := LatestRelease(context.Background(), sessionWith(f, nil)); err != nil || v != "1.2.3" {
		t.Fatalf("%q %v", v, err)
	}
	for name, to := range map[string]string{
		"not a tag page":     "https://github.com/taseenb/abox/releases",
		"not a version":      "https://github.com/taseenb/abox/releases/tag/latest",
		"a path that climbs": "https://github.com/taseenb/abox/releases/tag/v1.0.0/../../x",
		"nothing":            "",
	} {
		f := &systest.FakeReleases{Redirects: map[string]string{"https://github.com/taseenb/abox/releases/latest": to}}
		if v, err := LatestRelease(context.Background(), sessionWith(f, nil)); err == nil {
			t.Errorf("%s: %q", name, v)
		}
	}
	f = &systest.FakeReleases{Redirects: map[string]string{"http://127.0.0.1:8123/latest": "http://127.0.0.1:8123/tag/v0.5.2"}}
	if v, err := LatestRelease(context.Background(), sessionWith(f, map[string]string{"ABOX_RELEASE_BASE": "http://127.0.0.1:8123/download/"})); err != nil || v != "0.5.2" {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := LatestRelease(context.Background(), sessionWith(f, map[string]string{"ABOX_RELEASE_BASE": "http://127.0.0.1:8123/releases"})); err == nil || !strings.Contains(err.Error(), "/download") {
		t.Fatalf("%v", err)
	}
}
