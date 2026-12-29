// Package hostcall is the one way the core calls extension code outside ops and services: an export of the extension's
// entry, run from the release tree, request on stdin, result on stdout. Answers are kept by the call's input digest
// (folder digest, export, request, caller's key) in process and, with CacheKey, in
// ${TMPDIR:-/tmp}/abox-hostcall.<CacheKey>, so repeated status or apply --plan do not restart Node; an error is never
// kept.
package hostcall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// Call: one question to an export. Key holds what the answer depends on beyond the folder and request; Env is added to
// the empty environment and is not digested (put what matters in the request or Key).
type Call struct {
	Ext, Export string
	Request     []byte
	Key         string
	Env         []string
	Timeout     time.Duration
	// Network: the call reaches the network (the catalog's online model list only); otherwise its own loopback alone
	Network bool
	// Kind: "export" when empty; KindExports asks the entry's function export names
	Kind string
	// Keep: a yes answer is kept across commands for root (ExportsDir): only for answers holding no secret and
	// depending only on the digest
	Keep func(json.RawMessage) bool
}

// Executor runs a call's command. Direct runs it as the caller; Sandboxed (the default) wraps it in a transient unit
// when root.
type Executor interface {
	Exec(ctx context.Context, c Call, cmd sys.Cmd) (sys.Result, error)
}

// Direct: the call run as the caller, by Runner.
type Direct struct{ Runner sys.Runner }

func (d Direct) Exec(ctx context.Context, _ Call, cmd sys.Cmd) (sys.Result, error) {
	return d.Runner.Run(ctx, cmd)
}

// KindExports: the call answering the entry's function export names, sorted.
const KindExports = "exports"

// ErrNoAnswer: the export answered no result (null, or no JSON).
var ErrNoAnswer = errors.New("the export answered no result")

const defaultTimeout = 30 * time.Second

// AnswerMax: the most an answer may hold; a longer one is refused, not read whole.
const AnswerMax = 16 << 20

// capped keeps up to max bytes, noting the rest dropped.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); len(p) > room {
		c.over = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

// StderrKeep: how much of stderr's end a call keeps; StderrLine: the most of the failure line it names.
const (
	StderrKeep = 4 << 10
	StderrLine = 1 << 10
)

type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

var errorLine = regexp.MustCompile(`^[A-Za-z]*Error( \[[A-Z_]+\])?: `)

// last: the failure line: the last error line kept, else the last non-empty one; trimmed, cut at StderrLine.
func (t *tail) last() string {
	lines := strings.Split(string(t.buf), "\n")
	pick := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if errorLine.MatchString(line) {
			pick = line
			break
		}
		if pick == "" && line != "" && !strings.HasPrefix(line, "Node.js v") {
			pick = line
		}
	}
	if len(pick) > StderrLine {
		pick = strings.ToValidUTF8(pick[:StderrLine], "")
	}
	return pick
}

// quoted: the failure line made safe to carry: every string of the request's "options" (sensitive values included)
// replaced, longest first, then masked (mask.Text, mask.Tokens).
func quoted(line string, req []byte) string {
	if line == "" {
		return ""
	}
	var doc any
	var values []string
	if json.Unmarshal(req, &doc) == nil {
		values = optionValues(doc, false, values)
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		if len(v) >= 3 {
			line = strings.ReplaceAll(line, v, mask.Masked)
		}
	}
	return mask.Tokens(mask.Text(line))
}

func optionValues(v any, under bool, out []string) []string {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			out = optionValues(e, under || k == "options", out)
		}
	case []any:
		for _, e := range t {
			out = optionValues(e, under, out)
		}
	case string:
		if under {
			out = append(out, t)
		}
	}
	return out
}

// Host calls the tree's extensions' exports. Exec nil runs them Sandboxed (Direct unless root).
type Host struct {
	Runner   sys.Runner
	FS       sys.FS
	Getenv   func(string) string
	Exec     Executor
	Tree     string
	CacheKey string
	// ExportsDir: root's own 0700 folder keeping KindExports answers across commands ("" memory only). Euid: os.Geteuid
	// when nil.
	ExportsDir string
	Euid       func() int
	// P: the box's paths, for a root call's sandbox
	P box.Paths

	mu      sync.Mutex
	memo    map[string]json.RawMessage
	digests map[string]string
}

// Dir: the extension id's folder in the tree.
func (h *Host) Dir(id string) string { return filepath.Join(h.Tree, "extensions", id) }

