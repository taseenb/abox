package ext

import (
	"fmt"
	"regexp"
	"slices"

	"strings"
)

// The harness key: what an extension gives a harness lives under harness.ID. Its shape is checked with the manifest,
// its id against the release's harnesses once known (Catalog.checkHarnessIDs, never during that set's own load).

var harnessEnvPrefixPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*_$`)

var harnessHomePattern = regexp.MustCompile(`^~/[^/]`)

// HarnessBlock: what an extension gives one harness: its plugins.
type HarnessBlock struct {
	Plugins []Plugin `json:"plugins,omitempty"`
}

// Trusted: m is one of the release's own extensions (origin abox; the release tree is root's and digest-pinned). Only a
// trusted extension may be a harness (its unit runs as the agents with the provider keys and subscription), claim an
// alias and have its exports called by the core. Every other extension has the one privilege model of its manifest.
func Trusted(m *Manifest) bool { return m != nil && m.Origin == OriginAbox }

// IsHarness: m is a trusted provider of agent-harness@1.
func IsHarness(m *Manifest) bool {
	if !Trusted(m) {
		return false
	}
	_, ok := m.Provides[HarnessContract]
	return ok
}

// Harnesses: the catalog's harnesses, sorted.
func (c Catalog) Harnesses() []string {
	var ids []string
	for _, id := range c.IDs() {
		if IsHarness(c[id]) {
			ids = append(ids, id)
		}
	}
	return ids
}

// ServesPort: m's agent-harness@1 service takes a server password. An installed record is the release's, so this asks
// no trust.
func ServesPort(m *Manifest) bool { return ServerPassword(m) != "" }

// ServerPassword: the first credential m generates that its agent-harness@1 service loads, guarding the server port; ""
// when none.
func ServerPassword(m *Manifest) string {
	p := m.HarnessProfile()
	if p == nil {
		return ""
	}
	for _, name := range m.Services[p.Service].Credentials {
		if c, ok := m.Credentials[name]; ok && c.Generate != "" {
			return name
		}
	}
	return ""
}

// HarnessIDs: the harnesses m gives a block, sorted.
func (m *Manifest) HarnessIDs() []string {
	if m == nil {
		return nil
	}
	return sortedKeys(m.Harness)
}

// HarnessPlugins: the plugins m gives harness id.
func (m *Manifest) HarnessPlugins(id string) []Plugin {
	if m == nil || m.Harness[id] == nil {
		return nil
	}
	return m.Harness[id].Plugins
}

// AllPlugins: m's plugins by harness id then manifest order, each with its place (harness.ID.plugins[N]).
func (m *Manifest) AllPlugins() []HarnessPlugin {
	var out []HarnessPlugin
	for _, id := range m.HarnessIDs() {
		for i, p := range m.HarnessPlugins(id) {
			out = append(out, HarnessPlugin{Harness: id, At: fmt.Sprintf("harness.%s.plugins[%d]", id, i), Plugin: p})
		}
	}
	return out
}

type HarnessPlugin struct {
	Harness, At string
	Plugin
}

// harnessHome: d is at or below a reserved_home path of the harness m is: a harness's data in the agents' home may be
// its own data folder.
func (m *Manifest) harnessHome(d string) bool {
	b := m.HarnessProfile()
	if b == nil {
		return false
	}
	for _, h := range b.ReservedHome {
		if d == h || strings.HasPrefix(d, h+"/") {
			return true
		}
	}
	return false
}

func (m *Manifest) checkHarness(p *problems, has Payload) {
	for _, id := range m.HarnessIDs() {
		if !idPattern.MatchString(id) {
			p.add("harness: %q is not a harness's id", id)
		}
	}
	m.checkPlugins(p, has)
	m.checkProviderRunDir(p)
}

// checkHarnessIDs: each harness block is for one of harnesses. The release catalog checks against its own harnesses,
// any other against box.HarnessIDs, which never asks this (the set's load validates the release manifests: asking it
// from there would wait on itself). No harnesses known (a client without a release tree) checks nothing: the box checks
// at install.
func (c Catalog) checkHarnessIDs(harnesses []string) []string {
	out := append(c.checkHarnessAliases(), c.checkCommandWords(harnesses)...)
	if len(harnesses) == 0 {
		return out
	}
	for _, id := range c.IDs() {
		for _, h := range c[id].HarnessIDs() {
			if idPattern.MatchString(h) && !slices.Contains(harnesses, h) {
				out = append(out, fmt.Sprintf("extension %s: harness.%s: %s is not one of the release's harnesses (%s)",
					id, h, h, strings.Join(harnesses, ", ")))
			}
		}
	}
	return out
}

// checkHarnessAliases: no two harnesses claim one alias, and no alias is another harness's id (the alias table is one id
// per word; a harness's own id is its word already).
func (c Catalog) checkHarnessAliases() []string {
	var out []string
	by := map[string]string{}
	for _, id := range c.Harnesses() {
		by[id] = id
	}
	for _, id := range c.Harnesses() {
		a := c[id].HarnessProfile().Alias
		if a == "" || a == id {
			continue
		}
		switch first, ok := by[a]; {
		case ok && first == a:
			out = append(out, fmt.Sprintf("the alias %s of harness %s is harness %s's id", a, id, a))
		case ok:
			out = append(out, fmt.Sprintf("harnesses %s and %s both claim the alias %s", first, id, a))
		default:
			by[a] = id
		}
	}
	return out
}

// coreEtcNames: the core's own names in /etc/abox, never a harness id: a harness's /etc/abox/ID is its render's whole.
var coreEtcNames = []string{"ext", "pages", "prompts", "proxy", "provider-env", "repo-env", "restart-owed", "root", "tree", "web"}

// checkHarnessEtc: no harness takes a core /etc/abox name, and no extension declares a file in a harness's config
// folder: the render prunes every file there it does not name.
func (c Catalog) checkHarnessEtc(harnesses []string) []string {
	var out []string
	for _, id := range c.Harnesses() {
		if slices.Contains(coreEtcNames, id) {
			out = append(out, fmt.Sprintf("extension %s: a harness's id is its folder /etc/abox/%s, which is the core's", id, id))
		}
	}
	all := slices.Clone(harnesses)
	for _, id := range c.Harnesses() {
		if !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	for _, id := range c.IDs() {
		for i, f := range c[id].Files {
			for _, h := range all {
				if strings.HasPrefix(f.Target, "/etc/abox/"+h+"/") {
					out = append(out, fmt.Sprintf("extension %s: files[%d].target %s is in the %s harness's config folder, which its render owns", id, i, f.Target, h))
				}
			}
		}
	}
	return out
}

// checkProviderRunDir: an agents' provider's RuntimeDirectory=ID and an own service's would clash: never both in one
// extension.
func (m *Manifest) checkProviderRunDir(p *problems) {
	provider := ""
	for _, name := range m.ServiceNames() {
		if m.agentsProvider(name) {
			provider = name
		}
	}
	if provider == "" {
		return
	}
	for _, name := range m.ServiceNames() {
		if m.Services[name].Account() == AsOwn {
			p.add("services.%s: the service's /run/%s (RuntimeDirectory=%s) belongs to the agents' provider %s. An extension with an agents' provider has no service of its own",
				name, m.ID, m.ID, provider)
		}
	}
}
