// Package systest holds package sys's test doubles; no production package imports it.
package systest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/taseenb/abox/cli/internal/sys"
)

// FakeRunner is a Runner for tests: it records every call and answers from rules. A call no rule matches fails, loudly.
type FakeRunner struct {
	mu    sync.Mutex
	rules []*FakeRule
	calls []FakeCall
}

type FakeCall struct {
	Cmd   sys.Cmd
	Stdin FakeStdin // what was read from Cmd.Stdin
}

// FakeStdin is a fake call's stdin, often a secret: every print verb shows its length only (Text or == for bytes).
type FakeStdin string

func (s FakeStdin) Text() string { return string(s) }

func (s FakeStdin) String() string { return fmt.Sprintf("[stdin: %d bytes]", len(s)) }

func (s FakeStdin) GoString() string { return s.String() }

func (s FakeStdin) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }

type FakeRule struct {
	match   func(sys.Cmd) bool
	result  sys.Result
	respond func(sys.Cmd) sys.Result
	err     error
	once    bool
	block   bool
	used    bool
	signal  chan os.Signal
}

func (f *FakeRunner) On(name string, args ...string) *FakeRule {
	r := &FakeRule{signal: make(chan os.Signal, 4), match: func(c sys.Cmd) bool {
		if c.Name != name || len(c.Args) < len(args) {
			return false
		}
		for i, a := range args {
			if c.Args[i] != a {
				return false
			}
		}
		return true
	}}
	f.mu.Lock()
	f.rules = append(f.rules, r)
	f.mu.Unlock()
	return r
}

func (f *FakeRunner) OnCmd(match func(sys.Cmd) bool) *FakeRule {
	r := &FakeRule{signal: make(chan os.Signal, 4), match: match}
	f.mu.Lock()
	f.rules = append(f.rules, r)
	f.mu.Unlock()
	return r
}

// OnFirst: a rule matched before every rule already set (a test's own answer over a world's default one).
func (f *FakeRunner) OnFirst(match func(sys.Cmd) bool) *FakeRule {
	r := &FakeRule{signal: make(chan os.Signal, 4), match: match}
	f.mu.Lock()
	f.rules = append([]*FakeRule{r}, f.rules...)
	f.mu.Unlock()
	return r
}

func (r *FakeRule) Prints(stdout string) *FakeRule { r.result.Stdout = []byte(stdout); return r }

func (r *FakeRule) Complains(stderr string) *FakeRule { r.result.Stderr = []byte(stderr); return r }

func (r *FakeRule) Exits(code int) *FakeRule { r.result.ExitCode = code; return r }

func (r *FakeRule) Fails(err error) *FakeRule { r.err = err; return r }

func (r *FakeRule) Killed(signal string) *FakeRule {
	r.result.ExitCode = -1
	r.result.Signal = signal
	return r
}

func (r *FakeRule) Responds(fn func(sys.Cmd) sys.Result) *FakeRule { r.respond = fn; return r }

func (r *FakeRule) answerFor(c sys.Cmd) sys.Result {
	if r.respond != nil {
		return r.respond(c)
	}
	return r.result
}

func (r *FakeRule) Once() *FakeRule { r.once = true; return r }

func (r *FakeRule) Blocks() *FakeRule { r.block = true; return r }

// answer records c and finds its rule; c's stdin, read for the record, is given again to a rule that Responds.
func (f *FakeRunner) answer(c *sys.Cmd) (*FakeRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := FakeCall{Cmd: *c}
	if c.Stdin != nil {
		b, _ := io.ReadAll(c.Stdin)
		call.Stdin = FakeStdin(b)
		c.Stdin = bytes.NewReader(b)
	}
	f.calls = append(f.calls, call)
	for _, r := range f.rules {
		if r.match(*c) && !(r.once && r.used) {
			r.used = true
			return r, nil
		}
	}
	return nil, fmt.Errorf("fake runner: no rule for: %s", c.Describe())
}

