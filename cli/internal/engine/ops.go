package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An extension's admin op runs as the extension: a transient unit with its services' account and sandbox
// (ext.Manifest.OpProperties), only the op's credentials, its timeout as RuntimeMaxSec=. Request on stdin, answer on
// stdout (at most ext.OpAnswerMax).

// ErrOpRefused: the op may not run (not installed, not consented at its folder's digest, no such op).
var ErrOpRefused = errors.New("refused")

// ErrAnswerTooLong: the op wrote more than ext.OpAnswerMax.
var ErrAnswerTooLong = fmt.Errorf("the answer is longer than %d bytes", ext.OpAnswerMax)

// OpRunner runs an installed extension's ops.
type OpRunner struct {
	e *Extensions
}

// NewOpRunner returns box b's op runner with its catalog loaded.
func NewOpRunner(ctx context.Context, b *apply.Box) (*OpRunner, error) {
	e := NewExtensions(ctx, b, nil)
	if err := e.Load(); err != nil {
		return nil, err
	}
	return &OpRunner{e: e}, nil
}

// OpCall is one op ready to run.
type OpCall struct {
	M       *ext.Manifest
	Name    string
	Op      ext.AdminOp
	Options map[string]any
	Unit    string
	// Cmd: the systemd-run command.
	Cmd sys.Cmd
}

func refused(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrOpRefused, fmt.Sprintf(format, args...))
}

// Prepare readies id's op name when id is installed from the folder its consent was given for (the record's digest);
// options are the box configuration's.
func (r *OpRunner) Prepare(id, name string) (*OpCall, error) {
	e := r.e
	state, err := e.State()
	if err != nil {
		return nil, err
	}
	inst, ok := state[id]
	m := e.Cat[id]
	if !ok || !inst.Settled() || m == nil {
		return nil, refused("extension %s is not installed", id)
	}
	if digest, err := e.digest(id); err != nil || digest != inst.Digest {
		return nil, refused("extension %s's folder is not the folder that you approved. Run sudo abox ext update %s", id, id)
	}
	o, ok := m.Ops[name]
	if !ok {
		return nil, refused("extension %s declares no op %s", id, name)
	}
	options := e.desired()[id]
	if options == nil {
		options = map[string]any{}
	}
	// a supplied credential not sealed yet is not loaded: systemd refuses a unit whose credential file is missing
	loaded := slices.DeleteFunc(slices.Clone(o.Credentials), func(c string) bool { return !e.sealed(c) })
	return r.call(m, name, options, loaded)
}

// Declaring: the catalog's extensions that declare the supplied credential name.
func (r *OpRunner) Declaring(name string) []*ext.Manifest {
	var out []*ext.Manifest
	for _, id := range r.e.Cat.IDs() {
		if r.e.Cat[id].Credentials[name].Supplied {
			out = append(out, r.e.Cat[id])
		}
	}
	return out
}

// PrepareTest readies the test op of an extension that the installer adds later in its run, with one credential only:
// the value staged at file, not sealed yet. options: the extension's, resolved. nil: the extension has no test op that
// takes the credential. The extension is one of the release's: its folder is the installed tree's, which no consent pins.
func (r *OpRunner) PrepareTest(id, credential, file string, options map[string]any) (*OpCall, error) {
	m := r.e.Cat[id]
	if m == nil || filepath.Dir(m.Dir) != r.e.Dir {
		return nil, refused("extension %s is not one of this release's", id)
	}
	if !slices.Contains(m.Ops[ext.TestOp].Credentials, credential) {
		return nil, nil
	}
	call, err := r.call(m, ext.TestOp, options, []string{credential})
	if err != nil {
		return nil, err
	}
	load := "LoadCredentialEncrypted=" + credential + ":"
	for i, a := range call.Cmd.Args {
		if strings.HasPrefix(a, "--property="+load) {
			call.Cmd.Args[i] = "--property=" + load + file
		}
	}
	return call, nil
}

