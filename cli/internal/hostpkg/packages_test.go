package hostpkg

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// Branches the install replay does not reach.

type packagesWorld struct {
	tmp       string // TMPDIR of the test
	t         *testing.T
	run       *systest.FakeRunner
	p         box.Paths
	root, bin string
	env       map[string]string
	k         *Packages
	out, err  bytes.Buffer

	dpkg        map[string]bool // installed packages
	held        map[string]bool // those of dpkg that the admin holds
	aptFails    map[string]bool // packages apt cannot install
	updateFails bool
	downloads   map[string]string // URL -> content (absent: a 404)
	machine     string
	staged      string // what a staged or installed opencode says
}

func newPackagesWorld(t *testing.T) *packagesWorld {
	t.Helper()
	root := t.TempDir()
	w := &packagesWorld{t: t, run: &systest.FakeRunner{}, root: root, bin: filepath.Join(root, "bin"), env: map[string]string{},
		dpkg: map[string]bool{}, aptFails: map[string]bool{}, downloads: map[string]string{}, machine: "x86_64"}
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	w.env["PATH"] = w.bin
	w.env["ABOX_OS_RELEASE"] = filepath.Join(root, "os-release")
	writeTestFile(t, w.env["ABOX_OS_RELEASE"], "ID=debian\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\n", 0o644)
	if err := os.MkdirAll(w.bin, 0o755); err != nil {
		t.Fatal(err)
	}

	// as dpkg-query -W answers a set: a line per known name, stderr and exit 1 for each unknown
	w.run.On("dpkg-query", "-W").Responds(func(c sys.Cmd) sys.Result {
		var res sys.Result
		for _, name := range c.Args[2:] {
			base, _, _ := strings.Cut(name, ":")
			installed, known := w.dpkg[base]
			switch {
			case installed && w.held[base]:
				res.Stdout = append(res.Stdout, base+"\thold ok installed\n"...)
			case installed:
				res.Stdout = append(res.Stdout, base+"\tinstall ok installed\n"...)
			case known:
				res.Stdout = append(res.Stdout, base+"\tdeinstall ok config-files\n"...)
			default:
				res.Stderr = append(res.Stderr, "dpkg-query: no packages found matching "+name+"\n"...)
				res.ExitCode = 1
			}
		}
		return res
	})
	w.run.On("apt-get", "update").Responds(func(sys.Cmd) sys.Result {
		if w.updateFails {
			return sys.Result{ExitCode: 100}
		}
		return sys.Result{}
	})
	w.run.On("apt-get", "install").Responds(func(c sys.Cmd) sys.Result {
		for _, name := range c.Args[3:] {
			if w.aptFails[name] {
				return sys.Result{ExitCode: 100}
			}
		}
		for _, name := range c.Args[3:] {
			w.dpkg[name] = true
			if name == "gh" {
				w.tool("gh")
			}
		}
		return sys.Result{}
	})
	w.run.On(sys.StubHTTPProgram, "GET").Responds(func(c sys.Cmd) sys.Result {
		content, ok := w.downloads[c.Args[1]]
		if !ok {
			return sys.Result{Stdout: []byte("404\nNot Found")}
		}
		return sys.Result{Stdout: []byte("200\n" + content)}
	})
	w.run.On("dpkg", "--print-architecture").Prints("amd64\n")
	w.run.On("gh", "--version").Prints("gh version 2.62.0 (2024-11-14)\nhttps://github.com/cli/cli/releases/tag/v2.62.0\n")
	w.run.On("uname", "-m").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(w.machine + "\n")} })
	w.run.OnCmd(func(c sys.Cmd) bool { return filepath.Base(c.Name) == "opencode" }).Responds(func(c sys.Cmd) sys.Result {
		says := w.staged
		if says == "" {
			data, _ := os.ReadFile(c.Name)
			_, says, _ = strings.Cut(string(data), "echo ")
			says = strings.TrimSpace(says)
		}
		return sys.Result{Stdout: []byte(says + "\n")}
	})

	w.tmp = t.TempDir()
	t.Setenv("TMPDIR", w.tmp)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(k string) string { return w.env[k] }, Out: &w.out, Err: &w.err,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }, HTTP: sys.StubViaRunner{}}
	inst := &sys.InstanceFile{FS: s.FS, Path: p.Instance}
	if err := inst.Init("tester", root+"/home/tester", "2026-01-02T03:04:05Z", func() (string, error) { return "0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6", nil }); err != nil {
		t.Fatal(err)
	}
	w.k = &Packages{Ctx: context.Background(), S: s, P: p, Box: apply.New(context.Background(), s, p, false), Inst: inst, Test: true}
	return w
}

