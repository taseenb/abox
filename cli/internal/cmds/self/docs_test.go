package self_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func docsTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

func inPrefix(t *testing.T, w *world) string {
	t.Helper()
	prefix := w.dir
	w.dir = filepath.Join(prefix, "bin")
	if err := os.MkdirAll(w.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(w.dir, "abox")
	if err := os.Rename(w.exe, exe); err != nil {
		t.Fatal(err)
	}
	w.exe = exe
	return prefix
}

func TestAnUpdateInstallsTheDocsSite(t *testing.T) {
	w := newWorld(t, "0.5.0")
	prefix := inPrefix(t, w)
	old := filepath.Join(prefix, "share", "abox", "docs")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(old, "stale.html"), []byte("old"), 0o644)
	w.publish("0.5.1", binary("new"))
	site := docsTar(t, map[string]string{"index.html": "the index", "guide/index.html": "a page"})
	sum := sha256.Sum256(site)
	name := "abox-0.5.1-docs.tar.gz"
	w.releases.Files[dl+"v0.5.1/SHA256SUMS"] = append(w.releases.Files[dl+"v0.5.1/SHA256SUMS"], []byte(hex.EncodeToString(sum[:])+"  "+name+"\n")...)
	w.releases.Files[dl+"v0.5.1/"+name] = site
	w.newBinaryRuns("0.5.1")
	if code := w.run("update", "--version", "0.5.1"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if b, err := os.ReadFile(filepath.Join(old, "guide", "index.html")); err != nil || string(b) != "a page" {
		t.Fatalf("the site was not installed: %q %v (%s)", b, err, w.h.Err.String())
	}
	if _, err := os.Stat(filepath.Join(old, "stale.html")); err == nil {
		t.Fatal("the old site was not replaced")
	}
	if list, _ := os.ReadDir(filepath.Join(prefix, "share", "abox")); len(list) != 1 {
		t.Fatalf("left behind next to the site: %v", list)
	}
}

func TestAReleaseWithoutTheDocsSiteStillUpdates(t *testing.T) {
	w := newWorld(t, "0.5.0")
	prefix := inPrefix(t, w)
	w.publish("0.5.1", binary("new"))
	w.newBinaryRuns("0.5.1")
	if code := w.run("update", "--version", "0.5.1"); code != 0 {
		t.Fatalf("exit %d: %s", code, w.h.Err.String())
	}
	if w.read(t, "abox") != string(binary("new")) {
		t.Fatal("the binary was not updated")
	}
	if !strings.Contains(w.h.Err.String(), "docs site was not installed") {
		t.Fatalf("no warning: %s", w.h.Err.String())
	}
	if _, err := os.Stat(filepath.Join(prefix, "share", "abox", "docs")); err == nil {
		t.Fatal("a site appeared from nowhere")
	}
}
