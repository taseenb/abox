package ext

import (
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// Manifest.Check's blocks for the packages, the credentials, the data and the skills, called in its order.

func (m *Manifest) checkPackages(p *problems) {
	if m.Packages == nil {
		return
	}
	if len(m.Packages.Apt) == 0 && len(m.Packages.Npm) == 0 {
		p.add("packages: give apt or npm (or neither key)")
	}
	m.checkNpm(p)
	for _, name := range m.Packages.Apt {
		if !packagePattern.MatchString(name) {
			p.add("packages.apt: %q is not a package name. Use lowercase letters, digits, + . and -, and never end with -, which apt reads as a removal", name)
		}
	}
	if r := m.Packages.Repository; r != nil {
		checkRepository(p, r)
	}
	for i, c := range m.Packages.Conflicts {
		switch {
		case !packagePattern.MatchString(c.Package):
			p.add("packages.conflicts[%d]: %q is not a package name", i, c.Package)
		case slices.Contains(m.Packages.Apt, c.Package):
			p.add("packages.conflicts[%d]: %s is also in packages.apt", i, c.Package)
		}
		if strings.TrimSpace(c.Why) == "" {
			p.add("packages.conflicts[%d]: why is empty", i)
		}
	}
	checkPackagedUnits(p, m.Packages)
}

func (m *Manifest) checkCredentials(p *problems) {
	for _, name := range sortedKeys(m.Credentials) {
		c := m.Credentials[name]
		switch {
		case !credPattern.MatchString(name):
			p.add("credentials: %q is not a credential name", name)
		case !strings.HasPrefix(name, credentialPrefix(m.ID)) || name == credentialPrefix(m.ID):
			p.add("credentials: %q is not named after the extension (%sNAME)", name, credentialPrefix(m.ID))
		}
		switch {
		case c.Supplied && c.Generate != "":
			p.add("credentials.%s: set generate or supplied, not both. abox generates one, and the admin seals the other", name)
		case c.Supplied && c.UnlessData != "":
			p.add("credentials.%s.unless_data guards a generated credential: a supplied one is never generated", name)
		case c.Supplied:
		case c.Generate == "":
			p.add("credentials.%s: give generate (\"hex32\") or supplied (true: a value the admin seals)", name)
		case !slices.Contains(generators, c.Generate):
			p.add("credentials.%s.generate must be \"hex32\"", name)
		}
		if c.UnlessData != "" && !m.belowRootData(c.UnlessData) {
			p.add("credentials.%s.unless_data %q is not at or below one of the extension's root data folders (data.dirs below /var/lib/ or /var/backups/)", name, c.UnlessData)
		}
		m.checkCredentialUse(p, name, c)
	}
}

func (m *Manifest) checkData(p *problems, has Payload) {
	d := m.Data
	if d == nil {
		return
	}
	for _, dir := range d.Dirs {
		if err := checkDataDir(dir); err != nil {
			p.add("data.dirs: %v", err)
		} else if dataOwn(dir) && !m.harnessHome(dir) {
			p.add("data.dirs: %q is abox's own", dir)
		}
	}
	m.checkOwners(p)
	if (d.Backup == "") != (d.Restore == "") {
		p.add("data: backup and restore go together")
	}
	m.checkHookFolders(p)
	for _, role := range []string{HookBackup, HookRestore} {
		switch h := m.hook(role); {
		case h.Entry() && m.Entry == "":
			p.add("%s", noEntry("data."+role, "file"))
		case h != "" && !h.Entry():
			m.checkPayload(p, "data", string(h), has)
		}
	}
}

func (m *Manifest) checkSkillFolders(p *problems, has Payload) {
	for _, name := range m.Skills {
		switch {
		case !box.SkillName.MatchString(name) || len(name) > box.SkillNameMax:
			p.add("skills/%s: %q is not a skill name. Use words of lowercase letters and digits joined by single dashes, %d at most",
				name, name, box.SkillNameMax)
		case !has("skills/" + name + "/SKILL.md"):
			p.add("skills/%s: a skill needs its SKILL.md", name)
		}
	}
}
