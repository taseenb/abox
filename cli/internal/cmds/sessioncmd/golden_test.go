package sessioncmd

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The person's sessions' goldens: every command a session runs through the real verb and the real openers (the server's
// and the TUI's argv, each unit's environment sorted, each process's environment), the server's stats request, the
// files the opener writes and what the verb prints. ABOX_GOLDEN_UPDATE=1 rewrites them; they do not move when the
// per-harness code moves behind the contract.

// goldenDir: this package's session goldens.
const goldenDir = "testdata/golden"

// placeholders: what the goldens hold instead of a temporary path, a random unit suffix, a password or a time.
const (
	phRoot     = "<ROOT>"
	phSuffix   = "<SUFFIX>"
	phPassword = "<PASSWORD>"
)

var unitSuffix = regexp.MustCompile(`(abox-dev-session-[a-z-]+)-[0-9a-f]{8}\.service`)

func goldenSession(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(goldenDir, name)
	defer clitest.Seen(t, path) // tests/stale-artifacts.test.sh
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	if string(want) != got {
		t.Errorf("%s moved: a person's session changed (U5: a golden that moves is a bug, never a re-recording):\n--- got\n%s--- want\n%s", name, got, want)
	}
}

// goldenWorld: a box with a repository alone (acme/docs) and a project (shop: acme/web, acme/api), the person's
// account with its uid, and the real prepare's folder names (work/OWNER__REPO, work/project.NAME) without its git.
type goldenWorld struct {
	*boxWorld
	requests []string // the server's stats requests, the password replaced
	dials    []string // the port check's addresses
	owners   []string // the port owner's questions
	warnings []string
}

func newGoldenWorld(t *testing.T, harness string) *goldenWorld {
	w := &goldenWorld{boxWorld: newBoxWorld(t)}
	w.f.Active = harness
	// the release's own manifests: each harness's name, its alias (the verb) and what its session is read from
	cat, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "..", "extensions"), ext.OriginAbox)
	if len(problems) > 0 || cat[harness] == nil {
		t.Fatalf("the release's catalog: %q", problems)
	}
	w.f.Cat = cat
	w.f.Dev.UID = "1003"
	w.f.Config = &box.Config{Repos: []box.Repo{{Slug: "acme/web", Base: "main"}, {Slug: "acme/api", Base: "main"},
		{Slug: "acme/docs", Base: "main"}}, Projects: []box.Project{{Name: "shop", Repos: []string{"acme/web", "acme/api"}}}}
	w.f.Environ = []string{"HOME=" + w.f.Dev.Home, "USER=abox-dev", "PATH=/usr/bin:/bin", "ABOX_EXAMPLE=on"}
	w.f.AgentsHome, w.f.AdminHome = "/home/abox-agent", "/home/abox"
	cfg, dev := w.f.Config, w.f.Dev
	prepare = func(_ context.Context, _ *cli.Env, _ box.Paths, unit, verb string) (Prepared, error) {
		u, ok := cfg.SessionUnitOf(unit)
		if !ok {
			return Prepared{}, fmt.Errorf("no unit %s", unit)
		}
		folder := filepath.Join(dev.Work(), u.Folder)
		start := folder
		if u.Start != "" {
			start = filepath.Join(folder, u.Start)
		}
		w.prepared, w.verbs = append(w.prepared, u.Name), append(w.verbs, verb)
		return Prepared{Folder: folder, Start: start, Unit: u.Name}, nil
	}
	if err := os.MkdirAll(dev.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	return w
}

