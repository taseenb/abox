package diag

import (
	"fmt"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
)

// harnessName: the name of cfg's harness (its extension's manifest's; its id when the catalog has none), "" for none.
func harnessName(cat ext.Catalog, cfg *box.Config) string {
	h := cfg.Harness
	if h == "" {
		return ""
	}
	if cat[h] != nil && cat[h].Name != "" {
		return cat[h].Name
	}
	return h
}

// otherHarnesses: the names of the harnesses in ids that are not the default (nil: none), their records' first.
func otherHarnesses(in *box.Instance, cat ext.Catalog, def string, ids []string) []string {
	state, _ := ext.StateOf(in)
	var out []string
	for _, id := range ids {
		if m := ext.RecordedOr(state[id], cat[id]); id != def {
			out = append(out, harnessName(ext.Catalog{id: m}, &box.Config{Harness: id}))
		}
	}
	return out
}

// harness: the harness's name the box sent, "" for none or when it sent none.
func (d *StatusData) harness() string {
	if d.Harness == nil {
		return ""
	}
	return *d.Harness
}

// serverLine: the harness's socket, its name and version, and its pid when it says one (0: none).
func serverLine(harness string, server box.StatusServer) string {
	pid := ""
	if n := server.PID.String(); n != "" && n != "0" {
		pid = ", pid " + n
	}
	return fmt.Sprintf("%s (%s %s%s)", server.URL, or(harness, "harness"), or(server.Version, "unknown"), pid)
}

// modelKey: the default model's key, the harness's sign-in, or no key and the hint.
func modelKey(m *StatusModel, r *render.Renderer) string {
	switch {
	case m.KeySealed:
		return "key sealed"
	case m.SignIn:
		return "sign-in"
	}
	return "NO KEY: " + r.Hint(true, "provider login "+m.Provider)
}
