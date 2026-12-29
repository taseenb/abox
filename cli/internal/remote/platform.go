package remote

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Commands assume no systemd, apt or os-release: they ask the box, and Supported() alone says which boxes are allowed.

type OS string

type Init string

type Arch string

const (
	OSLinux  OS = "linux"
	OSDarwin OS = "darwin"

	InitSystemd Init = "systemd"
	InitLaunchd Init = "launchd"
	InitOther   Init = "other"

	ArchAmd64 Arch = "amd64"
	ArchArm64 Arch = "arm64"
)

type Platform struct {
	OS            OS
	Distro        string // /etc/os-release ID; "" where there is none
	DistroVersion string // VERSION_ID
	Arch          Arch
	Init          Init
	User          string
	Sudo          bool
	AboxInstalled bool
	AboxVersion   string // "" when abox is not installed, or its version could not be read
}

// scriptPlatform is the preflight program (`sh -c`, any login shell). Structural facts come first and the parser keeps
// each key's first line, so a value with a newline cannot forge a structural line.
const scriptPlatform = `printf 'os=%s\n' "$(uname -s 2>/dev/null)"
printf 'arch=%s\n' "$(uname -m 2>/dev/null)"
if [ -d /run/systemd/system ]; then echo init=systemd; elif [ "$(uname -s 2>/dev/null)" = Darwin ]; then echo init=launchd; else echo init=other; fi
printf 'user=%s\n' "$(id -un 2>/dev/null)"
if command -v sudo >/dev/null 2>&1; then echo sudo=yes; else echo sudo=no; fi
if [ -r /etc/os-release ]; then ( . /etc/os-release 2>/dev/null; printf 'distro=%s\ndistro_version=%s\ndistro_like=%s\n' "${ID-}" "${VERSION_ID-}" "${ID_LIKE-}" ); fi
if command -v abox >/dev/null 2>&1; then printf 'abox=%s\n' "$(abox version 2>/dev/null | sed -n '1s/^abox //p')"; fi`

var safeValue = regexp.MustCompile(`^[A-Za-z0-9._+~:@/-]{0,64}$`)

func clean(v string) string {
	if safeValue.MatchString(v) {
		return v
	}
	return "?"
}

func ParsePlatform(out []byte) (Platform, error) {
	seen := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !ok {
			continue
		}
		switch key {
		case "os", "arch", "init", "user", "sudo", "distro", "distro_version", "distro_like", "abox":
			if _, dup := seen[key]; !dup {
				seen[key] = value
			}
		}
	}
	for _, key := range []string{"os", "arch", "init", "user"} {
		if seen[key] == "" {
			return Platform{}, fmt.Errorf("the box's answer to the preflight check is incomplete (no %s). Is the box a Unix machine with sh?", key)
		}
	}
	p := Platform{
		OS:            OS(strings.ToLower(clean(seen["os"]))),
		Distro:        clean(seen["distro"]),
		DistroVersion: clean(seen["distro_version"]),
		Arch:          archOf(clean(seen["arch"])),
		Init:          Init(clean(seen["init"])),
		User:          clean(seen["user"]),
		Sudo:          seen["sudo"] == "yes",
	}
	switch p.Init {
	case InitSystemd, InitLaunchd:
	default:
		p.Init = InitOther
	}
	if v, ok := seen["abox"]; ok {
		p.AboxInstalled = true
		p.AboxVersion = clean(v)
	}
	return p, nil
}

func archOf(machine string) Arch {
	switch machine {
	case "x86_64", "amd64":
		return ArchAmd64
	case "aarch64", "arm64":
		return ArchArm64
	}
	return Arch(machine)
}

func (p Platform) Describe() string {
	name := string(p.OS)
	if p.Distro != "" {
		name = p.Distro
		if p.DistroVersion != "" {
			name += " " + p.DistroVersion
		}
	}
	return fmt.Sprintf("%s, %s, %s", name, p.Arch, p.Init)
}

// Supported says why this platform cannot be a box, or nil; the distribution's version is the installer's to judge.
func (p Platform) Supported() error {
	switch {
	case p.OS == OSDarwin:
		return errors.New("this machine runs macOS, and a box must run Ubuntu or Debian")
	case p.OS != OSLinux:
		return fmt.Errorf("this machine runs %s, and a box must run Ubuntu or Debian", p.OS)
	case p.Distro != "ubuntu" && p.Distro != "debian":
		return fmt.Errorf("this machine runs %s, and a box must run Ubuntu or Debian", orUnknown(p.Distro))
	case p.Init != InitSystemd:
		return fmt.Errorf("this %s machine does not run systemd, and the box's services need it", p.Distro)
	case p.Arch != ArchAmd64 && p.Arch != ArchArm64:
		return fmt.Errorf("this machine's architecture is %s, and a box must be x86_64 or aarch64", p.Arch)
	}
	return nil
}

func orUnknown(s string) string {
	if s == "" || s == "?" {
		return "a distribution this client cannot read"
	}
	return s
}

func (x *Executor) Preflight(ctx context.Context, s sys.Session, box Box) (Platform, error) {
	out, err := x.Exec(ctx, s, Request{Box: box, Program: []string{"sh", "-c", scriptPlatform, "sh"}, Mode: ModeCapture})
	if err != nil {
		return Platform{}, err
	}
	return ParsePlatform(out.Stdout)
}
