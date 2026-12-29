package remote

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func fakeELF(machine uint16, class byte) []byte {
	h := make([]byte, 64)
	copy(h, []byte{0x7f, 'E', 'L', 'F', class, 1, 1})
	binary.LittleEndian.PutUint16(h[16:], 2) // ET_EXEC
	binary.LittleEndian.PutUint16(h[18:], machine)
	binary.LittleEndian.PutUint32(h[20:], 1)
	binary.LittleEndian.PutUint16(h[52:], 64)
	binary.LittleEndian.PutUint16(h[54:], 56)
	binary.LittleEndian.PutUint16(h[58:], 64)
	return h
}

var (
	elfAmd64 = fakeELF(62, 2)
	elfArm64 = fakeELF(183, 2)
)

func TestOnlyAnExecutableForTheBoxsMachinePasses(t *testing.T) {
	if err := CheckBinary(elfAmd64, ArchAmd64); err != nil {
		t.Fatal(err)
	}
	if err := CheckBinary(elfArm64, ArchArm64); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		data []byte
		arch Arch
		want string
	}{
		{elfArm64, ArchAmd64, "it is for EM_AARCH64, and the box is amd64"},
		{fakeELF(62, 1), ArchAmd64, "64-bit"},
		{[]byte("#!/bin/bash\necho abox\n"), ArchAmd64, "not a Linux executable"},
		{[]byte{0xcf, 0xfa, 0xed, 0xfe, 7, 0, 0, 1}, ArchArm64, "not a Linux executable"}, // Mach-O: a laptop's own binary
		{elfAmd64, Arch("riscv64"), "no abox binary for a box of architecture riscv64"},
	} {
		if err := CheckBinary(c.data, c.arch); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.arch, err, c.want)
		}
	}
}

type builder struct {
	body []byte
	fail string // stderr of a failed build
	none bool   // go is not installed
	cmds []sys.Cmd
}

func (b *builder) Run(_ context.Context, c sys.Cmd) (sys.Result, error) {
	b.cmds = append(b.cmds, c)
	if b.none {
		return sys.Result{}, sys.ErrNotFound
	}
	if b.fail != "" {
		return sys.Result{ExitCode: 1, Stderr: []byte(b.fail)}, nil
	}
	for i, a := range c.Args {
		if a == "-o" && i+1 < len(c.Args) {
			if err := os.WriteFile(c.Args[i+1], b.body, 0o755); err != nil {
				return sys.Result{}, err
			}
		}
	}
	return sys.Result{}, nil
}

func (b *builder) Start(context.Context, sys.Cmd) (sys.Process, error) {
	return nil, errors.New("not used")
}

func treeNames(t *testing.T, data []byte) map[string]entry {
	t.Helper()
	_, byName := unpack(t, data)
	return byName
}

func TestATreeFromACheckoutGetsTheBinaryBuiltForTheBox(t *testing.T) {
	dir := bareTree(t, "1.2.3-dev", map[string]string{"cli/go.mod": "module github.com/taseenb/abox/cli\n\ngo 1.27.3\n"})
	b := &builder{body: elfArm64}
	s := osSession()
	s.Runner = b
	tree, err := PackSource(context.Background(), s, dir, ArchArm64)
	if err != nil {
		t.Fatal(err)
	}
	got := treeNames(t, tree.Data)["dist/abox_1.2.3-dev_linux_arm64"]
	if got.body != string(elfArm64) || got.mode != 0o755 {
		t.Fatalf("the tree does not carry the built binary, 0755: %+v", got)
	}
	if len(b.cmds) != 1 {
		t.Fatalf("%d commands", len(b.cmds))
	}
	c := b.cmds[0]
	args := strings.Join(c.Args, " ")
	for _, want := range []string{"build -trimpath -buildvcs=false", "-X github.com/taseenb/abox/cli/internal/buildinfo.Version=1.2.3-dev", "./cmd/abox"} {
		if !strings.Contains(args, want) {
			t.Errorf("go %s lacks %q", args, want)
		}
	}
	env := strings.Join(c.Env, " ")
	// GOWORK=off: a go.work above the checkout (a world-writable /tmp) is never read; it could replace a module
	for _, want := range []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=go1.27.3", "GOWORK=off"} {
		if !strings.Contains(env, want) {
			t.Errorf("env %s lacks %s", env, want)
		}
	}
	if c.Name != "go" || c.Dir != filepath.Join(dir, "cli") {
		t.Errorf("ran %s in %s", c.Name, c.Dir)
	}
	if !strings.Contains(tree.Binary, "built here") || !strings.Contains(tree.Binary, "go1.27.3") {
		t.Errorf("Binary %q", tree.Binary)
	}
	if out := c.Args[len(c.Args)-2]; out != "" {
		if _, err := os.Stat(filepath.Dir(out)); !os.IsNotExist(err) {
			t.Errorf("the build directory %s was left", filepath.Dir(out))
		}
	}
}

