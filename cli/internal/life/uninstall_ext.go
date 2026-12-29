package life

import (
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The uninstall's extensions: each removed or purged by the engine, and what stays with its data.

// extensions (1b) removes the installed extensions, dependents first, purged with --purge-data (foreign data stays). A
// failed removal is a warning.
func (u *Uninstall) extensions() error {
	e := engine.NewExtensions(u.Ctx, u.Box, nil)
	e.Uninstalling, e.KeepCredentials = true, u.Opt.KeepCredentials
	state, err := e.State()
	earlier := e.KeptRecords()
	if err != nil || len(state) == 0 && len(earlier) == 0 {
		return nil
	}
	if err := e.Load(); err != nil {
		u.warn("could not read the extension catalog (%v). abox removes the extensions' files that the instance manifest records instead", err)
		return nil
	}
	changes, err := ext.Plan(e.Cat, ext.Desired{}, state, nil, nil, nil)
	if err != nil {
		u.warn("could not order the extensions' removal (%v). abox removes their files that the instance manifest records instead", err)
		return nil
	}
	// an extension's root data dirs its removal keeps: [id, path]
	var kept [][2]string
	for _, c := range changes {
		purge := u.Opt.PurgeData
		if !purge && !engine.Foreign(state[c.ID].All()) {
			kept = append(kept, rootData(u.P.Root, c.ID, state[c.ID])...)
		}
		if !purge {
			u.keepCredentials(c.ID, state[c.ID])
		}
		if u.Opt.DryRun {
			for _, pkg := range state[c.ID].All().Packages {
				if pkg.Provenance == "created" {
					if u.extGone == nil {
						u.extGone = map[string]bool{}
					}
					u.extGone[pkg.Name] = true
				}
			}
			lines := c.Lines
			if purge {
				lines = ext.RemoveLines(state[c.ID], e.Cat[c.ID], nil, true)
			}
			fmt.Fprintf(u.out(), "would: remove extension %s %s\n", c.ID, state[c.ID].Version)
			for _, l := range lines {
				// the uninstall removes the CLI: its own flags purge the data, not `abox ext purge`
				if at := strings.LastIndex(l, " (abox ext purge "); strings.HasPrefix(l, "= data kept: ") && at > 0 {
					l = l[:at] + " (use --purge-data to remove)"
				}
				fmt.Fprintf(u.out(), "  %s\n", l)
			}
			continue
		}
		u.info("extension %s %s: remove", c.ID, state[c.ID].Version)
		if err := e.Remove(c.ID, purge); err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				return err
			}
			u.warn("could not remove extension %s (%v). abox removes its files that the instance manifest records instead", c.ID, err)
		}
	}
	for _, id := range earlier.IDs() {
		purge := u.Opt.PurgeData
		switch {
		case purge && u.Opt.DryRun:
			fmt.Fprintf(u.out(), "would: purge the data extension %s kept\n", id)
		case purge:
			u.info("extension %s: purge the data it kept", id)
			if err := e.Remove(id, true); err != nil {
				if errors.Is(err, sys.ErrInterrupted) {
					return err
				}
				u.warn("could not purge the data extension %s kept (%v)", id, err)
			}
		default:
			kept = append(kept, rootData(u.P.Root, id, earlier[id])...)
			u.keepCredentials(id, earlier[id])
		}
	}
	for _, k := range kept {
		if _, err := u.S.FS.Lstat(k[1]); err == nil {
			u.extData = append(u.extData, k[1])
			if !u.Opt.DryRun {
				u.info("kept extension %s's data at %s (use --purge-data to remove)", k[0], k[1])
			}
		}
	}
	if u.Opt.DryRun {
		return nil
	}
	in, err := u.readManifest()
	if err != nil {
		return err
	}
	u.manifest = *in
	return nil
}

// rootData: the data folders outside the agents' home id's record keeps: [id, path].
func rootData(root, id string, inst ext.Installed) [][2]string {
	dirs, _, _ := inst.Purges()
	var out [][2]string
	for _, d := range ext.Outermost(dirs) {
		if !strings.HasPrefix(d, "~/") {
			out = append(out, [2]string{id, root + d})
		}
		if d == "/var/lib/"+id {
			// an own service's state folder, which systemd keeps there (/var/lib/ID its link): kept with it
			out = append(out, [2]string{id, root + ext.PrivateStateDir(id)})
		}
	}
	return out
}

// keepCredentials: the credentials id's record keeps with its data (its journal's purge entries) stay with them.
func (u *Uninstall) keepCredentials(id string, inst ext.Installed) {
	_, _, creds := inst.Purges()
	for _, name := range creds {
		if u.keptCreds == nil {
			u.keptCreds = map[string]string{}
		}
		u.keptCreds[name] = id
	}
}
