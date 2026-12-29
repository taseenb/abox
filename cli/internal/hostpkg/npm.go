package hostpkg

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// NpmPin: one pinned npm tarball: name, version, integrity (sha512-BASE64), and where its package/ goes.
type NpmPin struct{ Name, Version, Integrity, To string }

// npmMaxSize bounds a tarball and what it unpacks to.
const npmMaxSize = 512 << 20

// NpmMarker: the file in To naming the pin there, then the files it unpacked (one a line, relative to To).
const NpmMarker = ".abox-npm"

// NpmTarballURL: the registry URL of name's tarball (a scoped name's file is its last part's).
func NpmTarballURL(name, version string) string {
	base := name[strings.LastIndexByte(name, '/')+1:]
	return "https://registry.npmjs.org/" + name + "/-/" + base + "-" + version + ".tgz"
}

// Npm makes pin.To hold the pinned tarball's package/ (root's; execute bits kept) and returns its files (relative to
// To, the marker last). Redone only when the marker names another pin. The tarball is checked against the integrity
// before unpacking; a link, an absolute name or a `..` is refused.
func (k *Packages) Npm(pin NpmPin) ([]string, error) {
	id := pin.Name + " " + pin.Version
	head := id + " " + pin.Integrity
	marker := filepath.Join(pin.To, NpmMarker)
	if data, err := k.S.FS.ReadFile(marker); err == nil {
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if lines[0] == head {
			k.info("%s is already installed", id)
			return append(lines[1:], NpmMarker), nil
		}
	}
	if k.Test {
		return k.npmShim(pin, head)
	}
	file, dir, err := k.download(NpmTarballURL(pin.Name, pin.Version), 600*time.Second, npmMaxSize, "could not download "+id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = k.S.FS.RemoveAll(dir) }()
	sum, err := k.digest(file, sha512.New())
	if err != nil {
		return nil, fmt.Errorf("%s: could not read the tarball: %w", id, err)
	}
	if "sha512-"+base64.StdEncoding.EncodeToString(sum) != pin.Integrity {
		return nil, fmt.Errorf("%s: the tarball's checksum does not match the pinned one, so nothing was installed", id)
	}
	k.info("the checksum matches (sha512)")
	files, err := k.unpackNpm(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", id, err)
	}
	if err := k.Box.EnsureRootDir(pin.To, 0o755); err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		target := filepath.Join(pin.To, filepath.FromSlash(f.name))
		if err := k.Box.EnsureRootDir(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := k.Box.WriteRoot(target, f.data, f.mode); err != nil {
			return nil, err
		}
		names = append(names, f.name)
	}
	if err := k.Box.WriteRoot(marker, []byte(strings.Join(append([]string{head}, names...), "\n")+"\n"), 0o444); err != nil {
		return nil, err
	}
	k.info("installed %s at %s", id, pin.To)
	return append(names, NpmMarker), nil
}

type npmFile struct {
	name string
	data []byte
	mode fs.FileMode
}

// unpackNpm reads the regular files below package/ (others skipped), every name checked first.
func (k *Packages) unpackNpm(tarball string) ([]npmFile, error) {
	f, err := k.S.FS.Open(tarball)
	if err != nil {
		return nil, fmt.Errorf("could not extract the tarball: %w", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("could not extract the tarball: %w", err)
	}
	tr := tar.NewReader(zr)
	var out []npmFile
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("could not extract the tarball: %w", err)
		}
		if why := unsafeTarName(h); why != "" {
			return nil, fmt.Errorf("could not extract the tarball: %q %s", h.Name, why)
		}
		rel, ok := strings.CutPrefix(path.Clean(h.Name), "package/")
		if !ok || h.Typeflag != tar.TypeReg || rel == NpmMarker {
			continue
		}
		total += h.Size
		if total > npmMaxSize {
			return nil, fmt.Errorf("could not extract the tarball because it is larger than %d MiB", npmMaxSize>>20)
		}
		data, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, fmt.Errorf("could not extract the tarball: %w", err)
		}
		mode := fs.FileMode(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		out = append(out, npmFile{rel, data, mode})
	}
	if len(out) == 0 {
		return nil, errors.New("the tarball has no files in package/")
	}
	return out, nil
}

// npmShim: the test build has no network: pin.To gets a bin/SCOPE printing "SCOPE vVERSION", and the marker.
func (k *Packages) npmShim(pin NpmPin, head string) ([]string, error) {
	name := strings.TrimPrefix(pin.Name, "@")
	if i := strings.IndexByte(name, '/'); i > 0 && strings.HasPrefix(pin.Name, "@") {
		name = name[:i]
	}
	rel := "bin/" + name
	k.info("test mode: installing the %s %s shim", name, pin.Version)
	if err := k.Box.EnsureRootDir(filepath.Join(pin.To, "bin"), 0o755); err != nil {
		return nil, err
	}
	if err := k.Box.WriteRoot(filepath.Join(pin.To, rel), []byte(fmt.Sprintf("#!/bin/sh\nprintf \"%s v%s\\n\"\n", name, pin.Version)), 0o755); err != nil {
		return nil, err
	}
	if err := k.Box.WriteRoot(filepath.Join(pin.To, NpmMarker), []byte(head+"\n"+rel+"\n"), 0o444); err != nil {
		return nil, err
	}
	return []string{rel, NpmMarker}, nil
}
