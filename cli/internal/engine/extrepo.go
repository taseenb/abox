package engine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// recordedProvenance: each package's journaled provenance, kept by an apply.
func (e *Extensions) recordedProvenance(id string) (map[string]string, error) {
	state, err := e.State()
	if err != nil {
		return nil, err
	}
	recorded := map[string]string{}
	for _, p := range state[id].All().Packages {
		recorded[p.Name] = p.Provenance
	}
	return recorded, nil
}

// repository writes the extension's apt key (checked against its pinned sha256) and source line where missing; present
// files are adopted (never recorded, so never removed), a key only when it matches the pin.
func (e *Extensions) repository(id string, r *ext.AptRepository) error {
	release := sys.OSReleasePath(e.S.Getenv)
	osID, _ := sys.Distro(e.S.FS, release)
	codename := sys.OSReleaseValue(e.S.FS, release, "VERSION_CODENAME")
	if codename == "" {
		codename = sys.OSReleaseValue(e.S.FS, release, "UBUNTU_CODENAME")
	}
	src, err := r.Resolve(ext.OSRelease{ID: osID, Codename: codename})
	if err != nil {
		return err // the apply names the extension
	}
	keyring, list := ext.Keyring(e.P.AptKeyrings, id, src.Key), ext.SourceList(e.P.AptSources, id)
	if fileIn(e.S.FS, keyring) { // an adopted key is checked against the pin too, before anything is written or made
		sum, err := fileSHA256(e.S.FS, keyring)
		if err != nil {
			return fmt.Errorf("%s: %w", keyring, err)
		}
		if sum != src.KeySHA256 {
			return fmt.Errorf("%s is already on the box, and its sha256 is %s, not the pinned %s. Nothing was installed. Remove the key or fix the pin", keyring, sum, src.KeySHA256)
		}
	}
	for _, dir := range []string{e.P.AptKeyrings, e.P.AptSources} {
		if err := e.B.EnsureRootDir(dir, 0o755); err != nil {
			return err
		}
	}
	// write-ahead: only the files abox writes are entered
	var made []ext.Entry
	for _, f := range []string{keyring, list} {
		if !fileIn(e.S.FS, f) {
			made = append(made, entry(ext.KindAptSource, f))
		}
	}
	if len(made) > 0 {
		if err := e.assert(id, made...); err != nil {
			return err
		}
	}
	if !fileIn(e.S.FS, keyring) {
		if err := e.fetchPinned("key", src.Key, src.KeySHA256, keyring, 0o644); err != nil {
			return err
		}
		e.B.Info("extension %s: the apt key %s (from %s)", id, keyring, src.Key)
	}
	if !fileIn(e.S.FS, list) {
		arch, err := e.dpkgArch()
		if err != nil {
			return err
		}
		if err := e.B.WriteRoot(list, []byte(src.Line(arch, keyring)), 0o644); err != nil {
			return err
		}
		e.B.Info("extension %s: the apt source %s (%s)", id, list, src.URL)
	}
	return nil
}

// dpkgArch is apt's name for the box's architecture.
func (e *Extensions) dpkgArch() (string, error) {
	if e.Arch != "" {
		return e.Arch, nil
	}
	res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "dpkg", Args: []string{"--print-architecture"}, Stderr: e.S.Err, Timeout: sys.TimeoutQuick})
	if err != nil {
		return "", e.stopped(fmt.Errorf("dpkg --print-architecture: %w", err))
	}
	arch := strings.TrimSpace(string(res.Stdout))
	if !res.OK() || arch == "" {
		return "", errors.New("dpkg --print-architecture failed")
	}
	return arch, nil
}

func fileIn(files sys.FS, path string) bool {
	info, err := files.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