func writeTestFile(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func (w *packagesWorld) tool(name string) { writeTestFile(w.t, filepath.Join(w.bin, name), "", 0o755) }

// records lists the packages, apt sources and files as "name=provenance", "source path=provenance", "file path".
func (w *packagesWorld) records() []string {
	w.t.Helper()
	data, err := os.ReadFile(w.p.Instance)
	if err != nil {
		w.t.Fatal(err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	list := func(key string) []any { l, _ := box.FieldOf(doc, key).([]any); return l }
	str := func(v any, key string) string { s, _ := box.FieldOf(v, key).(string); return s }
	for _, it := range list("packages") {
		out = append(out, str(it, "name")+"="+str(it, "provenance"))
	}
	for _, it := range list("apt_sources") {
		out = append(out, "source "+strings.TrimPrefix(str(it, "path"), w.root)+"="+str(it, "provenance"))
	}
	for _, it := range list("files") {
		out = append(out, "file "+strings.TrimPrefix(str(it, "path"), w.root))
	}
	return out
}

func (w *packagesWorld) wantRecords(want ...string) {
	w.t.Helper()
	if got := w.records(); !slices.Equal(got, want) {
		w.t.Errorf("records:\n got %q\nwant %q", got, want)
	}
}

func (w *packagesWorld) leftDownloads() []string {
	left, _ := filepath.Glob(filepath.Join(w.tmp, "abox-download-*"))
	return left
}

func (w *packagesWorld) calls(prefix string) []string {
	var out []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, prefix) {
			out = append(out, strings.ReplaceAll(c, w.root, "<ROOT>"))
		}
	}
	return out
}

func (w *packagesWorld) text() string {
	return strings.ReplaceAll(w.out.String()+"--\n"+w.err.String(), w.root, "<ROOT>")
}

func TestEnsureRecordsProvenanceAndInstallsOnlyWhatIsMissing(t *testing.T) {
	w := newPackagesWorld(t)
	w.dpkg["jq"], w.dpkg["rsync"], w.dpkg["git"] = true, true, true
	writeTestFile(t, w.p.Retained, `{"packages":[{"name":"git","provenance":"created"},{"name":"rsync","provenance":"pre-existing"}]}`, 0o644)
	ok, err := w.k.Ensure("jq", "rsync", "git", "fake-tool", "other")
	if !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	w.wantRecords("jq=pre-existing", "rsync=pre-existing", "git=created", "fake-tool=created", "other=created")
	if got := w.calls("apt-get"); !slices.Equal(got, []string{"apt-get update -qq", "apt-get install -y -qq fake-tool other"}) {
		t.Errorf("apt calls %q", got)
	}
	for _, c := range w.run.Recorded() {
		if c.Cmd.Name == "apt-get" && !slices.Contains(c.Cmd.Env, "DEBIAN_FRONTEND=noninteractive") {
			t.Errorf("apt-get without DEBIAN_FRONTEND=noninteractive: %s", c.Cmd.Describe())
		}
	}
	if w.text() != "   installed the packages fake-tool other\n--\n" {
		t.Errorf("output %q", w.text())
	}

	w = newPackagesWorld(t)
	w.dpkg["jq"] = true
	if ok, err := w.k.Ensure("jq"); !ok || err != nil || len(w.calls("apt-get")) != 0 || w.text() != "--\n" {
		t.Errorf("%v %v %q %q", ok, err, w.calls("apt-get"), w.text())
	}
	w.wantRecords("jq=pre-existing")

	for _, update := range []bool{true, false} {
		w = newPackagesWorld(t)
		w.updateFails = update
		w.aptFails["docker-ce"] = !update
		if ok, err := w.k.Ensure("docker-ce"); ok || err != nil {
			t.Errorf("update fails %v: %v %v", update, ok, err)
		}
		w.wantRecords()
	}
}

// One dpkg query for the whole set; an unknown name (stderr, exit 1) leaves the others' answers.
func TestEnsureAsksDpkgOnceForTheSet(t *testing.T) {
	w := newPackagesWorld(t)
	names := []string{"docker-ce", "docker-ce-cli", "containerd.io", "docker-buildx-plugin", "docker-compose-plugin",
		"docker-ce-rootless-extras", "uidmap", "slirp4netns"}
	for _, n := range names {
		w.dpkg[n] = true
	}
	if ok, err := w.k.Ensure(names...); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if got := w.calls("dpkg-query"); len(got) != 1 || got[0] != `dpkg-query -W -f=${Package}\t${Status}\n `+strings.Join(names, " ") {
		t.Errorf("dpkg-query calls %q", got)
	}
	if len(w.calls("apt-get")) != 0 {
		t.Errorf("apt ran for installed packages: %q", w.calls("apt-get"))
	}

	w = newPackagesWorld(t)
	w.dpkg["jq"], w.dpkg["gone"] = true, false
	got := w.k.InstalledSet("never-heard-of", "jq", "gone", "jq:amd64")
	if want := map[string]bool{"never-heard-of": false, "jq": true, "gone": false, "jq:amd64": true}; !maps.Equal(got, want) {
		t.Errorf("InstalledSet %v, want %v", got, want)
	}
	if got := w.k.InstalledSet(); len(got) != 0 || len(w.calls("dpkg-query")) != 1 {
		t.Errorf("an empty set asked dpkg: %v %q", got, w.calls("dpkg-query"))
	}
}

// A package that the admin holds is installed: apt is not asked, so abox never records it as its own.
func TestAHeldPackageIsInstalled(t *testing.T) {
	w := newPackagesWorld(t)
	w.dpkg["docker-ce"], w.held = true, map[string]bool{"docker-ce": true}
	if ok, err := w.k.Ensure("docker-ce"); !ok || err != nil || len(w.calls("apt-get")) != 0 {
		t.Fatalf("%v %v, apt %q", ok, err, w.calls("apt-get"))
	}
}

// A name ending in "-" (a removal to apt-get) is refused before apt runs.
func TestEnsureRefusesARemoval(t *testing.T) {
	w := newPackagesWorld(t)
	if ok, err := w.k.Ensure("jq", "openssh-server-"); ok || err == nil || !strings.Contains(err.Error(), `"openssh-server-"`) {
		t.Fatalf("%v %v", ok, err)
	}
	if got := w.calls("apt-get"); len(got) != 0 {
		t.Errorf("apt ran: %q", got)
	}
	w.wantRecords()
}

func TestBaseIsTheBaseToolSet(t *testing.T) {
	w := newPackagesWorld(t)
	if err := w.k.Base(); err != nil {
		t.Fatal(err)
	}
	if got := w.calls("apt-get install"); !slices.Equal(got, []string{"apt-get install -y -qq ca-certificates curl git rsync gnupg apt-transport-https libatomic1 nftables"}) {
		t.Errorf("%q", got)
	}
	w = newPackagesWorld(t)
	w.env["ABOX_APT_BASE"] = "  jq   curl "
	w.aptFails["curl"] = true
	if err := w.k.Base(); err == nil || err.Error() != "could not install the packages jq curl" {
		t.Errorf("%v", err)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func tarball(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, h := range entries {
		body := ""
		if h.Typeflag == tar.TypeReg {
			body = "#!/bin/sh\necho opencode v2.4.1\n"
			h.Size = int64(len(body))
		}
		if h.Mode == 0 {
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func integrity(data []byte) string {
	sum := sha512.Sum512(data)
	return base64.StdEncoding.EncodeToString(sum[:])
}

var goodLayout = []tar.Header{{Name: "package/", Typeflag: tar.TypeDir}, {Name: "package/bin/", Typeflag: tar.TypeDir},
	{Name: "package/bin/opencode", Typeflag: tar.TypeReg}, {Name: "package/package.json", Typeflag: tar.TypeReg}}

// The test build has no network: an npm pin is a shim that says its version.
func TestTheNpmTestModeShim(t *testing.T) {
	w := newPackagesWorld(t)
	to := filepath.Join(w.p.Tree, "opencode")
	files, err := w.k.Npm(NpmPin{Name: "@opencode/cli-linux-x64", Version: "2.4.1", Integrity: "sha512-x", To: to})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"bin/opencode", NpmMarker}) {
		t.Errorf("%q", files)
	}
	if got, _ := os.ReadFile(filepath.Join(to, "bin", "opencode")); string(got) != "#!/bin/sh\nprintf \"opencode v2.4.1\\n\"\n" {
		t.Errorf("%q", got)
	}
	if again, err := w.k.Npm(NpmPin{Name: "@opencode/cli-linux-x64", Version: "2.4.1", Integrity: "sha512-x", To: to}); err != nil ||
		!slices.Equal(again, files) {
		t.Errorf("again: %q %v", again, err)
	}
}
