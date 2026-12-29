package ext

import (
	"fmt"
	"slices"
	"strings"
)

type Desired map[string]map[string]any

const (
	ActionInstall = "install"
	ActionUpdate  = "update"
	ActionRemove  = "remove"
)

type Change struct {
	ID      string   `json:"id"`
	Action  string   `json:"action"`
	Version string   `json:"version"`
	Why     string   `json:"why,omitempty"`
	Lines   []string `json:"lines"`
}

type Missing func(id string, inst Installed) []string

type Drift func(id string) []string

type Digest func(id string) (string, error)

// Plan compares the desired extensions with the recorded state: installs and updates in dependency order, then removals
// in reverse. Same version and options, nothing missing, no drift: no change, unless the record lacks a declared item
// (Lacking: the record heal).
func Plan(cat Catalog, desired Desired, state State, missing Missing, drift Drift, digest Digest) ([]Change, error) {
	ids := sortedKeys(desired)
	order, err := cat.Order(ids)
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, id := range order {
		m := cat[id]
		hash := Hash(desired[id])
		inst, have := state[id]
		if !have {
			changes = append(changes, Change{ID: id, Action: ActionInstall, Version: m.Version, Lines: installLines(m)})
			continue
		}
		var why []string
		if inst.Version != m.Version {
			why = append(why, fmt.Sprintf("version %s -> %s", inst.Version, m.Version))
		} else if digest != nil && inst.Digest != "" {
			d, err := digest(id)
			if err != nil {
				return nil, fmt.Errorf("extension %s: %w", id, err)
			}
			if d != inst.Digest {
				why = append(why, "its files changed")
			}
		}
		if inst.OptionsHash != hash {
			why = append(why, "options changed")
		}
		if !inst.Settled() {
			why = append(why, "the last apply failed")
		}
		var lines []string
		if missing != nil {
			for _, r := range missing(id, inst) {
				lines = append(lines, "+ "+r+" (missing)")
			}
			if len(lines) > 0 {
				why = append(why, fmt.Sprintf("%d missing", len(lines)))
			}
		}
		if len(why) == 0 {
			if lack := Lacking(inst, m); len(lack) > 0 {
				why = append(why, fmt.Sprintf("%d not in its record", len(lack)))
				for _, l := range lack {
					lines = append(lines, "+ "+l+" (not in its record)")
				}
			}
		}
		if drift != nil && len(why) == 0 {
			why = append(why, drift(id)...)
		}
		if len(why) > 0 {
			lines = append(lines, DropLines(inst, m, KeptPackages(cat, state, without(ids, id)))...)
			changes = append(changes, Change{ID: id, Action: ActionUpdate, Version: m.Version, Why: strings.Join(why, ", "), Lines: lines})
		}
	}
	var gone []string
	for _, id := range state.IDs() {
		if _, want := desired[id]; !want {
			gone = append(gone, id)
		}
	}
	removeOrder := gone
	recorded := Catalog{}
	for _, id := range gone {
		if m := RecordedOr(state[id], cat[id]); m != nil {
			recorded[id] = m
		}
	}
	if len(recorded) == len(gone) {
		if o, err := recorded.orderIgnoringMissing(gone); err == nil {
			removeOrder = reverse(o)
		}
	}
	keepPkgs := KeptPackages(cat, state, ids)
	for _, id := range removeOrder {
		inst := state[id]
		changes = append(changes, Change{ID: id, Action: ActionRemove, Version: inst.Version, Lines: RemoveLines(inst, cat[id], keepPkgs, false)})
	}
	return changes, nil
}

func KeptPackages(cat Catalog, state State, ids []string) map[string]bool {
	keep := map[string]bool{}
	for _, id := range ids {
		if inst, ok := state[id]; ok {
			for _, p := range inst.All().Packages {
				keep[p.Name] = true
			}
		}
		if m := cat[id]; m != nil && m.Packages != nil {
			for _, p := range m.Packages.Apt {
				keep[p] = true
			}
		}
	}
	return keep
}

func installLines(m *Manifest) []string {
	var lines []string
	if m.Packages != nil {
		for _, p := range m.Packages.Apt {
			lines = append(lines, "+ package "+p)
		}
	}
	if m.Agents != nil {
		for _, d := range m.Agents.Dirs {
			lines = append(lines, "+ dir ~/"+d)
		}
	}
	for _, f := range m.Files {
		lines = append(lines, "+ file "+f.Target)
	}
	for _, t := range m.PageTargets() {
		lines = append(lines, "+ file "+t)
	}
	for _, c := range sortedKeys(m.Credentials) {
		lines = append(lines, "+ credential "+c)
	}
	for _, u := range m.ServiceUnits() {
		lines = append(lines, "+ unit "+u)
	}
	for _, u := range m.AgentsServiceUnits() {
		lines = append(lines, "+ user unit "+u)
	}
	if a := m.Agents; a != nil && (len(a.Path) > 0 || len(a.Env) > 0) {
		lines = append(lines, "+ the agents' "+agentsWords(a.Path, a.Env))
	}
	for _, p := range HarnessLines(HarnessPieces(m)) {
		lines = append(lines, "+ harness "+p)
	}
	return lines
}

