package ext

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/box"
)

// The rules only an outside extension meets: its id must not cover the box's names, its data and agents' path stay in
// its own folders, and its hooks are text. What it may do is the same as for abox's own.

const OutsideTextLimit = 256 << 10

var plainPath = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func LoadOutside(r Reader, dir string, own []string) (*Manifest, []string) {
	dir = filepath.Clean(dir)
	m, problems, found := loadOne(r, dir, "", OriginOutside, false)
	if !found {
		return nil, []string{fmt.Sprintf("%s: no %s at the tree's root", dir, ManifestFile)}
	}
	if m == nil {
		return nil, problems
	}
	data, _ := r.ReadFile(filepath.Join(dir, ManifestFile))
	problems = append(problems, place(data, dir, m.checkOutside(r, own))...)
	problems = append(problems, Catalog{m.ID: m}.checkHarnessIDs(box.HarnessIDs())...)
	problems = append(problems, Catalog{m.ID: m}.checkReservedHome(box.Harnesses().ReservedHome)...)
	text, _ := m.reviewTree(r, m.readAsText())
	problems = append(append(problems, text...), m.checkImports(r)...)
	// every check runs in one round, so a second validate shows no new problem
	problems = append(append(problems, m.checkHooks(r)...), m.checkSkills(r)...)
	return m, problems
}

// systemFolders: what systemd and the base system keep in /run, /var/lib, /var/cache and /var/log; no package data dir
// may name one.
var systemFolders = []string{"apt", "credentials", "cryptsetup", "dbus", "debconf", "dpkg", "initramfs", "journal",
	"ldconfig", "lock", "log", "mount", "netns", "private", "shm", "sshd", "sudo", "systemd", "udev", "user"}

// SystemIDs: ids an outside extension may not take besides abox and abox-* (its units get /run/<id>, /var/lib/<id>,
// /var/cache/<id>, /var/log/<id>): systemFolders plus a stock Ubuntu 24.04 or Debian 12 server's. On the box an add
// also refuses any of the four that exists and is not the extension's.
var SystemIDs = append(slices.Clone(systemFolders), "apparmor", "apport", "blkid", "chrony", "cloud", "command-not-found",
	"containerd", "dhcp", "dhcpcd", "dist-upgrade", "fontconfig", "fwupd", "grub", "installer", "landscape",
	"logrotate", "lvm", "lxd", "man", "man-db", "misc", "motd-news", "multipath", "multipathd", "networkd-dispatcher",
	"os-prober", "packagekit", "pam", "plymouth", "polkit-1", "pollinate", "python", "resolvconf", "rsyslog", "snapd",
	"snapshots", "sysstat", "ubuntu-advantage", "ubuntu-release-upgrader", "ucf", "ufw", "unattended-upgrades",
	"update-manager", "update-notifier", "upower", "usbutils", "vim")

func (m *Manifest) checkOutside(r Reader, own []string) []string {
	p := problems{prefix: m.ID}
	if slices.Contains(own, m.ID) {
		p.add("id %q is abox's own extension's", m.ID)
	}
	if c := m.Commands; c != nil && c.Word != m.ID && slices.Contains(own, c.Word) {
		p.add("commands.word: %q is abox's own extension's id. Choose another word", c.Word)
	}
	if m.ID == "abox" || strings.HasPrefix(m.ID, "abox-") || slices.Contains(SystemIDs, m.ID) {
		p.add("id %q names a folder of abox's or the system's (/run/%s, /var/log/%s…). Choose another id", m.ID, m.ID, m.ID)
	}
	if d := m.Data; d != nil {
		roots := []string{"/var/lib/" + m.ID, "/var/backups/" + m.ID}
		for _, dir := range d.Dirs {
			if strings.HasPrefix(dir, "~/") || !strings.HasPrefix(dir, "/") {
				continue
			}
			if !slices.ContainsFunc(roots, func(root string) bool { return dir == root || strings.HasPrefix(dir, root+"/") }) &&
				!m.packageData(dir) {
				p.add("data.dirs: %q is not %s or %s, or below them (or in the agents' home, ~/, or /var/lib/X of a package X or X.* it installs)",
					dir, roots[0], roots[1])
			}
			if !plainPath.MatchString(dir) { // the sandbox's properties are space-separated lists
				p.add("data.dirs: %q is not a plain path (letters, digits, '.', '_', '-' and '/')", dir)
			}
		}
	}
	if a := m.Agents; a != nil {
		tools := "/opt/abox/tools/" + m.ID
		for _, dir := range a.Path {
			if !strings.HasPrefix(dir, "~/") && dir != tools && !strings.HasPrefix(dir, tools+"/") {
				p.add("agents.path: %q is not under %s (or in the agents' home, ~/)", dir, tools)
			}
		}
	}
	for _, rel := range m.Executables() {
		if !cleanRelative(rel) {
			continue
		}
		data, err := r.ReadFile(filepath.Join(m.Dir, filepath.FromSlash(rel)))
		switch {
		case err != nil:
		case len(data) > OutsideTextLimit:
			p.add("%s is larger than %d KiB", rel, OutsideTextLimit>>10)
		case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
			p.add("%s is not text (UTF-8 with no NUL)", rel)
		}
	}
	return p.list
}

// packageData: dir is at or below /var/lib/X where packages.apt installs X or X.*; never abox's or the system's. A
// purge deletes it only when the extension installed the package.
func (m *Manifest) packageData(dir string) bool {
	name, _, _ := strings.Cut(strings.TrimPrefix(dir, "/var/lib/"), "/")
	if !strings.HasPrefix(dir, "/var/lib/") || name == "" || name == "abox" || strings.HasPrefix(name, "abox-") ||
		slices.Contains(systemFolders, name) || m.Packages == nil {
		return false
	}
	return slices.ContainsFunc(m.Packages.Apt, func(pkg string) bool { return pkg == name || strings.HasPrefix(pkg, name+".") })
}

// PackageFolders: the folders /var/lib/X of packages that data.dirs names (packageData), sorted.
func (m *Manifest) PackageFolders() []string {
	var out []string
	if m.Data == nil {
		return nil
	}
	for _, dir := range m.Data.Dirs {
		if own := "/var/lib/" + m.ID; dir != own && !strings.HasPrefix(dir, own+"/") && m.packageData(dir) {
			name, _, _ := strings.Cut(strings.TrimPrefix(dir, "/var/lib/"), "/")
			out = Add(out, "/var/lib/"+name)
		}
	}
	slices.Sort(out)
	return out
}

// MadePackageFolder: the record made folder dir (/var/lib/X): it installed the package X or X.*, or the folder was not
// there when it first declared it.
func (i Installed) MadePackageFolder(dir string) bool {
	name := strings.TrimPrefix(dir, "/var/lib/")
	return slices.ContainsFunc(i.Journal, func(e Entry) bool {
		switch e.Kind {
		case KindPackage:
			return e.Data.Provenance == "created" && (e.Key == name || strings.HasPrefix(e.Key, name+"."))
		case KindDataDir:
			return e.Key == dir || strings.HasPrefix(e.Key, dir+"/")
		}
		return false
	})
}

func orList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}
