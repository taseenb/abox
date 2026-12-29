package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (e *Extensions) packages(id string, pkgs *ext.Packages) error {
	if e.Pkgs == nil {
		return errors.New("packages cannot be installed by this command")
	}
	names := pkgs.Apt
	asked := slices.Clone(names)
	for _, c := range pkgs.Conflicts {
		asked = append(asked, c.Package)
	}
	have := e.Pkgs.InstalledSet(asked...)
	for _, c := range pkgs.Conflicts {
		if have[c.Package] {
			return fmt.Errorf("%s is on this box: %s", c.Package, c.Why)
		}
	}
	recorded, err := e.recordedProvenance(id)
	if err != nil {
		return err
	}
	provenance := map[string]string{}
	var missing bool
	for _, n := range names {
		installed := have[n]
		missing = missing || !installed
		switch {
		case recorded[n] != "":
			provenance[n] = recorded[n]
		case installed:
			provenance[n] = "pre-existing"
		default:
			provenance[n] = "created"
		}
	}
	// write-ahead: what apt makes is the extension's even when it fails half way (its provenance stays created)
	var entries []ext.Entry
	for _, n := range names {
		entries = append(entries, entryWith(ext.KindPackage, n, ext.EntryData{Provenance: provenance[n]}))
	}
	if err := e.assert(id, entries...); err != nil {
		return err
	}
	if missing {
		if err := WaitForApt(e.aptBusy(), sleepOr(e.Sleep), e.Stop, e.B.Info); err != nil {
			return err
		}
		if r := pkgs.Repository; r != nil {
			if err := e.repository(id, r); err != nil {
				return err
			}
		}
	}
	ok, err := e.Pkgs.Ensure(names...)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("could not install the packages %s (apt-get failed)", strings.Join(names, " "))
	}
	return nil
}

// npm fetches each pinned npm tarball (integrity checked, unpacked into /opt/abox/ID/) and records its files, so a
// sweep drops what a new pin lacks and a removal takes them.
func (e *Extensions) npm(id string, pins []ext.NpmPackage) error {
	if e.Pkgs == nil {
		return errors.New("packages cannot be installed by this command")
	}
	arch, err := e.dpkgArch()
	if err != nil {
		return err
	}
	for _, n := range pins {
		name, integrity, ok := n.For(arch)
		if !ok {
			return fmt.Errorf("extension %s: %s has no build for this box (%s)", id, n.Name, arch)
		}
		dir := n.Dir()
		_, local, err := e.resolve(dir + "/" + hostpkg.NpmMarker)
		if err != nil {
			return err
		}
		files, err := e.Pkgs.Npm(hostpkg.NpmPin{Name: name, Version: n.Version, Integrity: integrity, To: filepath.Dir(local)})
		if err != nil {
			return err
		}
		var entries []ext.Entry
		for _, f := range files {
			entries = append(entries, entry(ext.KindFile, dir+"/"+f))
		}
		if err := e.assert(id, entries...); err != nil {
			return err
		}
	}
	return nil
}

// packagedUnits enables and starts each inactive unit m's packages ship, journaled first (abox enabled it, so a removal
// disables it; one active before stays). A unit none of m's packages ships is refused: never another's.
func (e *Extensions) packagedUnits(id string, m *ext.Manifest) error {
	if m.Packages == nil {
		return nil
	}
	state, err := e.State()
	if err != nil {
		return err
	}
	for _, u := range m.Packages.Units {
		if !e.shipped(m.Packages.Apt, u) {
			return fmt.Errorf("packages.units: none of the packages %s ships %s. A packaged unit must come from one of the extension's packages",
				strings.Join(m.Packages.Apt, " "), u)
		}
		active := sys.Systemctl(e.Ctx, e.S.Runner, "is-active", "--quiet", u) == nil
		enabled := !active // abox enables it now; the first converge that saw it says whether abox did
		if recorded, ok := state[id].Journal.Get(ext.KindPackagedUnit, u); ok {
			enabled = recorded.Data.Enabled
		}
		if err := e.assert(id, entryWith(ext.KindPackagedUnit, u, ext.EntryData{Enabled: enabled})); err != nil {
			return err
		}
		if active {
			continue
		}
		if sys.Systemctl(e.Ctx, e.S.Runner, "enable", "--now", u) != nil {
			return e.stopped(fmt.Errorf("could not enable and start %s. Run systemctl status %s to see why", u, u))
		}
		e.B.Info("%s enabled and started", u)
	}
	return nil
}

// shipped: a package lists unit in /usr/lib/systemd/system or /lib/systemd/system.
func (e *Extensions) shipped(pkgs []string, unit string) bool {
	want := []string{"/usr/lib/systemd/system/" + unit, "/lib/systemd/system/" + unit}
	for _, p := range pkgs {
		res, err := e.S.Runner.Run(e.Ctx, sys.Cmd{Name: "dpkg-query", Args: []string{"-L", p}, Env: []string{"LC_ALL=C"}})
		if err != nil || !res.OK() {
			continue
		}
		for _, line := range strings.Split(string(res.Stdout), "\n") {
			if slices.Contains(want, strings.TrimSpace(line)) {
				return true
			}
		}
	}
	return false
}

func (e *Extensions) aptBusy() func() (sys.AptHolder, bool) {
	if e.AptBusy != nil {
		return e.AptBusy
	}
	return func() (sys.AptHolder, bool) { return sys.AptBusy(e.P.Root) }
}

type extPackages interface {
	InstalledSet(names ...string) map[string]bool
	Ensure(names ...string) (bool, error)
	// Npm: hostpkg's fetcher of a pinned npm tarball
	Npm(pin hostpkg.NpmPin) ([]string, error)
}
