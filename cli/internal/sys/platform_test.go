package sys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

func TestDistroReadsOSRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "os-release")
	if err := os.WriteFile(path, []byte("NAME=\"Debian GNU/Linux\"\nID=debian\nVERSION_ID=\"12\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, version := Distro(OSFS{}, path)
	if id != "debian" || version != "12" {
		t.Fatalf("Distro = %q|%q", id, version)
	}
	if id, version := Distro(OSFS{}, filepath.Join(t.TempDir(), "absent")); id != "unknown" || version != "unknown" {
		t.Fatalf("a missing os-release = %q|%q", id, version)
	}
	if want := "/x/os-release"; testhooks.On && OSReleasePath(func(k string) string {
		if k == "ABOX_OS_RELEASE" {
			return want
		}
		return ""
	}) != want {
		t.Error("ABOX_OS_RELEASE does not win")
	}
	if want := "/etc/os-release"; OSReleasePath(func(string) string { return "" }) != want {
		t.Error("the default is not /etc/os-release")
	}
}

// A carriage return is kept (so a CRLF file is not a supported host), and an empty value is unknown.
func TestDistroIsTheAwkOfOSReleaseField(t *testing.T) {
	for _, tc := range []struct{ body, id, version string }{
		{"ID=debian\nID=ubuntu\nVERSION_ID=12\n", "debian", "12"},
		{"ID=\nID=debian\nVERSION_ID=12\n", "unknown", "12"},
		{"ID=debian\r\nVERSION_ID=\"12\"\r\n", "debian\r", "12\"\r"},
		{"ID=a=b\nVERSION_ID=\"\"x\"\"\n", "a", "\"x\""},
		{"NAME=Debian\n", "unknown", "unknown"},
	} {
		path := filepath.Join(t.TempDir(), "os-release")
		if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if id, version := Distro(OSFS{}, path); id != tc.id || version != tc.version {
			t.Errorf("Distro(%q) = %q|%q, want %q|%q", tc.body, id, version, tc.id, tc.version)
		}
	}
}

func TestTheSupportedHostSets(t *testing.T) {
	for _, host := range []string{"debian:12", "debian:13", "ubuntu:24.04", "ubuntu:26.04"} {
		id, version, _ := strings.Cut(host, ":")
		if !DistroSupported(id, version) {
			t.Errorf("%s is not supported", host)
		}
	}
	for _, host := range []string{"debian:11", "ubuntu:22.04", "unknown:unknown", "rhel:9"} {
		id, version, _ := strings.Cut(host, ":")
		if DistroSupported(id, version) {
			t.Errorf("%s is supported", host)
		}
	}
	for _, machine := range []string{"x86_64", "aarch64"} {
		if !ArchSupported(machine) {
			t.Errorf("%s is not supported", machine)
		}
	}
	for _, machine := range []string{"", "riscv64", "armv7l"} {
		if ArchSupported(machine) {
			t.Errorf("%s is supported", machine)
		}
	}
}

// The test build names the machine as ABOX_TEST_HOSTNAME says; else it is the system's name.
func TestHostname(t *testing.T) {
	if testhooks.On && Hostname(func(k string) string { return map[string]string{"ABOX_TEST_HOSTNAME": "box1"}[k] }) != "box1" {
		t.Error("ABOX_TEST_HOSTNAME does not win")
	}
	if name, _ := os.Hostname(); Hostname(func(string) string { return "" }) != name {
		t.Error("the system's name is not the hostname")
	}
}