// Call: the export's result, from memory, the shared cache or a run; errors are not kept.
func (h *Host) Call(ctx context.Context, c Call) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := h.digest(c)
	if out, ok := h.memo[key]; ok {
		return out, nil
	}
	out, ok := h.cached(key)
	if !ok && c.Kind == KindExports {
		out, ok = h.keptExports(c.Ext, key)
	}
	if !ok && c.Keep != nil {
		out, ok = h.keptAnswer(keptID(c), key)
	}
	if !ok {
		var err error
		if out, err = h.run(ctx, c); err != nil {
			return nil, err
		}
		h.store(key, out)
		if c.Kind == KindExports {
			h.keepExports(c.Ext, key, out)
		}
		if c.Keep != nil && c.Keep(out) {
			h.keepAnswer(keptID(c), key, out)
		}
	}
	if h.memo == nil {
		h.memo = map[string]json.RawMessage{}
	}
	h.memo[key] = out
	return out, nil
}

func (h *Host) digest(c Call) string {
	tree, ok := h.digests[c.Ext]
	if !ok {
		var err error
		if tree, err = ext.TreeDigest(h.FS, h.Dir(c.Ext)); err != nil {
			tree = "none"
		}
		if h.digests == nil {
			h.digests = map[string]string{}
		}
		h.digests[c.Ext] = tree
	}
	runtime, ok := h.digests["\x00runtime"]
	if !ok {
		runtime = h.runtimeDigest()
		h.digests["\x00runtime"] = runtime
	}
	s := sha256.New()
	for _, part := range []string{c.Ext, tree, runtime, c.Kind, c.Export, c.Key, fmt.Sprint(c.Network), string(c.Request)} {
		s.Write([]byte(part))
		s.Write([]byte{0})
	}
	return hex.EncodeToString(s.Sum(nil))[:32]
}

// runtimeDigest: the runner's modules and the Node binary's identity (path, size, time).
func (h *Host) runtimeDigest() string {
	runner, err := ext.TreeDigest(h.FS, filepath.Join(h.Tree, "runner", "src"))
	if err != nil {
		runner = "none"
	}
	node := h.Node()
	if info, err := h.FS.Stat(node); err == nil {
		node = fmt.Sprintf("%s:%d:%d", node, info.Size(), info.ModTime().UnixNano())
	}
	return runner + "|" + node
}

// Node: the release tree's Node, else the installed tree's (the installer puts it there, and the sandbox binds it),
// else PATH's (test builds).
func (h *Host) Node() string {
	bin := ext.NodeBin(h.Tree)
	if _, err := h.FS.Stat(bin); err != nil && h.P.Tree != "" {
		if installed := ext.NodeBin(h.P.Tree); installed != bin {
			if _, err := h.FS.Stat(installed); err == nil {
				return installed
			}
		}
	}
	if _, err := h.FS.Stat(bin); err != nil && testhooks.Test(h.Getenv) {
		if found, err := sys.LookPath("node", os.Getenv("PATH")); err == nil {
			return found
		}
	}
	return bin
}

func (h *Host) tmp() string {
	if tmp := h.Getenv("TMPDIR"); tmp != "" {
		return tmp
	}
	return "/tmp"
}

