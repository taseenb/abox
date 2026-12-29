package ext

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The guard rails over abox's own names. An extension's namespace: units abox-ID or abox-ID-NAME, credentials ID_NAME,
// files under /etc/abox/ext/ID/ or /opt/abox/tools/ID/. Nothing it declares may be abox's own, and no two extensions
// declare the same thing.

func unitNamespace(id string) string { return "abox-" + id }

func credentialPrefix(id string) string { return strings.ReplaceAll(id, "-", "_") + "_" }

func Folders(id string) []string { return []string{"/etc/abox/ext/" + id, "/opt/abox/tools/" + id} }

func unitBase(u string) string {
	if i := strings.LastIndexByte(u, '.'); i > 0 {
		u = u[:i]
	}
	if i := strings.IndexByte(u, '@'); i >= 0 {
		u = u[:i]
	}
	return u
}

func namedAfter(id, unit string) bool {
	base, ns := unitBase(unit), unitNamespace(id)
	return base == ns || strings.HasPrefix(base, ns+"-")
}

func checkID(p *problems, id string) {
	units := box.CoreUnits()
	covers := false
	for _, u := range units {
		covers = covers || namedAfter(id, u)
	}
	for _, prefix := range box.CoreUnitPrefixes {
		covers = covers || overlapsPrefix(unitNamespace(id)+"-", prefix)
	}
	if covers {
		p.add("id %q: its unit names (%s…) overlap with the names of abox's own units. Choose another id", id, unitNamespace(id))
	}
	covers = false
	for _, c := range box.CoreCredentials() {
		covers = covers || strings.HasPrefix(c, credentialPrefix(id))
	}
	for _, prefix := range box.CoreCredentialPrefixes {
		covers = covers || overlapsPrefix(credentialPrefix(id), prefix)
	}
	if covers {
		p.add("id %q: its credential names (%s…) overlap with the names of abox's own credentials. Choose another id", id, credentialPrefix(id))
	}
}

// overlapsPrefix: strings.HasPrefix(a, b) while every core unit prefix is a whole namespace; a prefix that is not makes
// the reverse test matter.
func overlapsPrefix(a, b string) bool { return strings.HasPrefix(a, b) || strings.HasPrefix(b, a) }

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func agentsOwn(t string) bool {
	for _, own := range box.AgentsOwnPaths {
		if overlaps(t, own) {
			return true
		}
	}
	return false
}

func placed(id, t string, file bool) error {
	if t == "" {
		return errors.New("the path is empty")
	}
	if strings.HasPrefix(t, "~/") {
		if !cleanRelative(strings.TrimPrefix(t, "~/")) {
			return fmt.Errorf("%q is not a clean path", t)
		}
		if agentsOwn(t) {
			return fmt.Errorf("%q is abox's own", t)
		}
		return nil
	}
	if path.Clean(t) != t || !path.IsAbs(t) {
		return fmt.Errorf("%q is not a clean absolute path", t)
	}
	folders := Folders(id)
	for _, f := range folders {
		if strings.HasPrefix(t, f+"/") || (!file && t == f) {
			return nil
		}
	}
	return fmt.Errorf("%q is not under %s/ or %s/", t, folders[0], folders[1])
}

func dataOwn(d string) bool {
	if strings.HasPrefix(d, "~/") {
		return agentsOwn(d)
	}
	for _, own := range box.CoreDataDirs {
		if overlaps(d, own) {
			return true
		}
	}
	return false
}

// envReserved: agents' variables no extension sets: the agents' environment reaches the harness server, so what changes
// program lookup, shell, proxy, certificates, configuration or loader is abox's.
var envReserved = []string{"PATH", "HOME", "USER", "SHELL", "BASH_ENV", "ENV", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
	"ALL_PROXY", "FTP_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE"}

// (a harness's own prefixes are its env_prefixes)
var envReservedPrefixes = []string{"LD_", "ABOX_", "NODE_", "BUN_", "GIT_", "XDG_"}

