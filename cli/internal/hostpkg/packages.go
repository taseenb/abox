// Package hostpkg installs what abox puts on the host (apt, pinned npm tarballs), recorded in the instance manifest.
package hostpkg

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"hash"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// Everything installed is recorded in the instance manifest with its provenance:
//
//	created      abox installed it (the only kind --purge-packages may remove)
//	pre-existing it was already on the host (never removed)
//
// Every tool is run by name; an npm tarball's regular files below package/ are unpacked (size-capped; an absolute name,
// a `..` or a link is refused). Nothing here reads or prints a secret.

// libatomic1: the official Node 26 Linux binaries link it; nftables: abox-firewall.service runs nft (abox never enables
// the package's own nftables.service)
const AptBase = "ca-certificates curl git rsync gnupg apt-transport-https libatomic1 nftables"

type Packages struct {
	Ctx  context.Context
	S    sys.Session
	P    box.Paths
	Box  *apply.Box
	Inst *sys.InstanceFile
	Test bool

	stopped bool
}

func (k *Packages) ctx() context.Context {
	if k.Ctx != nil {
		return k.Ctx
	}
	return context.Background()
}

func (k *Packages) info(format string, args ...any) { k.Box.Info(format, args...) }

func (k *Packages) run(c sys.Cmd) (sys.Result, bool) {
	res, err := k.S.Runner.Run(k.ctx(), c)
	if errors.Is(err, sys.ErrInterrupted) {
		k.stopped = true
	}
	return res, err == nil && res.OK()
}

func (k *Packages) addPackage(name, provenance string) error {
	return k.Inst.Edit(func(in *box.Instance) error { in.AddPackage(name, provenance); return nil })
}

func (k *Packages) isFile(path string) bool {
	info, err := k.S.FS.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// InstalledSet: which of names dpkg has, in one dpkg-query (unknown names exit 1; the rest is still read). A held
// package (hold ok installed) is installed too: abox must not record it as its own.
func (k *Packages) InstalledSet(names ...string) map[string]bool {
	out := map[string]bool{}
	if len(names) == 0 {
		return out
	}
	res, _ := k.run(sys.Cmd{Name: "dpkg-query", Args: append([]string{"-W", `-f=${Package}\t${Status}\n`}, names...)})
	installed := map[string]bool{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if pkg, status, ok := strings.Cut(line, "\t"); ok && strings.HasSuffix(status, " ok installed") {
			installed[pkg] = true
		}
	}
	for _, n := range names {
		base, _, _ := strings.Cut(n, ":")
		out[n] = installed[base]
	}
	return out
}

// retained: what the last uninstall kept, or nil (an unreadable record keeps nothing).
func (k *Packages) retained() *box.Retained {
	if !k.isFile(k.P.Retained) {
		return nil
	}
	data, err := k.S.FS.ReadFile(k.P.Retained)
	if err != nil {
		return nil
	}
	r, err := box.ReadRetained(data)
	if err != nil {
		return nil
	}
	return r
}

func (k *Packages) provenance(name string) string {
	if r := k.retained(); r != nil && slices.ContainsFunc(r.Packages, func(p box.InstancePackage) bool {
		return p.Name == name && p.Provenance == box.ProvenanceCreated
	}) {
		return "created"
	}
	return "pre-existing"
}

var noninteractive = []string{"DEBIAN_FRONTEND=noninteractive"}

func (k *Packages) Ensure(names ...string) (bool, error) {
	var missing []string
	for _, name := range names {
		// apt-get install reads a name ending in "-" as a removal (the manifest rule refuses it first)
		if strings.HasSuffix(name, "-") || strings.HasPrefix(name, "-") {
			return false, fmt.Errorf("the package name %q is not valid. apt would read it as a removal or an option", name)
		}
	}
	installed := k.InstalledSet(names...)
	for _, name := range names {
		if installed[name] {
			if err := k.addPackage(name, k.provenance(name)); err != nil {
				return false, err
			}
		} else {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return true, nil
	}
	if _, ok := k.run(sys.Cmd{Name: "apt-get", Args: []string{"update", "-qq"}, Env: noninteractive, Stdout: k.S.Out, Stderr: k.S.Err,
		Timeout: sys.TimeoutPackages}); !ok {
		return false, k.interrupted()
	}
	install := append([]string{"install", "-y", "-qq"}, missing...)
	if _, ok := k.run(sys.Cmd{Name: "apt-get", Args: install, Env: noninteractive, Stdout: io.Discard, Stderr: k.S.Err,
		Timeout: sys.TimeoutPackages}); !ok {
		return false, k.interrupted()
	}
	for _, name := range missing {
		if err := k.addPackage(name, "created"); err != nil {
			return false, err
		}
	}
	k.info("installed the packages %s", strings.Join(missing, " "))
	return true, nil
}

// interrupted: a signal stopped a command, so its failure is no reason to fall back to another package.
func (k *Packages) interrupted() error {
	if k.stopped {
		return sys.ErrInterrupted
	}
	return nil
}

func (k *Packages) Require(names ...string) error {
	ok, err := k.Ensure(names...)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("could not install the packages %s", strings.Join(names, " "))
	}
	return nil
}

func (k *Packages) Base() error {
	list := testhooks.Getenv(k.S.Getenv, "ABOX_APT_BASE")
	if list == "" {
		list = AptBase
	}
	return k.Require(strings.Fields(list)...)
}

func (k *Packages) download(url string, maxTime time.Duration, max int64, why string) (file, dir string, err error) {
	dir, err = k.S.FS.MkdirTemp("", "abox-download-*")
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", why, err)
	}
	file = filepath.Join(dir, "download")
	res, err := k.S.Web().Do(k.ctx(), sys.HTTPRequest{URL: url, Follow: true, Retries: 3, Timeout: maxTime, ToFile: file, MaxBody: max})
	switch {
	case errors.Is(err, sys.ErrInterrupted):
		k.stopped = true
	case err != nil:
		k.Box.Warn("%v", err)
	case !res.OK():
		k.Box.Warn("%s: HTTP %d", url, res.Code)
	}
	if err != nil || !res.OK() {
		_ = k.S.FS.RemoveAll(dir)
		if k.stopped {
			return "", "", sys.ErrInterrupted // the signal's, said by the installer (130), as a refused command's
		}
		return "", "", errors.New(why)
	}
	return file, dir, nil
}

func (k *Packages) digest(path string, h hash.Hash) ([]byte, error) {
	f, err := k.S.FS.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// unsafeTarName: why an entry is refused, "" for none (defence in depth: the tarball is verified already).
func unsafeTarName(h *tar.Header) string {
	name := h.Name
	switch {
	case strings.HasPrefix(name, "/"):
		return "is an absolute name"
	case name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") || strings.HasSuffix(name, "/.."):
		return "leaves the directory"
	}
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeDir, tar.TypeXGlobalHeader, tar.TypeXHeader:
		return ""
	case tar.TypeSymlink, tar.TypeLink:
		return "is a link"
	}
	return "is not a file or a directory"
}
