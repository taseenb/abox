package ext

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func outsideHello() map[string][]byte {
	return map[string][]byte{
		"extension.json": []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d", "icon": "icon.png",
  "data": {"dirs": ["/var/lib/hello", "/var/backups/hello/db"], "backup": "data/backup", "restore": "data/restore"},
  "services": {"hello": {"run": ["/opt/abox/tools/hello/hello", "--port", "8080"]},
    "tick": {"run": ["/bin/true"], "type": "oneshot"},
    "watch": {"run": ["/bin/true"], "as": "agents"}},
  "agents": {"path": ["/opt/abox/tools/hello/bin", "~/.local/hello/bin"]}}`),
		"data/backup":  []byte("#!/bin/sh\n"),
		"data/restore": []byte("#!/bin/sh\n"),
		"icon.png":     PlaceholderIcon(),
	}
}

func loadOutside(t *testing.T, files map[string][]byte, own ...string) (*Manifest, []string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "tree")
	return LoadOutside(FilesReader(root, files), root, own)
}

func TestAValidOutsideExtensionLoads(t *testing.T) {
	m, problems := loadOutside(t, outsideHello(), "docker", "hindsight", "mise")
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	if m.ID != "hello" || m.Origin != OriginOutside || m.Data.Restore != "data/restore" {
		t.Fatalf("%+v", m)
	}
}

func TestTheOutsideRules(t *testing.T) {
	manifest := func(pairs ...string) func(map[string][]byte) {
		return func(f map[string][]byte) {
			for i := 0; i < len(pairs); i += 2 {
				f["extension.json"] = []byte(strings.Replace(string(f["extension.json"]), pairs[i], pairs[i+1], 1))
			}
		}
	}
	cases := []struct {
		name, want string
		change     func(map[string][]byte)
		own        []string
	}{
		{"a first-party id", `id "hello" is abox's own extension's`, func(map[string][]byte) {}, []string{"hello"}},
		{"another's data dir", `data.dirs: "/var/lib/other" is not /var/lib/hello or /var/backups/hello, or below them`, manifest("/var/lib/hello", "/var/lib/other"), nil},
		{"a data dir that only starts like its id", `"/var/backups/hellox"`, manifest("/var/backups/hello/db", "/var/backups/hellox"), nil},
		{"a PATH folder of /etc", `agents.path: "/etc/abox/ext/hello/bin" is not under /opt/abox/tools/hello`, manifest("/opt/abox/tools/hello/bin", "/etc/abox/ext/hello/bin"), nil},
		{"a hook that is not UTF-8", "data/backup is not text (UTF-8 with no NUL)", func(f map[string][]byte) { f["data/backup"] = []byte("#!/bin/sh\n\xff\xfe") }, nil},
		{"a hook with a NUL", "data/backup is not text", func(f map[string][]byte) { f["data/backup"] = []byte("#!/bin/sh\x00") }, nil},
		{"a data hook over 256 KiB", "data/backup is larger than 256 KiB", func(f map[string][]byte) { f["data/backup"] = []byte(strings.Repeat("#", 256<<10+1)) }, nil},
		{"a data dir in the home that reads as two", `data.dirs: "~/a /etc" is not a clean, plain path`, manifest("/var/lib/hello", "~/a /etc"), nil},
		{"a data dir in the home that reads as a bind", `data.dirs: "~/a:/etc" is not a clean, plain path`, manifest("/var/lib/hello", "~/a:/etc"), nil},
		{"a package's data dir it does not install", `data.dirs: "/var/lib/containerd" is not /var/lib/hello`,
			manifest("/var/lib/hello", "/var/lib/containerd"), nil},
		{"the system's data dir of a package", `data.dirs: "/var/lib/dpkg" is not /var/lib/hello`,
			manifest(`"data":`, `"packages": {"apt": ["dpkg"]}, "data":`, "/var/lib/hello", "/var/lib/dpkg"), nil},
		{"abox's data dir", `data.dirs: "/var/lib/abox" is not /var/lib/hello`,
			manifest(`"data":`, `"packages": {"apt": ["abox"]}, "data":`, "/var/lib/hello", "/var/lib/abox"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := outsideHello()
			c.change(files)
			_, problems := loadOutside(t, files, c.own...)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
}

// A package's data folder: /var/lib/X, outside the extension's namespace, when its packages.apt installs X or X.*.
func TestAnOutsideExtensionKeepsAPackagesData(t *testing.T) {
	files := outsideHello()
	files["extension.json"] = []byte(strings.Replace(strings.Replace(string(files["extension.json"]), `"data":`,
		`"packages": {"apt": ["containerd.io"]}, "data":`, 1), `"/var/lib/hello", `, `"/var/lib/hello", "/var/lib/containerd", `, 1))
	if _, problems := loadOutside(t, files); problems != nil {
		t.Fatalf("a package's data folder: %q", problems)
	}
}

// What only abox's own extensions could declare is declared by any extension now, at its risk level.
func TestAnOutsideExtensionDeclaresAnAptRepository(t *testing.T) {
	files := outsideHello()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"data":`, `"packages": {"apt": ["hello-server"],
  "apt_repository": {"url": "https://apt.example.org", "key": "https://apt.example.org/key.asc",
    "key_sha256": "`+strings.Repeat("ab", 32)+`", "suite": "stable", "components": ["main"]}}, "data":`, 1))
	m, problems := loadOutside(t, files)
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	if r := m.Risk(nil); r.Level != RiskRoot {
		t.Errorf("an apt repository: %+v", r)
	}
}

func TestAnOutsideIDNamesNoSystemOrAboxFolder(t *testing.T) {
	for _, id := range []string{"abox", "abox-admin", "abox-hook", "credentials", "user", "systemd", "dbus", "journal", "private", "apt", "sudo",
		"containerd", "snapd", "polkit-1", "pam", "ufw", "dhcp", "grub", "fwupd", "unattended-upgrades", "cloud", "misc"} {
		t.Run(id, func(t *testing.T) {
			files := map[string][]byte{}
			for name, data := range outsideHello() {
				files[strings.ReplaceAll(name, "hello", id)] = []byte(strings.ReplaceAll(string(data), "hello", id))
			}
			_, problems := loadOutside(t, files)
			if want := fmt.Sprintf("id %q names a folder", id); !strings.Contains(strings.Join(problems, "\n"), want) {
				t.Fatalf("want %q in:\n%s", want, strings.Join(problems, "\n"))
			}
		})
	}
}