func RemoveLines(inst Installed, folder *Manifest, keepPkgs map[string]bool, purge bool) []string {
	m := RecordedOr(inst, folder)
	var lines []string
	for _, e := range inst.Journal {
		if e.Kind == KindCompose {
			lines = append(lines, "- compose project "+e.Key)
		}
	}
	r := inst.All()
	for _, u := range r.Units {
		lines = append(lines, "- unit "+u)
	}
	for _, u := range r.UserUnits {
		lines = append(lines, "- user unit "+u)
	}
	for _, f := range r.Files {
		lines = append(lines, "- file "+f)
	}
	if r.Agents != nil && (len(r.Agents.Path) > 0 || len(r.Agents.Env) > 0) {
		lines = append(lines, "- the agents' "+agentsWords(r.Agents.Path, r.Agents.Env))
	}
	for _, p := range HarnessLines(r.Harness) {
		lines = append(lines, "- harness "+p)
	}
	for _, c := range r.Credentials {
		if purge || !KeepsWithData(m, c) {
			lines = append(lines, "- credential "+c)
		}
	}
	for _, p := range r.Packages {
		if p.Provenance == "created" && !keepPkgs[p.Name] {
			lines = append(lines, "- package "+p.Name)
		}
	}
	if dirs := Outermost(m.DataDirs()); len(dirs) > 0 {
		if purge {
			for _, d := range dirs {
				lines = append(lines, "- data "+d)
			}
		} else {
			lines = append(lines, "= data kept: "+strings.Join(dirs, " ")+" (abox ext purge "+m.ID+" deletes it)")
		}
	}
	if purge {
		for _, ref := range PurgedImages(m, folder) {
			lines = append(lines, "- image "+ref+", if present")
		}
	}
	return lines
}

// PurgedImages: images a purge removes, named by the record's manifest and the catalog, once each.
func PurgedImages(manifests ...*Manifest) []string {
	var out []string
	for _, m := range manifests {
		for _, ref := range m.ImageRefs() {
			out = Add(out, ref)
		}
	}
	return out
}

func RecordedOr(inst Installed, folder *Manifest) *Manifest {
	if m, err := inst.RecordedManifest(); err == nil {
		return m
	}
	return folder
}

func Declares(m *Manifest) Resources {
	var now Resources
	if m.Packages != nil {
		for _, p := range m.Packages.Apt {
			now.AddPackage(p, "")
		}
	}
	if m.Agents != nil {
		for _, d := range m.Agents.Dirs {
			now.Dirs = append(now.Dirs, "~/"+d)
		}
	}
	for _, f := range m.Files {
		now.Files = append(now.Files, f.Target)
	}
	now.Files = append(now.Files, m.PageTargets()...)
	now.Credentials = sortedKeys(m.Credentials)
	now.Units, now.UserUnits = m.ServiceUnits(), m.AgentsServiceUnits()
	now.Harness = HarnessPieces(m)
	return now
}

// Lacking: what m declares the record does not hold ("KIND NAME" each), from an interrupted apply or older record. The
// plan updates such a record.
func Lacking(inst Installed, m *Manifest) []string {
	now, have := Declares(m), inst.All()
	var out []string
	for _, p := range now.Packages {
		if !have.HasPackage(p.Name) {
			out = append(out, "package "+p.Name)
		}
	}
	for _, l := range []struct {
		kind      string
		now, have []string
	}{{"dir", now.Dirs, have.Dirs}, {"file", now.Files, have.Files}, {"credential", now.Credentials, have.Credentials},
		{"unit", now.Units, have.Units}, {"user unit", now.UserUnits, have.UserUnits}} {
		for _, v := range l.now {
			if !slices.Contains(l.have, v) {
				out = append(out, l.kind+" "+v)
			}
		}
	}
	if a := m.Agents; a != nil && len(a.Path)+len(a.Env) > 0 && have.Agents == nil {
		out = append(out, "the agents' "+agentsWords(a.Path, a.Env))
	}
	for _, p := range HarnessLines(minusPieces(now.Harness, have.Harness)) {
		out = append(out, "harness "+p)
	}
	return out
}

// Dropped: what the record declares that m no longer does. The agents' path and variables go whole when m gives none;
// hooks are not removed by an update.
func Dropped(inst Installed, m *Manifest) Resources {
	d, now := inst.All(), Declares(m)
	minus := func(from []string, not ...[]string) []string {
		var out []string
		for _, v := range from {
			if !slices.ContainsFunc(not, func(l []string) bool { return slices.Contains(l, v) }) {
				out = append(out, v)
			}
		}
		return out
	}
	out := Resources{Files: minus(d.Files, now.Files), Units: minus(d.Units, now.Units),
		UserUnits: minus(d.UserUnits, now.UserUnits), Credentials: minus(d.Credentials, now.Credentials),
		Dirs: minus(d.Dirs, now.Dirs), Harness: minusPieces(d.Harness, now.Harness)}
	for _, p := range d.Packages {
		if !now.HasPackage(p.Name) {
			out.Packages = append(out.Packages, p)
		}
	}
	if d.Agents != nil && (m.Agents == nil || len(m.Agents.Path)+len(m.Agents.Env) == 0) {
		out.Agents = d.Agents
	}
	return out
}

