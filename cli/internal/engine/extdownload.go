package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// download fetches the box architecture's pinned URL beside the target and checks its sha256 before it replaces the
// target. Downloads are root's (allowed under root targets only): the agents may run the file, never replace it.
func (e *Extensions) download(f ext.File, path string) error {
	arch := e.arch()
	url, want := f.URL[arch], f.SHA256[arch]
	if url == "" || want == "" {
		return fmt.Errorf("%s: no download for this box's architecture (%s)", f.Target, arch)
	}
	mode, _ := ext.ParseMode(f.Mode)
	if sum, err := fileSHA256(e.S.FS, path); err == nil && sum == want {
		return e.S.FS.Chmod(path, mode)
	}
	if err := e.RootDirs(filepath.Dir(path)); err != nil {
		return err
	}
	return e.fetchPinned("download", url, want, path, mode)
}

// fetchPinned fetches url beside path and puts it there, with its mode, once its sha256 is want; what (the download, the
// key) names it in the refusal. A file that does not match is not kept.
func (e *Extensions) fetchPinned(what, url, want, path string, mode fs.FileMode) error {
	part := path + ".part"
	if err := e.S.FS.Remove(part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	defer func() { _ = e.S.FS.Remove(part) }()
	if err := e.fetch(url, part); err != nil {
		return err
	}
	sum, err := fileSHA256(e.S.FS, part)
	if err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	if sum != want {
		return fmt.Errorf("%s: the %s's sha256 is %s, not the pinned %s. Nothing was installed", url, what, sum, want)
	}
	if err := e.S.FS.Chmod(part, mode); err != nil {
		return err
	}
	return e.S.FS.Rename(part, path)
}

func (e *Extensions) arch() string {
	if e.Arch != "" {
		return e.Arch
	}
	return runtime.GOARCH
}

const downloadMax = 256 << 20

// fetch: e.Fetch in tests, else the session's bounded HTTP (redirects, three retries, time and size limits).
func (e *Extensions) fetch(url, dest string) error {
	if e.Fetch != nil {
		return e.Fetch(url, dest)
	}
	res, err := e.S.Web().Do(e.Ctx, sys.HTTPRequest{URL: url, Follow: true, Retries: 3, Timeout: 15 * time.Minute,
		ToFile: dest, MaxBody: downloadMax})
	switch {
	case err != nil:
		return e.stopped(fmt.Errorf("could not download %s: %w", url, err))
	case !res.OK():
		return fmt.Errorf("could not download %s: HTTP %d", url, res.Code)
	}
	return nil
}

func fileSHA256(files sys.FS, path string) (string, error) {
	f, err := files.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
