package hostpkg

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An npm pin fetched by the generic fetcher into /opt/abox/ID/, its integrity checked.

func npmWorld(t *testing.T, entries ...tar.Header) (*packagesWorld, NpmPin) {
	t.Helper()
	w := newPackagesWorld(t)
	w.k.Test = false // the test build's shim aside: the fetcher itself
	data := tarball(t, entries...)
	pin := NpmPin{Name: "@scope/tool-linux-x64", Version: "1.2.3", Integrity: "sha512-" + integrity(data), To: filepath.Join(w.p.Tree, "tool")}
	w.downloads["https://registry.npmjs.org/@scope/tool-linux-x64/-/tool-linux-x64-1.2.3.tgz"] = string(data)
	return w, pin
}

func TestNpmPinIsFetchedAndChecked(t *testing.T) {
	w, pin := npmWorld(t, goodLayout...)
	files, err := w.k.Npm(pin)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, " ") != "bin/opencode package.json .abox-npm" {
		t.Errorf("files %q", files)
	}
	got, err := os.ReadFile(filepath.Join(pin.To, "bin", "opencode"))
	if err != nil || !strings.Contains(string(got), "opencode v2.4.1") {
		t.Errorf("the unpacked file: %q %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(pin.To, "bin", "opencode")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode: %v %v", info, err)
	}
	if w.text() != "   the checksum matches (sha512)\n   installed @scope/tool-linux-x64 1.2.3 at <ROOT>/opt/abox/tool\n--\n" {
		t.Errorf("%q", w.text())
	}
	if len(w.leftDownloads()) > 0 {
		t.Errorf("downloads left: %v", w.leftDownloads())
	}
	// the same pin again: nothing fetched, the same files answered
	delete(w.downloads, "https://registry.npmjs.org/@scope/tool-linux-x64/-/tool-linux-x64-1.2.3.tgz")
	again, err := w.k.Npm(pin)
	if err != nil || strings.Join(again, " ") != strings.Join(files, " ") {
		t.Errorf("again: %q %v", again, err)
	}
}

func TestNpmPinRefusals(t *testing.T) {
	w, pin := npmWorld(t, goodLayout...)
	pin.Integrity = "sha512-" + strings.Repeat("A", 86) + "=="
	if _, err := w.k.Npm(pin); err == nil || err.Error() != "@scope/tool-linux-x64 1.2.3: the tarball's checksum does not match the pinned one, so nothing was installed" {
		t.Errorf("a wrong hash: %v", err)
	}
	if fileExists(filepath.Join(pin.To, "bin", "opencode")) {
		t.Error("a refused tarball was unpacked")
	}
	w, pin = npmWorld(t, append(goodLayout, tar.Header{Name: "package/x", Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow"})...)
	if _, err := w.k.Npm(pin); err == nil || !strings.Contains(err.Error(), `"package/x" is a link`) {
		t.Errorf("a link: %v", err)
	}
	w, pin = npmWorld(t, goodLayout...)
	pin.Version = "9.9.9"
	if _, err := w.k.Npm(pin); err == nil || err.Error() != "could not download @scope/tool-linux-x64 9.9.9" {
		t.Errorf("a missing version: %v", err)
	}
}