// realServer: the real server's start (session.EnsureServer) with the port check faked: something listens,
// held by the person's uid. The stats request is answered by a recording transport.
func (w *goldenWorld) realServer(t *testing.T, cost string) {
	ensureServer = func(ctx context.Context, d session.Deps, s session.ServerSpec) (session.Server, error) {
		d.Dial = func(_ context.Context, addr string) error { w.dials = append(w.dials, addr); return nil }
		d.Owners = func(a netip.AddrPort) ([]uint32, error) {
			w.owners = append(w.owners, a.String())
			return []uint32{1003}, nil
		}
		d.Sleep = func(time.Duration) {}
		d.Warn = func(format string, a ...any) { w.warnings = append(w.warnings, fmt.Sprintf(format, a...)) }
		return session.EnsureServer(ctx, d, s)
	}
	saved := statsClient
	t.Cleanup(func() { statsClient = saved })
	statsClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		user, pass, _ := r.BasicAuth()
		pw, _ := os.ReadFile(box.DevPasswordFile(w.p, OpenCode))
		if pass == "" || pass != strings.TrimSpace(string(pw)) {
			t.Errorf("the stats request's password is not the server's")
		}
		q := r.URL.Query()
		from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
		if from != clitest.Now.UnixMilli() || to != from+1 {
			t.Errorf("the stats range: %d to %d", from, to)
		}
		q.Set("from", "<FROM: the TUI's start in ms>")
		q.Set("to", "<TO: its end in ms, plus 1>")
		w.requests = append(w.requests, fmt.Sprintf("%s %s://%s%s?%s (basic auth %s:%s)", r.Method, r.URL.Scheme,
			r.URL.Host, r.URL.Path, q.Encode(), user, phPassword))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(cost)), Header: http.Header{}}, nil
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// deployed: the box's deployed configuration (its default model's provider has a sealed key: the server loads it).
func (w *goldenWorld) deployed(t *testing.T) {
	if err := os.MkdirAll(filepath.Dir(w.p.ConfigDeployed), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"schema_version": 4, "repos": [{"slug": "acme/docs", "base": "main"}], "extensions": {"` + w.f.Active +
		`": {"models": {"default": "anthropic/model-a"}}}}` + "\n"
	if err := os.WriteFile(w.p.ConfigDeployed, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// transcript: the verb's commands, the server's stats requests and port checks, the files under watch, what it printed.
func (w *goldenWorld) transcript(t *testing.T, err error, watch ...string) string {
	t.Helper()
	root := w.p.Root
	var b strings.Builder
	fmt.Fprintf(&b, "# the verb's result: %v\n", err)
	for i, c := range w.h.Runner.Recorded() {
		fmt.Fprintf(&b, "\n## command %d\n%s", i+1, commandText(c.Cmd))
	}
	section(&b, "the port check (dial)", w.dials)
	section(&b, "the port check (owners)", w.owners)
	section(&b, "the server's stats requests", w.requests)
	section(&b, "the server's warnings", w.warnings)
	var files []string
	for _, top := range watch {
		_ = filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			line := fmt.Sprintf("%s %s", info.Mode(), path)
			if info.Mode().IsRegular() {
				data, _ := os.ReadFile(path)
				line += " " + fileText(path, data, w.p)
			}
			files = append(files, line)
			return nil
		})
	}
	section(&b, "the files", files)
	section(&b, "printed", strings.Split(strings.TrimRight(w.h.Out.String(), "\n"), "\n"))
	out := strings.ReplaceAll(b.String(), root, phRoot)
	out = unitSuffix.ReplaceAllString(out, "${1}-"+phSuffix+".service")
	if strings.Contains(out, testPassword) {
		t.Fatal("the password is in the golden")
	}
	if pw, _ := os.ReadFile(box.DevPasswordFile(w.p, OpenCode)); len(strings.TrimSpace(string(pw))) > 0 &&
		strings.Contains(out, strings.TrimSpace(string(pw))) {
		t.Fatal("the server's password is in the golden")
	}
	return out
}

// fileText: a file's content, the server's password replaced (its length kept).
func fileText(path string, data []byte, p box.Paths) string {
	if path == box.DevPasswordFile(p, OpenCode) {
		return fmt.Sprintf("%s (%d bytes, hex %v)", phPassword, len(data), isHex(data))
	}
	return strconv.Quote(string(data))
}

func isHex(b []byte) bool {
	for _, c := range b {
		if !strings.ContainsRune("0123456789abcdef", rune(c)) {
			return false
		}
	}
	return len(b) > 0
}

func section(b *strings.Builder, title string, lines []string) {
	fmt.Fprintf(b, "\n## %s\n", title)
	if len(lines) == 0 || (len(lines) == 1 && lines[0] == "") {
		b.WriteString("  (none)\n")
		return
	}
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
}

// commandText: the command's argv in order (a -p or -E with its value on one line), the unit's environment (its -E)
// sorted, and the process's own environment sorted.
func commandText(c sys.Cmd) string {
	var b strings.Builder
	b.WriteString(c.Name + "\n")
	var unitEnv []string
	for i := 0; i < len(c.Args); i++ {
		a := c.Args[i]
		if (a == "-p" || a == "-E") && i+1 < len(c.Args) {
			b.WriteString("  " + a + " " + c.Args[i+1] + "\n")
			if a == "-E" {
				unitEnv = append(unitEnv, c.Args[i+1])
			}
			i++
			continue
		}
		b.WriteString("  " + a + "\n")
	}
	sort.Strings(unitEnv)
	b.WriteString("unit environment (sorted):\n")
	for _, kv := range unitEnv {
		b.WriteString("  " + kv + "\n")
	}
	env := append([]string(nil), c.Env...)
	sort.Strings(env)
	b.WriteString("process environment (sorted):\n")
	for _, kv := range env {
		b.WriteString("  " + kv + "\n")
	}
	return b.String()
}

func open1(t *testing.T, w *goldenWorld, unit, harness string, args ...string) error {
	t.Helper()
	return Run(context.Background(), w.h.Env, OpenRequest{Unit: unit, Harness: harness, Args: args})
}

// OpenCode on a repository alone: the server started (its unit, the sealed key it loads, its environment, the
// password's folder), its port checked as the person's, the TUI attached to it in work/OWNER__REPO, the cost read
// from the server's stats for the session's time.
func TestGoldenOpenCodeOnARepositoryStartsTheServerThenAttachesTheTUI(t *testing.T) {
	w := newGoldenWorld(t, OpenCode)
	w.deployed(t)
	w.sealAnthropic(t)
	w.realServer(t, `{"data":{"cost":0.4213,"sessions":1}}`)
	w.h.Runner.On("systemctl", "show").Prints("ActiveState=inactive\nActiveEnterTimestamp=\n")
	w.h.Runner.On("systemd-run").Exits(0)
	err := open1(t, w, "acme/docs", OpenCode, "-c")
	goldenSession(t, "opencode-repository-server-started.golden",
		w.transcript(t, err, box.DevPasswordDir(w.p, OpenCode)))
}

// Every harness's unit, the server's and the TUI's, gets ABOX_TREE once: the opener's environment is its one source.
func TestEveryUnitGetsTheTreeOnce(t *testing.T) {
	w := newGoldenWorld(t, OpenCode)
	w.deployed(t)
	w.realServer(t, `{"data":{"cost":0}}`)
	w.h.Runner.On("systemctl", "show").Prints("ActiveState=inactive\nActiveEnterTimestamp=\n")
	w.h.Runner.On("systemd-run").Exits(0)
	if err := open1(t, w, "acme/docs", OpenCode); err != nil {
		t.Fatal(err)
	}
	units, timers := 0, 0
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name != "systemd-run" {
			continue
		}
		if c.Cmd.Args[0] == "--unit="+session.IdleTimer(OpenCode) {
			timers++ // root's idle timer: no harness runs in it
			continue
		}
		units++
		n := 0
		for _, a := range c.Cmd.Args {
			if strings.HasPrefix(a, "ABOX_TREE=") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: ABOX_TREE %d times, want once", c.Cmd.Args[0], n)
		}
	}
	if units != 2 || timers != 1 {
		t.Fatalf("%d systemd-run units and %d timers, want the server's and the TUI's, and the idle timer", units, timers)
	}
}

// OpenCode on a project: the server already running with a changed input while another session is attached to it is
// kept (server_attached.go) with a warning, the TUI attached to it in work/project.NAME, the cost from its stats.
func TestGoldenOpenCodeOnAProjectAttachesToTheRunningServer(t *testing.T) {
	w := newGoldenWorld(t, OpenCode)
	w.realServer(t, `{"data":{"cost":1.5}}`)
	pw := box.DevPasswordFile(w.p, OpenCode)
	if err := os.MkdirAll(filepath.Dir(pw), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pw, []byte(strings.Repeat("ab", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(w.p.Etc, OpenCode, box.DevSessionConfigDir, "opencode.jsonc")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Hour).Unix() // before the config's modification
	w.h.Runner.On("systemctl", "show").Prints("ActiveState=active\nActiveEnterTimestamp=@" + strconv.FormatInt(started, 10) + "\n")
	w.h.Runner.On("systemctl", "list-units").Prints("abox-dev-session-opencode-0a1b2c3d.service loaded active running x\n")
	w.h.Runner.On("systemd-run").Exits(0)
	err := open1(t, w, "shop", OpenCode)
	out := strings.ReplaceAll(w.transcript(t, err, box.DevPasswordDir(w.p, OpenCode)), strconv.FormatInt(started, 10), "<STARTED>")
	goldenSession(t, "opencode-project-server-attached.golden", out)
}

// Claude Code on a repository alone with the box's sealed key: the policy folder bound read-only onto Claude Code's
// managed folder, the key loaded as a credential, the TUI in work/OWNER__REPO; the cost the session saved in the
// person's ~/.claude.json for the folder.
func TestGoldenClaudeCodeOnARepositoryWithTheSealedKey(t *testing.T) {
	w := newGoldenWorld(t, ClaudeCode)
	w.sealAnthropic(t)
	state := filepath.Join(w.f.Dev.Home, ".claude.json")
	folder := filepath.Join(w.f.Dev.Work(), "acme__docs")
	w.h.Runner.On("systemd-run").Responds(func(sys.Cmd) sys.Result {
		if err := os.WriteFile(state, []byte(project(folder, `{"lastCost":2.5}`)), 0o600); err != nil {
			t.Error(err)
		}
		return sys.Result{}
	})
	err := open1(t, w, "acme/docs", ClaudeCode, "-c")
	goldenSession(t, "claude-code-repository-sealed-key.golden", w.transcript(t, err, state))
}

// Claude Code on a project's member, signed in (no sealed key): no credential, the TUI in the member's folder under
// work/project.NAME; a folder's entry the session left as it was is covered by the subscription.
func TestGoldenClaudeCodeOnAProjectSignedIn(t *testing.T) {
	w := newGoldenWorld(t, ClaudeCode)
	w.h.Runner.On("systemd-run").Exits(0)
	err := open1(t, w, "acme/web", ClaudeCode)
	goldenSession(t, "claude-code-project-signed-in.golden", w.transcript(t, err))
}
