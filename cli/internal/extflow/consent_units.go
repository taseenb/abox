package extflow

import (
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
)

// unitUser: a system unit's account on the consent; system is false for an agents' user unit.
func unitUser(m *ext.Manifest, name string) (user string, system bool) {
	switch {
	case m.AgentsProvider(name):
		return ext.AsAgents, true
	case m.Services[name].Account() == ext.AsAgents:
		return "", false
	case m.Services[name].Account() == ext.AsRoot:
		return "", true
	}
	return "dynamic", true
}

// npmLines: a line per pinned npm tarball (packages.npm), which root unpacks as files: no script of it runs.
func npmLines(pins []ext.NpmPackage) []string {
	out := make([]string, 0, len(pins))
	for _, n := range pins {
		out = append(out, n.Name+"@"+n.Version+" (npm, pinned by its integrity) in "+n.To)
	}
	return out
}

// unitItems: the system units' rows: the harness (an agents' provider) its own, every other one in the services row.
func unitItems(r *AsRoot) []string {
	var items, names []string
	for _, u := range r.Units {
		if u.User == ext.AsAgents {
			// the harness, a system unit run as the agents, is no sandboxed own account
			items = append(items, "harness: "+u.Name+" (runs as the agents' account, with their home writable and the network, and loads the active harness's provider keys)")
			continue
		}
		words := []string{"as its own account"}
		if u.User == "" {
			words[0] = "as root"
		}
		// a service has the network only when its manifest says so
		words = append(words, networkWord[u.Network])
		if u.Docker {
			words = append(words, "Docker engine access")
		}
		names = append(names, u.Name+" ("+strings.Join(words, ", ")+")")
	}
	writes := "writes nothing of the box but its own runtime folders"
	if data := rootData(r.Data); len(data) > 0 {
		writes = "writes " + strings.Join(data, " ")
	}
	if len(names) > 0 {
		items = append(items, "services: "+strings.Join(names, ", ")+"  written by abox, sandboxed: no abox state, "+writes)
	}
	return items
}

// addHook puts m's data hook role under the account that runs it: the agents for folders in their home, else root.
func (c *Consent) addHook(m *ext.Manifest, role string) {
	if len(m.HomeDataDirs()) > 0 {
		c.Agents.Hooks = append(c.Agents.Hooks, role)
		return
	}
	c.AsRoot.Hooks = append(c.AsRoot.Hooks, role)
}

// consentClosing: root code only of an extension with something that runs as root, or whose risk is root's: the line must
// not contradict the consent's own "As root".
func consentClosing(c *Consent) string {
	r, code := c.AsRoot, "code"
	if c.Risk != nil && c.Risk.Level == ext.RiskRoot || r != nil && (len(r.Packages) > 0 || len(r.Hooks) > 0 ||
		slices.ContainsFunc(r.Units, func(u ConsentUnit) bool { return u.User == "" })) {
		code = "root code"
	}
	return "This is " + code + " from outside abox. abox limits where it writes and what it can read; it cannot judge what it does.\n" +
		"Inside its sandbox it can still read the rest of the system."
}

// LeftOutLine: the one line on the author's tooling a tree came with and never ships (ext.AuthorTooling), sized as
// the consent's tree.
func LeftOutLine(files int, bytes int64, names []string) string {
	word := "files"
	if files == 1 {
		word = "file"
	}
	line := fmt.Sprintf("Left out, the author's tooling: %d %s, %s", files, word, size(bytes))
	if len(names) > 0 {
		line += " (" + render.Line(strings.Join(names, ", ")) + ")"
	}
	return line
}

// networkWord: what a service reaches, in the consent's units and an update's diff.
var networkWord = map[bool]string{false: "no network", true: "with the network"}
