package remote

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A box's `abox` is the tree's dist/abox_<version>_linux_<arch> (a release tree holds both architectures).

func BoxBinary(version string, arch Arch) string { return "abox_" + version + "_linux_" + string(arch) }

func TreeBinary(version string, arch Arch) string { return "dist/" + BoxBinary(version, arch) }

const maxBinaryBytes = 64 << 20

var elfMachine = map[Arch]elf.Machine{ArchAmd64: elf.EM_X86_64, ArchArm64: elf.EM_AARCH64}

func CheckBinary(data []byte, arch Arch) error {
	want, ok := elfMachine[arch]
	if !ok {
		return fmt.Errorf("there is no abox binary for a box of architecture %s", arch)
	}
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return errors.New("it is not a Linux executable")
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS64 || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return errors.New("it is not a 64-bit Linux executable")
	}
	if f.Machine != want {
		return fmt.Errorf("it is for %s, and the box is %s", f.Machine, arch)
	}
	return nil
}

// boxBinary: built from dir/cli with this machine's go (the freshest), else dir/dist/<name>, else a refusal saying how.
func boxBinary(ctx context.Context, s sys.Session, dir, version string, arch Arch) (data []byte, how string, err error) {
	name := BoxBinary(version, arch)
	if fi, err := s.FS.Lstat(filepath.Join(dir, "cli", "go.mod")); err == nil && fi.Mode().IsRegular() {
		data, how, err := buildBinary(ctx, s, dir, version, arch)
		switch {
		case err == nil:
			return data, how, nil
		case !errors.Is(err, sys.ErrNotFound):
			return nil, "", err
		}
	}
	dist := filepath.Join(dir, "dist", name)
	fi, err := s.FS.Lstat(dist)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, "", fmt.Errorf("--source %s has no abox binary for the box (linux/%s). Install Go on this machine so that the client can build it from %s/cli, or run scripts/build.sh in %s first", dir, arch, dir, dir)
	}
	if fi.Size() > maxBinaryBytes {
		return nil, "", fmt.Errorf("%s is larger than %d bytes, so it is not an abox binary", dist, maxBinaryBytes)
	}
	data, err = s.FS.ReadFile(dist)
	if err != nil {
		return nil, "", err
	}
	if err := CheckBinary(data, arch); err != nil {
		return nil, "", fmt.Errorf("%s: %w", dist, err)
	}
	return data, "dist/" + name + ", built by scripts/build.sh. Rebuild it after changing cli/", nil
}

var regexpGoVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)

func goPin(gomod []byte) string {
	for _, line := range strings.Split(string(gomod), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "go" {
			return f[1]
		}
	}
	return ""
}

// buildBinary builds like scripts/build.sh (static, -trimpath, pinned GOTOOLCHAIN); nothing of the checkout runs.
func buildBinary(ctx context.Context, s sys.Session, dir, version string, arch Arch) ([]byte, string, error) {
	gomod, err := s.FS.ReadFile(filepath.Join(dir, "cli", "go.mod"))
	if err != nil {
		return nil, "", err
	}
	pin := goPin(gomod)
	if !regexpGoVersion.MatchString(pin) {
		return nil, "", fmt.Errorf("%s/cli/go.mod does not name a Go release (it needs a `go` line)", dir)
	}
	tmp, err := s.FS.MkdirTemp("", "abox-binary-*")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = s.FS.RemoveAll(tmp) }()
	out := filepath.Join(tmp, BoxBinary(version, arch))
	res, err := s.Runner.Run(ctx, sys.Cmd{
		Name: "go",
		Args: []string{"build", "-trimpath", "-buildvcs=false",
			"-ldflags", "-s -w -buildid= -X github.com/taseenb/abox/cli/internal/buildinfo.Version=" + version,
			"-o", out, "./cmd/abox"},
		Dir: filepath.Join(dir, "cli"),
		// GOWORK=off: a go.work planted in a world-writable directory above the checkout could replace a module
		Env: []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + string(arch), "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=go" + pin,
			"GOWORK=off"},
		Timeout: sys.TimeoutBuild,
	})
	if err != nil {
		return nil, "", err
	}
	if !res.OK() {
		return nil, "", fmt.Errorf("go build of the box's binary (linux/%s) failed: %s", arch, lastLine(strings.TrimSpace(string(res.Stderr))))
	}
	data, err := s.FS.ReadFile(out)
	if err != nil {
		return nil, "", err
	}
	if err := CheckBinary(data, arch); err != nil {
		return nil, "", fmt.Errorf("the binary go built: %w", err)
	}
	return data, "built here from " + dir + "/cli with go" + pin, nil
}
