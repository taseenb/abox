package ext

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// NpmPackage: one pinned npm tarball: hostpkg's fetcher downloads it, checks its sha512 integrity and unpacks package/
// into To under /opt/abox/ID/. Integrity is keyed by target (linux-x64, linux-arm64; Name may hold {target}) or "any".
type NpmPackage struct {
	Name      string            `json:"name" schema:"required"`
	Version   string            `json:"version" schema:"required"`
	Integrity map[string]string `json:"integrity" schema:"required"`
	To        string            `json:"to" schema:"required"`
}

// NpmAny: the key every box takes; NpmTargets: per-target keys by dpkg architecture.
const NpmAny = "any"

var NpmTargets = map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}

var (
	npmNamePattern      = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)
	npmVersionPattern   = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)
	npmIntegrityPattern = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)
	npmKeyPattern       = regexp.MustCompile(`^(any|linux-x64|linux-arm64)$`)
	// a name that may hold {target}; a folder below /opt/abox/ (Check holds it to the id's)
	npmNamePatternWithTarget = regexp.MustCompile(`^(@[a-z0-9{][a-z0-9._{}-]*/)?[a-z0-9{][a-z0-9._{}-]*$`)
	npmToPattern             = regexp.MustCompile(`^/opt/abox/[a-z][a-z0-9-]{1,31}(/[A-Za-z0-9._-]+)*/?$`)
)

// treeOwn: abox's own folders an npm pin never unpacks into.
var treeOwn = []string{"bin", "lib", "runner", "web", "config", "systemd", "static", "extensions", "contracts", "tools",
	"scripts", "tests", "dist", "docs", "plans", "site", "cli"}

// For: the name and integrity for dpkg architecture arch; false when none.
func (n NpmPackage) For(arch string) (name, integrity string, ok bool) {
	if sri, ok := n.Integrity[NpmAny]; ok {
		return n.Name, sri, true
	}
	target := NpmTargets[arch]
	sri, ok := n.Integrity[target]
	if target == "" || !ok {
		return "", "", false
	}
	return strings.ReplaceAll(n.Name, "{target}", target), sri, true
}

// Dir: To without its trailing slash.
func (n NpmPackage) Dir() string { return strings.TrimSuffix(n.To, "/") }

// NpmMarker: the pin folder's file naming its pin (first line: name, version, integrity); hostpkg.NpmMarker's, held
// equal by tests.
const NpmMarker = ".abox-npm"

// Installed: the version of n that dir holds by its marker, and whether it is one of n's builds; "" when none.
func (n NpmPackage) Installed(read func(string) ([]byte, error), dir string) (version string, pinned bool) {
	data, err := read(filepath.Join(dir, NpmMarker))
	if err != nil {
		return "", false
	}
	head, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(head)
	if len(fields) != 3 {
		return "", false
	}
	return fields[1], fields[1] == n.Version && slices.Contains(slices.Collect(maps.Values(n.Integrity)), fields[2])
}

func (m *Manifest) checkNpm(p *problems) {
	root := "/opt/abox/" + m.ID
	if slices.Contains(treeOwn, m.ID) && len(m.Packages.Npm) > 0 {
		p.add("packages.npm[0].to: %s is abox's own folder", root)
	}
	seen := map[string]int{}
	for i, n := range m.Packages.Npm {
		at := fmt.Sprintf("packages.npm[%d]", i)
		bare := strings.ReplaceAll(n.Name, "{target}", "x")
		if !npmNamePattern.MatchString(bare) || len(n.Name) > 214 {
			p.add("%s.name %q is not an npm package name", at, n.Name)
		}
		if !npmVersionPattern.MatchString(n.Version) {
			p.add("%s.version %q is not a pinned version (MAJOR.MINOR.PATCH)", at, n.Version)
		}
		keys := slices.Sorted(maps.Keys(n.Integrity))
		switch {
		case len(keys) == 0:
			p.add("%s.integrity is empty", at)
		case slices.Contains(keys, NpmAny) && len(keys) > 1:
			p.add("%s.integrity: any or the targets, not both", at)
		case !slices.Contains(keys, NpmAny) && !strings.Contains(n.Name, "{target}"):
			p.add("%s.name: a per-target integrity needs {target} in the name", at)
		case slices.Contains(keys, NpmAny) && strings.Contains(n.Name, "{target}"):
			p.add("%s.name: {target} needs a per-target integrity (linux-x64, linux-arm64)", at)
		}
		for _, k := range keys {
			switch {
			case !npmKeyPattern.MatchString(k):
				p.add("%s.integrity: %q is not any, linux-x64 or linux-arm64", at, k)
			case !npmIntegrityPattern.MatchString(n.Integrity[k]):
				p.add("%s.integrity.%s must be sha512-BASE64 (npm's integrity)", at, k)
			}
		}
		dir := n.Dir()
		if !strings.HasPrefix(n.To, "/") || path.Clean(dir) != dir || (dir != root && !strings.HasPrefix(dir, root+"/")) {
			p.add("%s.to %q must be %s/ or below", at, n.To, root)
			continue
		}
		if j, ok := seen[dir]; ok {
			p.add("%s.to %s is packages.npm[%d]'s too", at, n.To, j)
		}
		seen[dir] = i
	}
}

// inNpmPackage: dir is clean and at or below one of m's npm `to` folders: its binaries may join the agents' PATH.
func (m *Manifest) inNpmPackage(dir string) bool {
	if path.Clean(dir) != dir || !path.IsAbs(dir) {
		return false
	}
	return slices.ContainsFunc(m.Packages.Npm, func(n NpmPackage) bool {
		to, root := n.Dir(), "/opt/abox/"+m.ID
		if to != root && !strings.HasPrefix(to, root+"/") {
			return false
		}
		return dir == to || strings.HasPrefix(dir, to+"/")
	})
}
