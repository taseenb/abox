package diag

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The doctor's checks of the harnesses installed besides the default: each one's unit, pinned packages, rendered folder
// and skills link, as the default's are checked; its unit among the units' and the telemetry's. With one harness,
// nothing more is said.

// otherHarnesses: the installed harnesses besides the default (apply.HarnessesAt), by id, as their records hold them.
func (d *Doctor) otherHarnesses() []*ext.Manifest {
	ids := apply.HarnessesAt(d.s.FS, d.p)
	in, _ := box.LoadInstance(d.s.FS, d.p.Instance)
	if len(ids) < 2 || in == nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	var out []*ext.Manifest
	for _, id := range ids[1:] {
		if m := ext.ActiveHarnessIn(state, id); m != nil && m.ID == id {
			out = append(out, m)
		}
	}
	return out
}

// otherHarnessUnits: the other harnesses' units that are written.
func (d *Doctor) otherHarnessUnits() []string {
	var out []string
	for _, m := range d.otherHarnesses() {
		if u := ext.HarnessUnit(m); u != "" && isRegular(d.s.FS, filepath.Join(d.p.Systemd, u)) {
			out = append(out, u)
		}
	}
	return out
}

// harnessUnits: the harnesses' units that are written, the default's first.
func (d *Doctor) harnessUnits() []string {
	var out []string
	if h := d.harnessUnit(); h != "" && isRegular(d.s.FS, filepath.Join(d.p.Systemd, h)) {
		out = append(out, h)
	}
	return append(out, d.otherHarnessUnits()...)
}

// checkOtherHarnesses: each other harness's unit is written, its packages are their pins, its rendered folder passes
// its checks and its skills link is the store's (the drift of every harness is the default's row: HarnessDrift).
func (d *Doctor) checkOtherHarnesses() {
	defer d.aboutHarness(d.about)()
	for _, m := range d.otherHarnesses() {
		d.about = m.ID
		name, unit := cmp.Or(m.Name, m.ID), ext.HarnessUnit(m)
		if d.phase2() && !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
			d.fail(m.ID+" harness", "the "+m.ID+" unit is missing. Run sudo abox config sync to write it")
			continue
		}
		d.ok(m.ID+" harness", m.ID+" ("+unit+")")
		if !d.checkPackages(m) {
			continue
		}
		dir := apply.HarnessConfigDir(d.p, m.ID)
		if problems, err := d.ab.SmokeFolder(m.ID); err != nil || len(problems) > 0 {
			d.fail(name+" config", dir+" fails its checks. Run sudo abox config sync")
		} else {
			d.ok(name+" config", dir+" (its checks pass)")
		}
		if rel := box.Harnesses().SkillsLinkOf(m.ID); rel != "" {
			d.checkSkillsLink(m.ID, rel)
		}
	}
}

// harnessSettingsOf: the env entries harness unit's manifest sets (the default's or another harness's), whose value
// names no path and no template, telemetryEnv's left out.
func (d *Doctor) harnessSettingsOf(unit string) []string {
	m := apply.ActiveHarnessManifest(d.s.FS, d.p)
	if unit != d.harnessUnit() {
		i := slices.IndexFunc(d.otherHarnesses(), func(o *ext.Manifest) bool { return ext.HarnessUnit(o) == unit })
		if i < 0 {
			return nil
		}
		m = d.otherHarnesses()[i]
	}
	h := m.HarnessProfile()
	if h == nil {
		return nil
	}
	var out []string
	for k, v := range m.Services[h.Service].Env {
		if kv := k + "=" + v; !strings.ContainsAny(v, "/{") && !slices.Contains(telemetryEnv, kv) {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return out
}

// settingsSaid: the telemetry row's words for the harness units that hold their manifests' settings, unit added.
func settingsSaid(said, unit string) string {
	for _, tail := range []string{" holds its manifest's settings", " hold their manifests' settings"} {
		if units, ok := strings.CutSuffix(strings.TrimPrefix(said, "; "), tail); ok && said != "" {
			return "; " + units + ", " + unit + " hold their manifests' settings"
		}
	}
	return "; " + unit + " holds its manifest's settings"
}
