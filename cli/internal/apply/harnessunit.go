package apply

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/sys"
)

// HarnessUnitAt is the unit of the box's harness at p, from its manifest (records, else the deployed configuration's
// harness); "" with none. Every core path that acts on the harness's unit asks this, never a name.
func HarnessUnitAt(files sys.FS, p box.Paths) string {
	return harnessUnitOf(files, p, deployedHarness(files, p))
}

// HarnessUnitsAt is the units of the box's harnesses at p (HarnessesAt), the default's first, each once.
func HarnessUnitsAt(files sys.FS, p box.Paths) []string {
	var out []string
	for _, id := range HarnessesAt(files, p) {
		if u := harnessUnitOf(files, p, id); u != "" && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// HarnessAt is the id of the box's harness at p (installed record's, else the deployed configuration's); "" with none.
func HarnessAt(files sys.FS, p box.Paths) string {
	return harnessOfID(files, p, deployedHarness(files, p))
}

// ActiveHarnessManifest is the manifest of the box's harness at p: its installed record, else the release's of
// HarnessAt's id; nil when none.
func ActiveHarnessManifest(files sys.FS, p box.Paths) *ext.Manifest {
	id := HarnessAt(files, p)
	in, _ := box.LoadInstance(files, p.Instance)
	if m := ext.ActiveHarness(in, id); m != nil {
		return m
	}
	if cat, _ := Catalog(files, p.Tree, p); ext.IsHarness(cat[id]) {
		return cat[id]
	}
	return nil
}

// HarnessManifest: harness id's manifest, its installed record's, else the release's; nil when id is none of them.
func HarnessManifest(files sys.FS, p box.Paths, id string) *ext.Manifest {
	in, _ := box.LoadInstance(files, p.Instance)
	if m := ext.ActiveHarness(in, id); m != nil && m.ID == id {
		return m
	}
	if cat, _ := Catalog(files, p.Tree, p); ext.IsHarness(cat[id]) {
		return cat[id]
	}
	return nil
}

// HarnessServesPort reports whether the box's harness serves the server port (p.HarnessPort), which its restart waits
// for and which reads the admin's own harness files: a manifest fact (ext.ServesPort: its service takes the server password guarding that
// port). Without a record, the release's manifest of the configuration's harness answers.
func HarnessServesPort(files sys.FS, p box.Paths) bool { return HarnessPassword(files, p) != "" }

// HarnessPassword is the server password credential of the box's harness at p, "" when it serves no port or with none.
func HarnessPassword(files sys.FS, p box.Paths) string {
	in, _ := box.LoadInstance(files, p.Instance)
	id := deployedHarness(files, p)
	if m := ext.ActiveHarness(in, id); m != nil {
		return ext.ServerPassword(m)
	}
	return box.Harnesses().PasswordOf(id)
}

// deployedHarness is the deployed configuration's harness, "" when it names none (no harness is a state).
func deployedHarness(files sys.FS, p box.Paths) string {
	return ReadConfig(files, p.ConfigDeployed).Harness
}

// configuredHarness is this Box's deployedHarness: before a configuration is deployed, the installer's choice
// (UseHarness), so the units it renders then are the ones the configuration's deploy renders.
func (b *Box) configuredHarness() string {
	if _, ok := ConfigAt(b.S.FS, b.P.ConfigDeployed); !ok && b.harnessChoice != nil {
		return *b.harnessChoice
	}
	return deployedHarness(b.S.FS, b.P)
}

func harnessUnitOf(files sys.FS, p box.Paths, id string) string {
	in, _ := box.LoadInstance(files, p.Instance)
	return ext.ActiveHarnessUnit(in, id)
}

// harnessOfID: the id of the box's harness, configured as id: its installed record's, else id.
func harnessOfID(files sys.FS, p box.Paths, id string) string {
	in, _ := box.LoadInstance(files, p.Instance)
	if m := ext.ActiveHarness(in, id); m != nil {
		return m.ID
	}
	return id
}

// HarnessesAt is the ids of the box's harnesses at p: its harness (HarnessAt) first, then every other installed
// harness by id (ext.InstalledHarnesses); none with no harness.
func HarnessesAt(files sys.FS, p box.Paths) []string {
	return harnessesOf(files, p, deployedHarness(files, p))
}

// Harnesses is this box's HarnessesAt (the installer's choice first before a configuration is deployed).
func (b *Box) Harnesses() []string { return harnessesOf(b.S.FS, b.P, b.configuredHarness()) }

func harnessesOf(files sys.FS, p box.Paths, configured string) []string {
	def := harnessOfID(files, p, configured)
	var out []string
	if def != "" {
		out = append(out, def)
	}
	in, _ := box.LoadInstance(files, p.Instance)
	if in == nil {
		return out
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return out
	}
	for _, m := range ext.InstalledHarnesses(state, def) {
		if m.ID != def {
			out = append(out, m.ID)
		}
	}
	return out
}

// HarnessUnit is this box's harness's unit (HarnessUnitAt, or the installer's choice before a configuration is deployed).
func (b *Units) HarnessUnit() string { return harnessUnitOf(b.S.FS, b.P, b.configuredHarness()) }

// harnessID is this box's harness's id (HarnessAt, or the installer's choice before a configuration is deployed).
func (b *Units) harnessID() string { return harnessOfID(b.S.FS, b.P, b.configuredHarness()) }

// HarnessInputsAt lists the restart inputs of the box's harness at p: provider-env, then the config folder paths its
// last render named (never a core-chosen name); none without a harness.
func HarnessInputsAt(files sys.FS, p box.Paths) []string {
	id := HarnessAt(files, p)
	if id == "" {
		return nil
	}
	in, _ := box.LoadInstance(files, p.Instance)
	out := []string{ext.InputProviderEnv}
	for _, rel := range ext.HarnessRestartOf(in, id) {
		out = append(out, harnessInput(id, rel))
	}
	return out
}

func harnessInput(id, rel string) string { return ext.InputFile + id + "/" + rel }

// coreUnits: this box's core units, its harness's first, the other installed harnesses' last, each for its own
// provider-env and the paths its last render named: a run may be on one, so its restart waits for those.
func (b *Units) coreUnits() []ext.CoreUnit {
	var others []ext.CoreUnit
	in, _ := box.LoadInstance(b.S.FS, b.P.Instance)
	def := b.harnessID()
	for _, id := range b.Harnesses() {
		unit := harnessUnitOf(b.S.FS, b.P, id)
		if id == def || unit == "" {
			continue
		}
		inputs := []string{ext.InputFile + filepath.Base(box.HarnessProviderEnvFile(b.P, id))}
		for _, rel := range ext.HarnessRestartOf(in, id) {
			inputs = append(inputs, harnessInput(id, rel))
		}
		others = append(others, ext.CoreUnit{Unit: unit, Harness: id, RestartInputs: inputs})
	}
	return ext.CoreUnitsFor(b.HarnessUnit(), HarnessInputsAt(b.S.FS, b.P), others...)
}

// waitForHarness waits for the restarted harness's port (if it serves one), warning when nothing listens.
func (b *Units) waitForHarness(unit string) {
	if !HarnessServesPort(b.S.FS, b.P) || !b.unitInstalled(unit) || b.WaitForServer(-1) {
		return
	}
	b.Warn("%s is not listening on port %d. Run sudo abox doctor%s", unit, b.P.HarnessPort, b.adminSuspects())
}

// CallExport asks extension id's export through the host-call runner, for layers outside the extension model. One Host
// per Box keeps answers in memory, so repeated questions do not start Node again.
func (b *Box) CallExport(ctx context.Context, id, export string, req []byte, timeout time.Duration) (json.RawMessage, error) {
	return b.callExport(ctx, hostcall.Call{Ext: id, Export: export, Request: req, Timeout: timeout})
}

func (b *Box) callExport(ctx context.Context, c hostcall.Call) (json.RawMessage, error) {
	if b.calls == nil || !sameRunner(b.calls.Runner, b.S.Runner) || b.calls.Tree != b.Src {
		b.calls = &hostcall.Host{Runner: b.S.Runner, FS: b.S.FS, Getenv: b.S.Getenv, Tree: b.Src, P: b.P,
			ExportsDir: HostcallExportsDir(b.P)}
	}
	return b.calls.Call(ctx, c)
}

// HostcallExportsDir is root's 0700 folder of the extensions' export names and kept answers, kept across commands so
// they start no Node to ask again, and of the catalog questions' lock; "" without a state folder.
func HostcallExportsDir(p box.Paths) string {
	if p.StateDir == "" {
		return ""
	}
	return filepath.Join(p.StateDir, "hostcall-exports")
}

// harnessExports reports whether extension id's entry exports name (asked once per folder digest); no entry exports none.
func (b *Box) harnessExports(id, name string) (bool, error) {
	if _, err := b.S.FS.Stat(filepath.Join(b.Src, "extensions", id, "main.ts")); err != nil {
		return false, nil
	}
	raw, err := b.callExport(b.ctx(), hostcall.Call{Ext: id, Export: hostcall.KindExports, Kind: hostcall.KindExports})
	if err != nil {
		return false, err
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		return false, fmt.Errorf("the %s harness's exports: %w", id, err)
	}
	return slices.Contains(names, name), nil
}

// renderInputs: the digest of the release tree files a render reads outside its folder (config/roles, config/agents,
// config/session), part of the render call's key so a cached answer never outlives them.
func (b *Box) renderInputs() string {
	var parts []string
	for _, dir := range []string{"roles", "agents", "session"} {
		d, err := ext.TreeDigest(b.S.FS, filepath.Join(b.Src, "config", dir))
		if err != nil {
			d = "none"
		}
		parts = append(parts, dir+"="+d)
	}
	return strings.Join(parts, ",")
}

// sameRunner compares runners without == on uncomparable values (the installer's runner holds a func, and == panics):
// such runners of the same type count as the same.
func sameRunner(a, b sys.Runner) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if !va.IsValid() || !vb.IsValid() {
		return !va.IsValid() && !vb.IsValid()
	}
	if va.Type() != vb.Type() {
		return false
	}
	if va.Comparable() && vb.Comparable() {
		return a == b
	}
	return true
}

// AdminDirFor is AdminDirOf with the planned configuration read below home, the admin's ("": the home instance.json
// records), as UseHarness gives the installer's choice to the renders before a configuration is deployed.
func AdminDirFor(files sys.FS, p box.Paths, home string) string {
	m := ActiveHarnessManifest(files, p)
	if _, deployed := ConfigAt(files, p.ConfigDeployed); m == nil && !deployed {
		m = plannedHarness(files, p, home)
	}
	if m == nil || m.HarnessProfile().Admin == nil {
		def := ""
		if m != nil {
			def = m.ID
		}
		cat, _ := Catalog(files, p.Tree, p)
		if m = otherAdminHarness(files, p, cat, def); m == nil {
			return ""
		}
	}
	return m.HarnessProfile().Admin.Dir
}

// plannedHarness is the release's manifest of the harness the admin's configuration below home names; nil with none.
func plannedHarness(files sys.FS, p box.Paths, home string) *ext.Manifest {
	if home == "" {
		if in, _ := box.LoadInstance(files, p.Instance); in != nil {
			home = in.Admin.Home
		}
	}
	if home == "" {
		return nil
	}
	id := ReadConfig(files, box.AdminConfigPath(home)).Harness
	if cat, _ := Catalog(files, p.Tree, p); ext.IsHarness(cat[id]) {
		return cat[id]
	}
	return nil
}

// harnessPairs: ids as ABOX_HARNESSES writes them, ID:ALIAS each (the release's alias; the id when it has none).
func harnessPairs(ids []string) string {
	alias := map[string]string{}
	for word, h := range box.ReleaseHarnesses {
		alias[h.ID] = word
	}
	pairs := make([]string, 0, len(ids))
	for _, id := range ids {
		pairs = append(pairs, id+":"+cmp.Or(alias[id], id))
	}
	return strings.Join(pairs, ",")
}
