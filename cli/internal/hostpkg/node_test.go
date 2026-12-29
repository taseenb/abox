package hostpkg

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func TestNodeIsPinnedForBothArchitectures(t *testing.T) {
	version := newPackagesWorld(t).p.NodeVersion
	for _, arch := range []string{"amd64", "arm64"} {
		if name := nodeArchive(version, arch); len(nodeSHA256[name]) != 64 || len(nodeSHA256) != 2 {
			t.Errorf("no sum for %s, or one of another version: %v", name, nodeSHA256)
		}
	}
}

func TestNodeIsCheckedBeforeItIsUnpacked(t *testing.T) {
	w := newPackagesWorld(t)
	name := nodeArchive(w.p.NodeVersion, runtime.GOARCH)
	data := tarball(t, tar.Header{Name: "node-v1/", Typeflag: tar.TypeDir, Mode: 0o755}, tar.Header{Name: "node-v1/bin/node", Mode: 0o755})
	w.downloads["https://nodejs.org/dist/v"+w.p.NodeVersion+"/"+name] = string(data)
	w.run.On("tar").Responds(func(c sys.Cmd) sys.Result {
		if out, err := exec.Command("tar", c.Args...).CombinedOutput(); err != nil {
			t.Errorf("tar %v: %v %s", c.Args, err, out)
		}
		return sys.Result{}
	})
	dir := filepath.Join(w.p.Tree, "node", "v"+w.p.NodeVersion)

	err := w.k.Node(dir) // not what is pinned
	if err == nil || err.Error() != name+": the archive's checksum does not match the pinned one, so nothing was installed" || len(w.calls("tar")) > 0 {
		t.Errorf("%v, tar %v", err, w.calls("tar"))
	}

	pinned := nodeSHA256
	t.Cleanup(func() { nodeSHA256 = pinned })
	sum := sha256.Sum256(data)
	nodeSHA256 = map[string]string{name: hex.EncodeToString(sum[:])}
	writeTestFile(t, filepath.Join(dir+".part", "half"), "", 0o644) // a run that was stopped
	if err := w.k.Node(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "bin", "node")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("node: %v %v", info, err)
	}
	if fileExists(filepath.Join(dir, "half")) || fileExists(dir+".part") || len(w.leftDownloads()) > 0 {
		t.Error("something is left of the download or of the stopped run")
	}
	if c := w.calls("tar"); len(c) != 1 || !strings.Contains(c[0], "--no-same-owner") {
		t.Errorf("%v", c)
	}

	nodeSHA256 = nil
	if err := w.k.Node(dir); err == nil || err.Error() != "abox has no checksum for "+name+", so Node was not installed" {
		t.Errorf("%v", err)
	}
}
