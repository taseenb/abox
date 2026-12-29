package life

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// The packages and apt sources that abox installed, removed with --purge-packages.

// packageName: a name from the manifest never reaches apt-get as an option.
var packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)

// createdPackages: the packages abox installed, less those an extension's removal takes away.
func (u *Uninstall) createdPackages() []box.InstancePackage {
	var out []box.InstancePackage
	for _, it := range u.manifest.Packages {
		if it.Provenance == box.ProvenanceCreated && !u.extGone[it.Name] {
			out = append(out, it)
		}
	}
	return out
}

func (u *Uninstall) createdAptSources() []box.InstanceAptSource {
	var out []box.InstanceAptSource
	for _, it := range u.manifest.AptSources {
		if it.Provenance == box.ProvenanceCreated {
			out = append(out, it)
		}
	}
	return out
}

// packages: with --purge-packages, the packages and apt sources abox created.
func (u *Uninstall) packages() error {
	if u.Opt.PurgePackages {
		for _, it := range u.createdPackages() {
			name := it.Name
			if name == "" {
				continue
			}
			if !packageName.MatchString(name) {
				u.warn("not removing the package %q: its name is not safe", name)
				continue
			}
			if err := u.aptRemove(name); err != nil {
				return err
			}
		}
		for _, it := range u.createdAptSources() {
			if path := it.Path; path != "" {
				if err := u.removeAptSource(path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (u *Uninstall) removeAptSource(path string) error {
	ok := strings.HasPrefix(path, u.P.AptSources+"/") || strings.HasPrefix(path, u.P.AptKeyrings+"/")
	if ok {
		ok = slices.ContainsFunc(u.createdAptSources(), func(a box.InstanceAptSource) bool { return a.Path == path })
	}
	if !ok {
		u.warn("the apt source %s is not removed, because abox did not record it or it is not safe to remove", path)
		return nil
	}
	if u.Opt.DryRun {
		fmt.Fprintf(u.out(), "would: rm -f -- %s\n", path)
		return nil
	}
	return u.removeFile(path)
}
