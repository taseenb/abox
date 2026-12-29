// Package clitest runs a registry as main does, with no terminal, no privileges and a fixed clock.
package clitest

import (
	"bytes"
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/golden"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

var Now = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

var update = flag.Bool("update", false, "rewrite the golden files of this package with what the tests produced")

// Buffer is a bytes.Buffer a test may read while a command still writes to it.
type Buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func (b *Buffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.b.Bytes()...)
}

func (b *Buffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Len()
}

func (b *Buffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b.Reset()
}

type Harness struct {
	Env    *cli.Env
	Out    Buffer
	Err    Buffer
	Runner *systest.FakeRunner
	Prompt *systest.FakePrompter
	Net    *systest.FakeNet
	Exec   *systest.FakeExecer
}

// NoBoxRoot: a missing ABOX_ROOT, so the test machine is never taken for the box under test.
var NoBoxRoot = filepath.Join(os.TempDir(), "abox-clitest-no-box-here")

func New(vars map[string]string) *Harness {
	if _, named := vars["ABOX_ROOT"]; !named {
		withRoot := map[string]string{"ABOX_ROOT": NoBoxRoot}
		for k, v := range vars {
			withRoot[k] = v
		}
		vars = withRoot
	}
	h := &Harness{Runner: &systest.FakeRunner{}, Prompt: &systest.FakePrompter{}, Net: &systest.FakeNet{}, Exec: &systest.FakeExecer{}}
	// the harness's render (pure: a request in, files out) runs for real
	h.Runner.RealRender()
	h.Env = &cli.Env{
		Session: sys.Session{
			In:     strings.NewReader(""),
			Out:    &h.Out,
			Err:    &h.Err,
			Getenv: func(key string) string { return vars[key] },
			Now:    func() time.Time { return Now },
			FS:     sys.OSFS{NoSync: true},
			Runner: h.Runner,
			Prompt: h.Prompt,
			Net:    h.Net,
			HTTP:   sys.StubViaRunner{},
			Exec:   h.Exec,
		},
		IsRoot: func() bool { return false },
	}
	if !testhooks.On && vars["ABOX_ROOT"] == NoBoxRoot {
		// the release build reads the box's fixed paths whatever ABOX_ROOT says: on a box, the host would be taken for
		// the box under test, so the harness's machine is no box, as NoBoxRoot promises
		h.Env.BoxHere = func() bool { return false }
	}
	return h
}