func envIsReserved(name string) bool {
	for _, r := range envReserved {
		if name == r {
			return true
		}
	}
	for _, prefix := range envReservedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// checkSkills checks each skill folder as box.CheckSkill does. The secret scan reads outside skills only: abox's own
// are scanned by TestFirstPartySkillsHoldNoSecret.
func (m *Manifest) checkSkills(r Reader) []string {
	p := problems{prefix: m.ID}
	for _, name := range m.Skills {
		dir := filepath.Join(m.Dir, "skills", name)
		entries, err := r.ReadTree(dir, sys.TreeLimits{Entries: box.AdminEntriesLimit + 1, Bytes: box.AdminTotalLimit + 1})
		if errors.Is(err, sys.ErrTreeLimit) {
			p.add("skills/%s: more than %d files or %d MiB", name, box.AdminEntriesLimit, box.AdminTotalLimit>>20)
			continue
		}
		if err != nil {
			p.add("skills/%s: cannot read it: %v", name, err)
			continue
		}
		list := []box.TreeEntry{{Path: "skills", Kind: box.EntryDir}, {Path: "skills/" + name, Kind: box.EntryDir}}
		for _, e := range entries {
			kind := box.EntryOther
			switch {
			case e.Mode.IsDir():
				kind = box.EntryDir
			case e.Mode.IsRegular() && e.Link == "" && (e.Data != nil || e.Size == 0):
				kind = box.EntryFile
			}
			list = append(list, box.TreeEntry{Path: "skills/" + name + "/" + e.Name, Kind: kind, Data: e.Data})
		}
		for _, line := range box.CheckSkill(list, m.Origin != OriginAbox) {
			p.add("%s", line)
		}
	}
	return p.list
}

func (c Catalog) checkDeclared() []string {
	var out []string
	seen := map[string]map[string]string{}
	declare := func(p *problems, space, field, name, id string) {
		if seen[space] == nil {
			seen[space] = map[string]string{}
		}
		if other, ok := seen[space][name]; ok && other != id {
			p.add("%s: %q is declared by %s too", field, name, other)
			return
		}
		seen[space][name] = id
	}
	type dataDir struct{ dir, id string }
	var dirs []dataDir
	for _, id := range c.IDs() {
		m := c[id]
		p := problems{prefix: id}
		for _, u := range m.ServiceUnits() {
			declare(&p, "unit", "services", u, id)
		}
		for _, u := range m.AgentsServiceUnits() {
			declare(&p, "user", "services", u, id)
		}
		for _, name := range sortedKeys(m.Credentials) {
			declare(&p, "credential", "credentials", name, id)
		}
		for _, f := range m.Files {
			declare(&p, "file", "files", f.Target, id)
		}
		for _, name := range m.Skills {
			declare(&p, "skill", "skills", name, id)
		}
		// the MCP servers' names, the extension's own and its plugins', are one name space: a harness keeps one of a name
		for _, name := range m.MCPServerNames() {
			declare(&p, "mcp", "agents.mcp_servers", name, id)
		}
		for _, pl := range m.AllPlugins() {
			declare(&p, "plugin", "harness."+pl.Harness+".plugins", pl.Name, id)
			for _, name := range sortedKeys(pl.MCPServers) {
				declare(&p, "mcp", pl.At+".mcp_servers", name, id)
			}
		}
		// ~/.ID is extension ID's: no other extension declares in it
		for _, t := range append(append(m.homePaths(), m.PluginPaths()...), m.checkReads()...) {
			for _, other := range c.IDs() {
				if other != id && overlaps(t, Namespace(other)) {
					p.add("%q is in %s, extension %s's folder of the agents' home", t, Namespace(other), other)
				}
			}
		}
		if m.Data != nil {
			for _, d := range m.DataDirs() {
				for _, other := range dirs {
					switch {
					case other.id == id:
					case d == other.dir:
						p.add("data.dirs: %q is declared by %s too", d, other.id)
					case strings.HasPrefix(d, other.dir+"/"):
						p.add("data.dirs: %q is inside %s's %q", d, other.id, other.dir)
					case strings.HasPrefix(other.dir, d+"/"):
						p.add("data.dirs: %q is around %s's %q", d, other.id, other.dir)
					}
				}
			}
			for _, d := range m.DataDirs() {
				dirs = append(dirs, dataDir{d, id})
			}
		}
		out = append(out, p.list...)
	}
	return out
}

// checkReservedHome: no extension declares a path in another harness's reserved_home, nor has a check read one (by
// harness id, read after the load).
func (c Catalog) checkReservedHome(reserved map[string][]string) []string {
	var out []string
	for _, id := range c.IDs() {
		for _, p := range append(c[id].homePaths(), c[id].checkReads()...) {
			for _, h := range slices.Sorted(maps.Keys(reserved)) {
				if h == id {
					continue
				}
				if slices.ContainsFunc(reserved[h], func(r string) bool { return overlaps(p, r) }) {
					out = append(out, fmt.Sprintf("extension %s: %q is the harness %s's (its reserved_home)", id, p, h))
				}
			}
		}
	}
	return out
}

func (c Catalog) reservedHomes() map[string][]string {
	out := map[string][]string{}
	for _, id := range c.Harnesses() {
		if p := c[id].HarnessProfile(); p != nil && len(p.ReservedHome) > 0 {
			out[id] = p.ReservedHome
		}
	}
	return out
}