func TestWithoutGoTheTreeTakesDistOrSaysHowToGetABinary(t *testing.T) {
	gomod := map[string]string{"cli/go.mod": "module x\n\ngo 1.27.3\n"}
	dir := bareTree(t, "1.2.3", gomod)
	s := osSession()
	s.Runner = &builder{none: true}
	_, err := PackSource(context.Background(), s, dir, ArchAmd64)
	if err == nil || !strings.Contains(err.Error(), "has no abox binary for the box (linux/amd64)") || !strings.Contains(err.Error(), "Install Go") || !strings.Contains(err.Error(), "scripts/build.sh") {
		t.Fatalf("%v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "abox_1.2.3_linux_amd64"), elfAmd64, 0o755); err != nil {
		t.Fatal(err)
	}
	tree, err := PackSource(context.Background(), s, dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	if treeNames(t, tree.Data)["dist/abox_1.2.3_linux_amd64"].body != string(elfAmd64) || !strings.Contains(tree.Binary, "in the tree") {
		t.Fatalf("%q", tree.Binary)
	}
	if _, err := PackSource(context.Background(), s, dir, ArchArm64); err == nil || !strings.Contains(err.Error(), "linux/arm64") {
		t.Fatalf("%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "abox_1.2.3_linux_arm64"), elfAmd64, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := PackSource(context.Background(), s, dir, ArchArm64); err == nil || !strings.Contains(err.Error(), "the box is arm64") {
		t.Fatalf("%v", err)
	}
	// a failed build is a failure, not a fallback to an old dist/
	s.Runner = &builder{fail: "cmd/abox/main.go:3: syntax error\n"}
	if _, err := PackSource(context.Background(), s, bareTree(t, "1.2.3", gomod), ArchAmd64); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Fatalf("%v", err)
	}
}

func treeWithBinaries(t *testing.T, amd64, arm64 []byte) []byte {
	t.Helper()
	more := map[string]string{}
	if amd64 != nil {
		more["dist/abox_1.2.3_linux_amd64"] = string(amd64)
	}
	if arm64 != nil {
		more["dist/abox_1.2.3_linux_arm64"] = string(arm64)
	}
	tree, err := PackSource(context.Background(), osSession(), bareTree(t, "1.2.3", more), ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	return tree.Data
}

func TestAReleaseTreeCarriesTheReleasesOwnBinary(t *testing.T) {
	data := treeWithBinaries(t, elfAmd64, elfArm64)
	sums := sha(data) + "  abox-1.2.3-tree.tar.gz\n" + sha(elfAmd64) + "  abox_1.2.3_linux_amd64\n" + sha(elfArm64) + "  abox_1.2.3_linux_arm64\n"
	for _, arch := range []Arch{ArchAmd64, ArchArm64} {
		tree, err := FetchRelease(context.Background(), sessionWith(fakeRelease("1.2.3", data, sums), nil), "1.2.3", arch)
		if err != nil || !strings.Contains(tree.Binary, "dist/abox_1.2.3_linux_"+string(arch)) {
			t.Fatalf("%s: %v %q", arch, err, tree.Binary)
		}
	}
	for _, c := range []struct {
		name string
		data []byte
		sums string
		want string
	}{
		{"no binary for the box", treeWithBinaries(t, elfAmd64, nil), "", "has no abox binary for a box of architecture arm64"},
		{"not the release's own", data, sha(elfAmd64) + "  abox_1.2.3_linux_arm64\n", "does not match the release's abox_1.2.3_linux_arm64"},
		{"not listed", data, "", "does not list abox_1.2.3_linux_arm64"},
	} {
		sums := sha(c.data) + "  abox-1.2.3-tree.tar.gz\n" + c.sums
		_, err := FetchRelease(context.Background(), sessionWith(fakeRelease("1.2.3", c.data, sums), nil), "1.2.3", ArchArm64)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestATreeWithAddedFilesFromGitArchivePasses(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := bareTree(t, "1.2.3", nil)
	bins := t.TempDir()
	for name, body := range map[string][]byte{"abox_1.2.3_linux_amd64": elfAmd64, "abox_1.2.3_linux_arm64": elfArm64} {
		if err := os.WriteFile(filepath.Join(bins, name), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) []byte {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.Output()
		if err != nil {
			t.Skipf("git %v: %v", args, err)
		}
		return out
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "release")
	archive := git("archive", "--format=tar", "--prefix=dist/", "--add-file="+filepath.Join(bins, "abox_1.2.3_linux_amd64"),
		"--add-file="+filepath.Join(bins, "abox_1.2.3_linux_arm64"), "--prefix=", "HEAD")
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(archive)
	_ = zw.Close()
	sums := sha(gz.Bytes()) + "  abox-1.2.3-tree.tar.gz\n" + sha(elfAmd64) + "  abox_1.2.3_linux_amd64\n" + sha(elfArm64) + "  abox_1.2.3_linux_arm64\n"
	tree, err := FetchRelease(context.Background(), sessionWith(fakeRelease("1.2.3", gz.Bytes(), sums), nil), "1.2.3", ArchArm64)
	if err != nil {
		t.Fatalf("the tree release.sh builds is refused: %v", err)
	}
	if tree.Files != 8 {
		t.Fatalf("%d files", tree.Files)
	}
}

func TestTheRealBuildMakesABoxBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("a real go build")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	data, how, err := buildBinary(context.Background(), osSession(), repo, "0.0.0-test", ArchArm64)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckBinary(data, ArchArm64); err != nil || !strings.Contains(how, "built here") {
		t.Fatalf("%v %q", err, how)
	}
}
