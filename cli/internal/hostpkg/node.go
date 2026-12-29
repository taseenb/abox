package hostpkg

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// nodeSHA256: Node's own sums (https://nodejs.org/dist/vVERSION/SHASUMS256.txt) of the archives of box.Paths'
// NodeVersion. A new version brings both lines.
var nodeSHA256 = map[string]string{
	"node-v26.15.1-linux-x64.tar.gz":   "1866b4e5a0116e006cdffd40c32980429760613406df18fa5e8900efd0a662cd",
	"node-v26.15.1-linux-arm64.tar.gz": "445cbe20f8dd106dabd470c81bcb0f7758684dac81dc2b68dffcb8af6de927b5",
}

const nodeMaxSize = 256 << 20

func nodeArchive(version, goarch string) string {
	if goarch == "amd64" {
		goarch = "x64"
	}
	return "node-v" + version + "-linux-" + goarch + ".tar.gz"
}

// Node unpacks Node's archive as dir, as root's. It is checked against its pinned sha256 before that, and dir exists
// only whole.
func (k *Packages) Node(dir string) error {
	name := nodeArchive(k.P.NodeVersion, runtime.GOARCH)
	want := nodeSHA256[name]
	if want == "" {
		return fmt.Errorf("abox has no checksum for %s, so Node was not installed", name)
	}
	file, tmp, err := k.download("https://nodejs.org/dist/v"+k.P.NodeVersion+"/"+name, 600*time.Second, nodeMaxSize, "could not download "+name)
	if err != nil {
		return err
	}
	defer func() { _ = k.S.FS.RemoveAll(tmp) }()
	sum, err := k.digest(file, sha256.New())
	if err != nil {
		return fmt.Errorf("%s: could not read the archive: %w", name, err)
	}
	if hex.EncodeToString(sum) != want {
		return fmt.Errorf("%s: the archive's checksum does not match the pinned one, so nothing was installed", name)
	}
	part := dir + ".part"
	if err := k.S.FS.RemoveAll(part); err != nil {
		return err
	}
	if err := k.Box.EnsureRootDir(part, 0o755); err != nil {
		return err
	}
	if _, ok := k.run(sys.Cmd{Name: "tar", Args: []string{"-xzf", file, "-C", part, "--strip-components=1", "--no-same-owner"}, Stdout: io.Discard,
		Stderr: k.S.Err, Timeout: sys.TimeoutPackages}); !ok {
		if err := k.interrupted(); err != nil {
			return err
		}
		return errors.New("could not unpack " + name)
	}
	return k.S.FS.Rename(part, dir)
}