// DropLines: what goes, and what stays on the box but leaves the record. A package that predates abox stays silently.
func DropLines(inst Installed, m *Manifest, keepPkgs map[string]bool) []string {
	prev := inst.Before()
	return dropLines(Dropped(inst, m), DroppedData(prev, m), prev, m, keepPkgs)
}

func dropLines(d Resources, data []string, prev, m *Manifest, keepPkgs map[string]bool) []string {
	var lines []string
	for _, u := range d.UserUnits {
		lines = append(lines, "- user unit "+u)
	}
	for _, u := range d.Units {
		lines = append(lines, "- unit "+u)
	}
	for _, f := range d.Files {
		lines = append(lines, "- file "+f)
	}
	for _, c := range d.Credentials {
		if KeepsWithData(prev, c) {
			lines = append(lines, "= kept: credential "+c+", no longer declared. It stays with the data")
		} else {
			lines = append(lines, "- credential "+c)
		}
	}
	for _, p := range d.Packages {
		if p.Provenance == "created" && !keepPkgs[p.Name] {
			lines = append(lines, "- package "+p.Name)
		}
	}
	for _, dir := range d.Dirs {
		lines = append(lines, "= kept: "+dir+", no longer declared")
	}
	for _, dir := range data {
		lines = append(lines, "= kept: data "+dir+", no longer declared. Run sudo abox ext purge "+m.ID+" to delete it")
	}
	if a := d.Agents; a != nil && (len(a.Path) > 0 || len(a.Env) > 0) {
		lines = append(lines, "- the agents' "+agentsWords(a.Path, a.Env))
	}
	for _, p := range HarnessLines(d.Harness) {
		lines = append(lines, "- harness "+p)
	}
	return lines
}

// Outermost: dirs not inside another of them.
func Outermost(dirs []string) []string {
	return slices.DeleteFunc(slices.Clone(dirs), func(d string) bool {
		return slices.ContainsFunc(dirs, func(o string) bool { return strings.HasPrefix(d, o+"/") })
	})
}

func DroppedData(prev, m *Manifest) []string {
	if prev == nil || prev.Data == nil {
		return nil
	}
	var out []string
	for _, d := range prev.DataDirs() {
		if !slices.Contains(m.DataDirs(), d) {
			out = append(out, d)
		}
	}
	return out
}

func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(v string) bool { return v == id })
}

func KeepsWithData(m *Manifest, name string) bool {
	if m == nil {
		return true
	}
	c, ok := m.Credentials[name]
	return !ok || c.Kept()
}

func agentsWords(path []string, env map[string]string) string {
	var parts []string
	if len(path) > 0 {
		parts = append(parts, "PATH "+strings.Join(path, ":"))
	}
	if len(env) > 0 {
		parts = append(parts, "environment "+strings.Join(sortedKeys(env), " "))
	}
	return strings.Join(parts, ", ")
}

// HarnessPieces: what m gives the harnesses as a record holds it: plugins under their harness, skills under AnyHarness.
func HarnessPieces(m *Manifest) map[string][]string {
	var out map[string][]string
	for _, name := range m.Skills {
		out = addPiece(out, AnyHarness, "skill "+name)
	}
	for _, p := range m.AllPlugins() {
		out = addPiece(out, p.Harness, PluginPiece(p.Name))
	}
	return out
}

func Write(changes []Change, say func(string)) {
	if len(changes) == 0 {
		return
	}
	say("   extensions:")
	for _, c := range changes {
		switch c.Action {
		case ActionInstall:
			say(fmt.Sprintf("    + install %s %s", c.ID, c.Version))
		case ActionUpdate:
			say(fmt.Sprintf("    ~ update %s %s (%s)", c.ID, c.Version, c.Why))
		case ActionRemove:
			say(fmt.Sprintf("    - remove %s %s", c.ID, c.Version))
		}
		for _, l := range c.Lines {
			say("      " + l)
		}
	}
}

func (c Catalog) orderIgnoringMissing(ids []string) ([]string, error) {
	sub := Catalog{}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	for _, id := range ids {
		m := *c[id]
		var reqs []string
		for _, r := range m.Requires {
			if in[r] {
				reqs = append(reqs, r)
			}
		}
		m.Requires = reqs
		sub[id] = &m
	}
	return sub.Order(ids)
}

func reverse(list []string) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[len(list)-1-i] = v
	}
	return out
}