func (f *FakeRunner) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	r, err := f.answer(&c)
	if err != nil {
		return sys.Result{}, err
	}
	if r.err != nil {
		return sys.Result{}, r.err
	}
	return deliver(c, r.answerFor(c))
}

func (f *FakeRunner) Start(ctx context.Context, c sys.Cmd) (sys.Process, error) {
	r, err := f.answer(&c)
	if err != nil {
		return nil, err
	}
	if r.err != nil {
		return nil, r.err
	}
	return &fakeProcess{rule: r, cmd: c, ctx: ctx}, nil
}

// A Quiet command's output goes nowhere, as the real runner sends it to the null device.
func deliver(c sys.Cmd, res sys.Result) (sys.Result, error) {
	out := res
	if c.Quiet {
		out.Stdout, out.Stderr = nil, nil
		return out, nil
	}
	if c.Stdout != nil {
		if _, err := c.Stdout.Write(res.Stdout); err != nil {
			return sys.Result{}, err
		}
		out.Stdout = nil
	}
	if c.Stderr != nil {
		if _, err := c.Stderr.Write(res.Stderr); err != nil {
			return sys.Result{}, err
		}
		out.Stderr = nil
	}
	return out, nil
}

func (f *FakeRunner) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	lines := make([]string, len(f.calls))
	for i, c := range f.calls {
		lines[i] = c.Cmd.Describe()
	}
	return lines
}

func (f *FakeRunner) Recorded() []FakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeCall(nil), f.calls...)
}

func (f *FakeRunner) Called(text string) bool {
	for _, line := range f.Calls() {
		if strings.Contains(line, text) {
			return true
		}
	}
	return false
}

type fakeProcess struct {
	rule *FakeRule
	cmd  sys.Cmd
	ctx  context.Context
}

func (p *fakeProcess) Pid() int { return 4242 }

func (p *fakeProcess) Signal(sig os.Signal) error {
	select {
	case p.rule.signal <- sig:
	default:
	}
	return nil
}

func (p *fakeProcess) Wait() (sys.Result, error) {
	if p.rule.block {
		select {
		case sig := <-p.rule.signal:
			return sys.Result{ExitCode: -1, Signal: sig.String()}, nil
		case <-p.ctx.Done():
			return sys.Result{ExitCode: -1}, p.ctx.Err()
		}
	}
	return deliver(p.cmd, p.rule.answerFor(p.cmd))
}

// CatalogServes runs harness id's catalog export for real (cached) against the test stub at bin.
func (f *FakeRunner) CatalogServes(bin, id string) {
	f.OnCmd(func(c sys.Cmd) bool {
		return len(c.Args) >= 4 && c.Args[1] == "export" && c.Args[2] != "render" && c.Args[2] != "smoke" && strings.HasSuffix(c.Args[3], "/"+id+"/main.ts")
	}).Responds(func(c sys.Cmd) sys.Result {
		// a world's tree without the runner or the extension's code: the repository's
		_, here, _, _ := runtime.Caller(0)
		repo := filepath.Join(filepath.Dir(here), "..", "..", "..", "..")
		if _, err := (sys.OSFS{}).Stat(c.Args[0]); err != nil {
			c.Args[0] = filepath.Join(repo, "runner", "src", "extmain.ts")
		}
		if _, err := (sys.OSFS{}).Stat(c.Args[3]); err != nil {
			c.Args[3] = filepath.Join(repo, "extensions", id, "main.ts")
			c.Dir = filepath.Dir(c.Args[3])
		}
		return renderCached(sys.OSRunner{}, c)
	})
	_ = bin
}

// ShowStates answers `systemctl show -p ActiveState -p UnitFileState UNIT...` as systemd does.
func ShowStates(c sys.Cmd, state func(unit string) (active, enabled string)) sys.Result {
	var blocks []string
	for _, unit := range c.Args[5:] {
		active, enabled := state(unit)
		blocks = append(blocks, "ActiveState="+active+"\nUnitFileState="+enabled+"\n")
	}
	return sys.Result{Stdout: []byte(strings.Join(blocks, "\n"))}
}