// call is m's op name with options, its unit loading the sealed credentials loaded.
func (r *OpRunner) call(m *ext.Manifest, name string, options map[string]any, loaded []string) (*OpCall, error) {
	e, id, o := r.e, m.ID, m.Ops[name]
	in, err := e.renderInput(m, options, false)
	if err != nil {
		return nil, err
	}
	argv, err := m.OpArgv(name, in)
	if err != nil {
		return nil, err
	}
	s, err := e.sandboxOf(m)
	if err != nil {
		return nil, err
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	unit := ext.OpUnitPrefix(id, name) + hex.EncodeToString(rnd[:])
	listed := o
	listed.Credentials = loaded
	m2 := *m
	m2.Ops = maps.Clone(m.Ops)
	m2.Ops[name] = listed
	props := m2.OpProperties(name, unit+".service", s, e.P.Credstore)
	words := slices.Clone(argv)
	for i := 1; i < len(words); i++ {
		words[i] = strings.ReplaceAll(words[i], "$", "$$")
	}
	cmd := sys.Cmd{Name: "systemd-run", Args: sys.TransientArgs(sys.Transient{Unit: unit, Properties: props,
		Setenv: []string{sandboxPath}, Exec: words}),
		Timeout: time.Duration(o.Timeout())*time.Second + CheckGrace}
	return &OpCall{M: m, Name: name, Op: o, Options: options, Unit: unit, Cmd: cmd}, nil
}

// OpRequest is an op's stdin.
type OpRequest struct {
	Op      string         `json:"op"`
	Args    map[string]any `json:"args"`
	Options map[string]any `json:"options"`
	Box     map[string]any `json:"box"`
}

// Run runs the op with request on stdin, stderr to stderr. The answer is its stdout (at most ext.OpAnswerMax); exit is
// its exit code. A run past its bound or a failed one is an error, its answer dropped.
func (c *OpCall) Run(ctx context.Context, runner sys.Runner, request OpRequest, stderr io.Writer) (answer []byte, exit int, err error) {
	in, err := json.Marshal(request)
	if err != nil {
		return nil, -1, err
	}
	out := &cappedBuffer{max: ext.OpAnswerMax}
	cmd := c.Cmd
	cmd.Stdin, cmd.Stdout = bytes.NewReader(in), out
	var red *redactor
	if stderr != nil {
		red = newRedactor(stderr, c.Op.SecretArgs(), request.Args)
		cmd.Stderr = red
	}
	start := time.Now()
	res, err := runner.Run(ctx, cmd)
	wipe(in)
	if err != nil {
		// systemd-run stopped or never ran: its unit, holding the decrypted credentials, does not stop with it (best effort)
		stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = sys.Systemctl(stop, runner, "stop", c.Unit)
	}
	if red != nil {
		red.Flush()
	}
	switch {
	case out.over:
		return nil, res.ExitCode, ErrAnswerTooLong
	case err != nil:
		return nil, -1, err
	case !res.OK() && time.Since(start) >= time.Duration(c.Op.Timeout())*time.Second:
		return nil, res.ExitCode, fmt.Errorf("%s took longer than %ds and was stopped", ext.OpName(c.M.ID, c.Name), c.Op.Timeout())
	case !res.OK():
		return nil, res.ExitCode, fmt.Errorf("%s failed in the unit %s (exit %d). To see its log, run abox [-b BOX] journal --ext %s", ext.OpName(c.M.ID, c.Name), c.Unit, res.ExitCode, c.M.ID)
	}
	return out.b.Bytes(), res.ExitCode, nil
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// cappedBuffer keeps max bytes; one more sets over and fails the write.
type cappedBuffer struct {
	b    bytes.Buffer
	max  int
	over bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.over || c.b.Len()+len(p) > c.max {
		c.over = true
		return 0, ErrAnswerTooLong
	}
	return c.b.Write(p)
}

// redactor writes an op's stderr replacing each secret argument's value of 8+ bytes (and each 8+ byte line of a
// multi-line one), raw or JSON-escaped, with <secret KEY>, a line at a time so a value split across writes is still
// caught; a line over redactLine goes out in pieces holding back a value's length minus one.
type redactor struct {
	w       io.Writer
	secrets [][2][]byte
	longest int
	pending []byte
}

const redactLine = 64 << 10

func newRedactor(w io.Writer, keys []string, args map[string]any) *redactor {
	r := &redactor{w: w}
	for _, k := range keys {
		v, ok := args[k].(string)
		if !ok {
			continue
		}
		// a multi-line value (a PEM) may be printed a line at a time: each of its lines is a pattern too
		parts := []string{v}
		if strings.Contains(v, "\n") {
			parts = append(parts, strings.Split(v, "\n")...)
		}
		for _, part := range parts {
			if escaped := jsonEscaped(part); escaped != part {
				parts = append(parts, escaped)
			}
		}
		for _, part := range parts {
			if len(part) >= 8 {
				r.secrets = append(r.secrets, [2][]byte{[]byte(part), []byte("<secret " + k + ">")})
				r.longest = max(r.longest, len(part))
			}
		}
	}
	// the longest first: a value holding another is replaced whole
	slices.SortFunc(r.secrets, func(a, b [2][]byte) int { return len(b[0]) - len(a[0]) })
	return r
}

// jsonEscaped: v as JSON.stringify writes a string's body: `"`, `\` and C0 escaped, all else raw (Go's encoder would
// also escape U+2028 and U+2029).
func jsonEscaped(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

func (r *redactor) redact(b []byte) []byte {
	for _, s := range r.secrets {
		b = bytes.ReplaceAll(b, s[0], s[1])
	}
	return b
}

func (r *redactor) Write(p []byte) (int, error) {
	if len(r.secrets) == 0 {
		return r.w.Write(p)
	}
	r.pending = append(r.pending, p...)
	var out []byte
	if i := bytes.LastIndexByte(r.pending, '\n'); i >= 0 {
		out = r.redact(r.pending[:i+1])
		r.pending = slices.Clone(r.pending[i+1:])
	}
	if len(r.pending) > redactLine {
		red := r.redact(r.pending)
		keep := min(r.longest-1, len(red))
		out = append(out, red[:len(red)-keep]...)
		r.pending = slices.Clone(red[len(red)-keep:])
	}
	if len(out) > 0 {
		if _, err := r.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush writes what is left of the last line.
func (r *redactor) Flush() {
	if len(r.pending) > 0 {
		_, _ = r.w.Write(r.redact(r.pending))
		r.pending = nil
	}
}

// OpsFile is where the engine writes the installed extensions' ops for the web server.
func (e *Extensions) opsFile() string { return filepath.Join(e.P.Etc, ext.OpsFile) }

// writeOps writes every settled extension's ops for the web server (root's 0644), removing the file when none; written
// with the summary and after a failed step.
func (e *Extensions) writeOps() error {
	state, err := e.State()
	if err != nil {
		return err
	}
	return e.writeOpsOf(state)
}

func (e *Extensions) writeOpsOf(state ext.State) error {
	rows := map[string]ext.OpCatalogEntry{}
	for _, id := range state.IDs() {
		if m := e.Cat[id]; m != nil && state[id].Settled() {
			maps.Copy(rows, m.OpCatalog())
		}
	}
	dest := e.opsFile()
	if len(rows) == 0 {
		return e.removePath(dest)
	}
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if old, err := e.S.FS.ReadFile(dest); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return e.B.WriteRoot(dest, data, 0o644)
}
