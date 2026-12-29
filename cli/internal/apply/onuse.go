package apply

import (
	"context"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// StartsOnUse: unit is the service of one of the box's harnesses, which its socket starts on first use
// (ext.StartsOnUse): no apply enables or starts it, and one that does not run is restarted for nothing (it
// reads its inputs when its socket starts it).
func StartsOnUse(files sys.FS, p box.Paths, unit string) bool {
	return onUseManifest(files, p, unit) != nil
}

// onUseManifest: the manifest of the box's extension whose service unit starts on use; nil for none.
func onUseManifest(files sys.FS, p box.Paths, unit string) *ext.Manifest {
	if unit == "" {
		return nil
	}
	// the records' manifests, settled or on their way (a unit is written once its extension has a record; no catalog
	// load): an outside extension's never counts
	in, _ := box.LoadInstance(files, p.Instance)
	if in == nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	for _, i := range state {
		if m := ext.RecordedOr(i, nil); i.Origin == ext.OriginAbox && m != nil && m.OnUseUnit(unit) {
			return m
		}
	}
	return nil
}

// OnUseSocketsAt: the sockets that start unit on use (ext.Manifest.OnUseSockets); none when it does not start on use.
func OnUseSocketsAt(files sys.FS, p box.Paths, unit string) []string {
	if m := onUseManifest(files, p, unit); m != nil {
		return m.OnUseSockets(unit)
	}
	return nil
}

// IdleWords: how status, the doctor and the views say a harness's service that rests until its socket's next use.
const IdleWords = "idle (starts on use)"

// IdleOnUse: unit starts on use and rests: inactive (not failed) while a socket that starts it listens, so its next use
// starts it. Status, the doctor and abox ask say "idle (starts on use)" for it and ask it nothing: only
// systemd is asked, never the service.
func IdleOnUse(ctx context.Context, r sys.Runner, files sys.FS, p box.Paths, unit string) bool {
	m := onUseManifest(files, p, unit)
	if m == nil {
		return false
	}
	sockets := m.OnUseSockets(unit)
	states := sys.UnitStates(ctx, r, append([]string{unit}, sockets...)...)
	if len(sockets) == 0 || states[0].Active != "inactive" {
		return false
	}
	return slices.ContainsFunc(states[1:], func(s sys.UnitState) bool { return s.Active == "active" })
}

func (b *Box) startsOnUse(unit string) bool { return StartsOnUse(b.S.FS, b.P, unit) }

// idleOnUse: unit starts on use and does not run now.
func (b *Box) idleOnUse(unit string) bool {
	return b.startsOnUse(unit) && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", unit) != nil
}

// harnessSockets: the agent-harness@1 sockets of harnesses ids, space-separated: agentd starts after them (each starts
// its harness on use), never after a harness's service.
func harnessSockets(ids []string) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, ext.HarnessSocket(id))
	}
	return strings.Join(out, " ")
}