// RealRender runs a harness's render and smoke exports for real (cached; pure in the tests).
func (f *FakeRunner) RealRender() {
	f.OnCmd(isRender).Responds(func(c sys.Cmd) sys.Result { return renderCached(sys.OSRunner{}, c) })
}

// RealExports runs the export-names question for real (the repository's extmain.ts when the world has none).
func (f *FakeRunner) RealExports() {
	f.OnCmd(func(c sys.Cmd) bool { return len(c.Args) >= 4 && c.Args[1] == "exports" }).
		Responds(func(c sys.Cmd) sys.Result {
			if _, err := (sys.OSFS{}).Stat(c.Args[0]); err != nil {
				_, here, _, _ := runtime.Caller(0)
				c.Args = append([]string{filepath.Join(filepath.Dir(here), "..", "..", "..", "..", "runner", "src", "extmain.ts")}, c.Args[1:]...)
			}
			return renderCached(sys.OSRunner{}, c)
		})
}

// RenderCache is runner with each render export's answer kept (renderCached): a test world's real runner.
type RenderCache struct{ sys.Runner }

func (r RenderCache) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	if !isRender(c) {
		return r.Runner.Run(ctx, c)
	}
	return renderCached(r.Runner, c), nil
}

// isRender: a render, smoke or export-names question (all pure in the tests).
func isRender(c sys.Cmd) bool {
	return len(c.Args) >= 4 && (c.Args[1] == "export" && (c.Args[2] == "render" || c.Args[2] == "smoke") || c.Args[1] == "exports")
}

// renderCached: run once per request for the binary's life, the world's root out of the key.
func renderCached(runner sys.Runner, c sys.Cmd) sys.Result {
	var req []byte
	if c.Stdin != nil {
		req, _ = io.ReadAll(c.Stdin)
		c.Stdin = bytes.NewReader(req)
	}
	var paths struct {
		Tree      string `json:"tree"`
		ConfigDir string `json:"config_dir"`
		Paths     struct {
			ConfigDir string `json:"config_dir"`
		} `json:"paths"`
	}
	_ = json.Unmarshal(req, &paths)
	if paths.ConfigDir == "" {
		paths.ConfigDir = paths.Paths.ConfigDir
	}
	root, _, ok := strings.Cut(paths.ConfigDir, "/etc/")
	ok = ok && root != ""
	// the export names: the entry's alone (its folder is in the key), whatever the world
	names := c.Args[1] == "exports"
	// what the export reads besides the request: the tree's config/ folder's files and the extension's own
	tree := sha256.New()
	files := sys.OSFS{}
	for _, dir := range []string{filepath.Join(paths.Tree, "config"), filepath.Dir(c.Args[3])} {
		_ = files.Walk(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, _ := files.ReadFile(p)
				fmt.Fprintf(tree, "%s\x00%d\x00%s", p, len(data), data)
			}
			return nil
		})
	}
	key := strings.Join(append([]string{c.Name}, c.Args...), "\x00") + "\x00" + string(req) + "\x00" + hex.EncodeToString(tree.Sum(nil))
	if ok {
		key = strings.ReplaceAll(key, root, "\x00ROOT")
	}
	if out, hit := renders.Load(key); hit && (ok || names) {
		return sys.Result{Stdout: bytes.ReplaceAll(out.([]byte), []byte("\x00ROOT"), []byte(root))}
	}
	c.Stdout, c.Stderr = nil, nil // captured, to keep (the caller's writer gets the result's)
	res, err := runner.Run(context.Background(), c)
	if err != nil {
		return sys.Result{ExitCode: 1, Stderr: []byte(err.Error())}
	}
	if res.OK() && names {
		renders.Store(key, res.Stdout)
	} else if res.OK() && ok {
		renders.Store(key, bytes.ReplaceAll(res.Stdout, []byte(root), []byte("\x00ROOT")))
	}
	return res
}

// renders: renderCached's answers, by request.
var renders sync.Map