func (h *Host) run(ctx context.Context, c Call) (json.RawMessage, error) {
	limit := c.Timeout
	if limit <= 0 {
		limit = defaultTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	dir := h.Dir(c.Ext)
	req := c.Request
	if req == nil {
		req = []byte("{}")
	}
	out := &capped{max: AnswerMax}
	errs := &tail{max: StderrKeep}
	kind, name := "export", c.Export
	if c.Kind == KindExports {
		kind, name = KindExports, "-"
	}
	cmd := sys.Cmd{Name: h.Node(), Args: []string{ext.RunnerScript(h.Tree), kind, name, filepath.Join(dir, "main.ts")},
		Dir: dir, Env: append([]string{"PATH=/usr/local/bin:/usr/bin:/bin", "TMPDIR=" + h.tmp()}, c.Env...), EmptyEnv: true,
		Stdin: bytes.NewReader(req), Stdout: out, Stderr: errs, Timeout: limit, NewProcessGroup: true}
	exec := h.Exec
	if exec == nil {
		exec = Sandboxed{Runner: h.Runner, Sandbox: h.callSandbox}
	}
	res, err := exec.Exec(ctx, c, cmd)
	if err != nil {
		return nil, fmt.Errorf("the %s extension's export %s: %w", c.Ext, c.Export, err)
	}
	if !res.OK() {
		if line := quoted(errs.last(), req); line != "" {
			return nil, fmt.Errorf("the %s extension's export %s exited %d: %s", c.Ext, c.Export, res.ExitCode, line)
		}
		return nil, fmt.Errorf("the %s extension's export %s exited %d", c.Ext, c.Export, res.ExitCode)
	}
	answer := out.buf.Bytes()
	if out.buf.Len() == 0 && !out.over {
		answer = res.Stdout // a runner that answers in its result (the tests' fakes)
	}
	if out.over || len(answer) > AnswerMax {
		return nil, fmt.Errorf("the %s extension's export %s answered more than %d bytes", c.Ext, c.Export, AnswerMax)
	}
	var got struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(bytes.TrimSpace(answer), &got) != nil || len(got.Result) == 0 || string(got.Result) == "null" {
		return nil, ErrNoAnswer
	}
	return got.Result, nil
}

func (h *Host) cacheDir() string {
	if h.CacheKey == "" || strings.ContainsAny(h.CacheKey, "/") {
		return ""
	}
	tmp := h.tmp()
	dir := filepath.Join(tmp, "abox-hostcall."+h.CacheKey)
	if _, err := h.FS.Lstat(dir); err != nil {
		h.sweep(tmp)
		if err := h.FS.EnsureDir(dir, 0o700); err != nil {
			return ""
		}
	}
	if !h.ownDir(dir, os.Geteuid()) {
		return ""
	}
	return dir
}

// ownDir: dir is a 0700 folder (no link) uid owns: the only trusted cache folder.
func (h *Host) ownDir(dir string, uid int) bool {
	info, err := h.FS.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 || info.Mode().Perm() != 0o700 {
		return false
	}
	owner, _, ok := sys.FileOwner(info)
	return ok && owner == uid
}

func (h *Host) sweep(tmp string) {
	entries, err := h.FS.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "abox-hostcall.") {
			continue
		}
		path := filepath.Join(tmp, e.Name())
		info, err := h.FS.Lstat(path)
		if err != nil {
			continue
		}
		if uid, _, ok := sys.FileOwner(info); ok && uid == os.Geteuid() && time.Since(info.ModTime()) > 120*time.Minute {
			_ = h.FS.RemoveAll(path)
		}
	}
}

func (h *Host) cached(key string) (json.RawMessage, bool) {
	dir := h.cacheDir()
	if dir == "" {
		return nil, false
	}
	data, err := h.FS.ReadFile(filepath.Join(dir, key))
	if err != nil || len(data) == 0 || !json.Valid(data) {
		return nil, false
	}
	return data, true
}

func (h *Host) store(key string, data []byte) {
	if dir := h.cacheDir(); dir != "" {
		_ = h.FS.WriteFile(filepath.Join(dir, key), data, 0o600)
	}
}

func (h *Host) callSandbox() ext.CallSandbox {
	out := ext.CallSandbox{P: h.P, Trees: []string{h.Tree, h.P.Tree}}
	if h.P.Etc == "" {
		return out
	}
	out.Homes = SandboxHomes(h.P, h.FS, h.Getenv, h.Runner)
	if conf, err := h.FS.ReadFile(h.P.Root + "/etc/resolv.conf"); err == nil {
		out.Resolvers = ext.OpenResolvers(string(conf))
	}
	return out
}

// SandboxHomes: the homes a root call hides by name (InaccessiblePaths=, beside ProtectHome=yes's /home, /root and
// /run/user): abox's, the agents' and the instance's admin's, each absolute and not "/". The install's and the
// upgrade's guard of a source tree reads the same list (life.SandboxReadable).
func SandboxHomes(p box.Paths, files sys.FS, getenv func(string) string, runner sys.Runner) []string {
	agents := box.AgentAccountOf(p, getenv, func(name string) (box.Account, bool) {
		return sys.LookupAccount(context.Background(), runner, name)
	})
	homes := []string{p.Home, agents.Home}
	if in := box.ValidInstance(files, p.Instance); in != nil {
		homes = append(homes, in.Admin.Home)
	}
	var out []string
	for _, home := range homes {
		if home = filepath.Clean(home); filepath.IsAbs(home) && home != "/" {
			out = append(out, home)
		}
	}
	return out
}

// Clone: a Host sharing nothing with h, its answers included.
func (h *Host) Clone() *Host {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &Host{Runner: h.Runner, FS: h.FS, Getenv: h.Getenv, Exec: h.Exec, Tree: h.Tree, CacheKey: h.CacheKey, P: h.P,
		ExportsDir: h.ExportsDir, Euid: h.Euid, memo: maps.Clone(h.memo), digests: maps.Clone(h.digests)}
}