func MakeBox(t testing.TB, root string) string {
	t.Helper()
	path := filepath.Join(root, "etc", "abox", "instance.json")
	if _, err := os.Stat(path); err == nil {
		return root
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema":"abox/instance@1","schema_version":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func (h *Harness) Run(reg *cli.Registry, args ...string) int {
	return h.RunContext(context.Background(), reg, args...)
}

// RunContext is Run with a cancellable context. It panics when the environment names no ABOX_ROOT (the verb would read
// this machine's /etc/abox); a test's Env.Getenv chains to the one it replaces.
func (h *Harness) RunContext(ctx context.Context, reg *cli.Registry, args ...string) int {
	if h.Env.Getenv("ABOX_ROOT") == "" {
		panic("clitest: the environment names no ABOX_ROOT, so the verb would act on this machine's own box: chain the Getenv you set to the harness's")
	}
	return cli.Run(ctx, reg, args, h.Env)
}

func Updating() bool { return *update }

// Seen notes a golden file (or a whole golden folder's files) as read: with ABOX_GOLDEN_SEEN set its path is appended
// there, and tests/stale-artifacts.test.sh fails on a golden no test read.
func Seen(t testing.TB, path string) {
	t.Helper()
	list := os.Getenv("ABOX_GOLDEN_SEEN")
	if list == "" {
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	f, err := os.OpenFile(list, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(abs + "\n"); err != nil {
		t.Fatal(err)
	}
}

// ReadGolden is os.ReadFile of a golden file, which it notes as Seen when it reads it.
func ReadGolden(t testing.TB, path string) ([]byte, error) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err == nil {
		Seen(t, path)
	}
	return data, err
}

func Golden(t testing.TB, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	defer Seen(t, path)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from its golden file (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// Replayed is one part of a case that a replay recorded, whole: folder is the group's (cli/testdata/golden/FOLDER), name
// its case (doctor/healthy), part one of its parts (stdout, calls, config.json).
func Replayed(t testing.TB, folder, name, part string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(BoxGoldenDir(t)), folder)
	text, err := golden.Read(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	Seen(t, filepath.Join(dir, filepath.FromSlash(name)+".txt"))
	body, ok := golden.Part(text, part)
	if !ok {
		t.Fatalf("%s/%s: no part %s", folder, name, part)
	}
	return body
}

// BoxCase is one frozen recorded run: paths <ROOT>, host <HOST>, login token <TOKEN>, UTC time <TIME>.
type BoxCase struct {
	Args     string
	Exit     int
	Stdout   string
	Stderr   string
	Sections map[string]string
	FileMode string
}

func BoxGoldenDir(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		candidate := filepath.Join(dir, "testdata", "golden", "box")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("cannot find cli/testdata/golden/box above the test's directory")
	return ""
}

var extraSection = regexp.MustCompile(`(?m)^--- (file [0-7]+)\n`)

func LoadBoxCase(t testing.TB, name string) BoxCase {
	t.Helper()
	path := filepath.Join(BoxGoldenDir(t), filepath.FromSlash(name)+".txt")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	Seen(t, path)
	var c BoxCase
	text := string(data)
	head, rest, ok := strings.Cut(text, "--- stdout\n")
	if !ok {
		t.Fatalf("%s: no stdout section", name)
	}
	out, errOut, ok := strings.Cut(rest, "--- stderr\n")
	if !ok {
		t.Fatalf("%s: no stderr section", name)
	}
	c.Stdout, c.Stderr = out, errOut
	c.Sections = map[string]string{}
	if loc := extraSection.FindStringIndex(errOut); loc != nil {
		c.Stderr = errOut[:loc[0]]
		for _, part := range extraSection.FindAllStringSubmatchIndex(errOut, -1) {
			name := errOut[part[2]:part[3]]
			end := len(errOut)
			if next := extraSection.FindStringIndex(errOut[part[1]:]); next != nil {
				end = part[1] + next[0]
			}
			if mode, ok := strings.CutPrefix(name, "file "); ok {
				name, c.FileMode = "file", mode
			}
			c.Sections[name] = errOut[part[1]:end]
		}
	}
	for _, line := range strings.Split(head, "\n") {
		switch {
		case strings.HasPrefix(line, "# args: "):
			c.Args = strings.TrimPrefix(line, "# args: ")
		case strings.HasPrefix(line, "# exit: "):
			if _, err := fmt.Sscanf(strings.TrimPrefix(line, "# exit: "), "%d", &c.Exit); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	return c
}

// CheckBoxCase holds a run to its recording: the exit code, both outputs and, when one is recorded, the file. With
// ABOX_GOLDEN_UPDATE=1 or -update it writes them.
func CheckBoxCase(t testing.TB, name string, got BoxCase) {
	t.Helper()
	want := LoadBoxCase(t, name)
	_, file := want.Sections["file"]
	if Updating() || os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		text := fmt.Sprintf("# args: %s\n# exit: %d\n--- stdout\n%s--- stderr\n%s", want.Args, got.Exit, got.Stdout, got.Stderr)
		if file {
			text += "--- file " + got.FileMode + "\n" + got.Sections["file"]
		}
		if err := os.WriteFile(filepath.Join(BoxGoldenDir(t), filepath.FromSlash(name)+".txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got.Exit != want.Exit || got.Stdout != want.Stdout || got.Stderr != want.Stderr {
		t.Errorf("%s: exit %d (recorded %d)\nstdout:\n%s\nrecorded:\n%s\nstderr:\n%s\nrecorded:\n%s",
			name, got.Exit, want.Exit, got.Stdout, want.Stdout, got.Stderr, want.Stderr)
	}
	if file && (got.FileMode != want.FileMode || got.Sections["file"] != want.Sections["file"]) {
		t.Errorf("%s: the file is %s:\n%s\nrecorded %s:\n%s", name, got.FileMode, got.Sections["file"], want.FileMode, want.Sections["file"])
	}
}

// WriteSockets writes the sockets ss's output names as the kernel's tables under root (/proc/net/tcp, tcp6).
func WriteSockets(t testing.TB, root, ss string) {
	t.Helper()
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	tables := map[string]*strings.Builder{"tcp": {}, "tcp6": {}}
	for _, tb := range tables {
		tb.WriteString(head)
	}
	for _, line := range strings.Split(ss, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != "LISTEN" {
			continue
		}
		local := f[3]
		if strings.HasPrefix(local, "*:") {
			local = "[::]" + local[1:]
		}
		ap, err := netip.ParseAddrPort(local)
		if err != nil {
			t.Fatalf("WriteSockets: %q: %v", local, err)
		}
		raw := ap.Addr().AsSlice()
		var hexAddr strings.Builder
		for i := 0; i < len(raw); i += 4 {
			fmt.Fprintf(&hexAddr, "%08X", binary.NativeEndian.Uint32(raw[i:i+4]))
		}
		table := tables["tcp"]
		if ap.Addr().Is6() {
			table = tables["tcp6"]
		}
		fmt.Fprintf(table, "   0: %s:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0 100 0 0 10 0\n",
			hexAddr.String(), ap.Port())
	}
	dir := filepath.Join(root, "proc", "net")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, tb := range tables {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(tb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
