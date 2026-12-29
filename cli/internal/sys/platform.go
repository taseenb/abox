package sys

import (
	"os"
	"strings"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

func Distro(fsys FS, path string) (id, version string) {
	data, err := fsys.ReadFileLimit(path, 1<<20)
	if err != nil {
		return "unknown", "unknown"
	}
	return osReleaseField(data, "ID"), osReleaseField(data, "VERSION_ID")
}

func osReleaseField(data []byte, key string) string {
	if value := osReleaseRaw(data, key); value != "" {
		return value
	}
	return "unknown"
}

func osReleaseRaw(data []byte, key string) string {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, "=")
		if fields[0] != key {
			continue
		}
		if len(fields) > 1 {
			return strings.TrimSuffix(strings.TrimPrefix(fields[1], `"`), `"`)
		}
		return ""
	}
	return ""
}

func OSReleaseValue(fsys FS, path, key string) string {
	if info, err := fsys.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := fsys.ReadFileLimit(path, 1<<20)
	if err != nil {
		return ""
	}
	return osReleaseRaw(data, key)
}

func OSReleasePath(getenv func(string) string) string {
	if path := testhooks.Getenv(getenv, "ABOX_OS_RELEASE"); path != "" {
		return path
	}
	return "/etc/os-release"
}

// Hostname is this machine's name (the test build: ABOX_TEST_HOSTNAME when set); "" when it cannot be read.
func Hostname(getenv func(string) string) string {
	if name := testhooks.Getenv(getenv, "ABOX_TEST_HOSTNAME"); name != "" {
		return name
	}
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

func DistroSupported(id, version string) bool {
	switch id + ":" + version {
	case "ubuntu:24.04", "ubuntu:26.04", "debian:12", "debian:13":
		return true
	}
	return false
}

func ArchSupported(machine string) bool {
	return machine == "x86_64" || machine == "aarch64"
}

// HostCommands are the tools the host must already provide (one is the credential tool, named only here).
var HostCommands = []string{"install", "getent", "useradd", "userdel", "loginctl", "systemd-creds", "openssl", "tar", "base64"}
