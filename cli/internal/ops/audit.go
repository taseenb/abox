package ops

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"time"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The audit trail: one JSON line per write operation, from any face, in the logs directory (kept by an uninstall unless
// --purge-logs). The writer prunes lines older than 31 days once the file passes 1 MiB.
const (
	AuditFile                    = "admin.jsonl"
	AuditMode        fs.FileMode = 0o640
	auditKeep                    = 31 * 24 * time.Hour
	auditPruneAt                 = 1 << 20
	auditTail                    = 4 << 20
	AuditListMax                 = 1000
	AuditListDefault             = 50
)

func AuditPath(p box.Paths) string { return filepath.Join(p.LogDir, AuditFile) }

type AuditEntry struct {
	TS      string         `json:"ts"`
	ID      string         `json:"id"`
	Op      string         `json:"op"`
	Via     string         `json:"via"`
	Actor   AuditActor     `json:"actor"`
	Args    map[string]any `json:"args"`
	Outcome string         `json:"outcome"`
	Detail  string         `json:"detail,omitempty"`
	MS      int64          `json:"ms"`
}

type AuditActor struct {
	User    string `json:"user,omitempty"`
	Session string `json:"session,omitempty"`
}

const auditTime = "2006-01-02T15:04:05.000Z"

func Audit(ctx context.Context, d Deps, op *Op, args any, err error, took time.Duration) error {
	id := d.Request
	if id == "" {
		id = newID()
	}
	named := map[string]any{}
	if op.AuditArgs != nil && args != nil {
		for k, v := range op.AuditArgs(args) {
			named[k] = v
		}
	}
	entry := AuditEntry{TS: d.S.Now().UTC().Format(auditTime), ID: id, Op: op.Name, Via: d.Actor.Via, Args: named,
		Outcome: Outcome(err), MS: took.Milliseconds()}
	if d.Actor.Via == ViaWeb {
		entry.Actor.Session = d.Actor.Session
	} else {
		entry.Actor.User = d.Actor.User
	}
	if d.Actor.Ask {
		entry.Via = ViaAsk
	}
	if err != nil {
		entry.Detail = err.Error()
	}
	line, merr := json.Marshal(entry)
	if merr != nil {
		return merr
	}
	return appendAudit(ctx, d, append(line, '\n'))
}

// AuditWrite is the line of a CLI flow's write that is not an operation (flow.Env.Audited), written as Do writes one.
func AuditWrite(ctx context.Context, e *flow.Env, name string, args map[string]any, err error, took time.Duration) {
	p, perr := e.BoxPaths(ctx, false)
	if perr != nil {
		e.Warnf("the audit trail was not written: %v", perr)
		return
	}
	d := CLIDeps(ctx, e.Session, p, e.Warnf)
	op := &Op{Name: name, AuditArgs: func(any) map[string]any { return args }}
	if aerr := Audit(ctx, d, op, args, writeError(name, err), took); aerr != nil {
		d.warn("the audit trail %s was not written: %v", AuditPath(p), aerr)
	}
}

// writeError gives a CLI write's error the outcome of the operation that does the same.
func writeError(name string, err error) error {
	switch {
	case err == nil:
		return nil
	case flow.IsRefusedWrite(err):
		return &Error{Kind: KindRefused, Detail: applyWords(err), Err: err}
	case name == "secret.put" || name == "secret.remove":
		return valuesError(err)
	}
	return &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// appendAudit creates the directory (0750) and file (0640, log group; none in the test sandbox) when missing.
func appendAudit(ctx context.Context, d Deps, line []byte) error {
	fsys := d.S.FS
	test := testhooks.Test(d.S.Getenv)
	gid := -1
	if !test {
		if g, ok := sys.LookupGroupID(ctx, d.S.Runner, apply.LogGroup(ctx, d.S)); ok {
			if n, err := strconv.Atoi(g); err == nil {
				gid = n
			}
		}
	}
	dir := d.P.LogDir
	if _, err := fsys.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := fsys.EnsureDir(dir, 0o750); err != nil {
			return err
		}
		if gid >= 0 {
			if err := fsys.Lchown(dir, 0, gid); err != nil {
				return err
			}
		}
	}
	file := AuditPath(d.P)
	created, err := fsys.AppendFile(file, line, AuditMode)
	if err != nil {
		return err
	}
	if created && gid >= 0 {
		if err := fsys.Lchown(file, 0, gid); err != nil {
			return err
		}
	}
	// the line is written: a prune that fails is a warning
	if info, err := fsys.Lstat(file); err == nil && info.Mode().IsRegular() && info.Size() > auditPruneAt && pruneDue(d, file) {
		if err := pruneAudit(d, file, gid); err != nil {
			d.warn("the audit trail %s was not pruned: %v", file, err)
		}
	}
	return nil
}

// pruneDue: the file is rewritten at most once a day.
func pruneDue(d Deps, file string) bool {
	f, err := d.S.FS.Open(file)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	for _, line := range bytes.Split(head, []byte("\n")) {
		var e struct {
			TS string `json:"ts"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, e.TS); err == nil {
			return at.Before(d.S.Now().Add(-auditKeep - 24*time.Hour))
		}
	}
	return false
}

// pruneAudit keeps a line it cannot date; a line another writer appends meanwhile may be lost.
func pruneAudit(d Deps, file string, gid int) error {
	data, err := d.S.FS.ReadFileLimit(file, 64<<20)
	if err != nil {
		return err
	}
	cutoff := d.S.Now().Add(-auditKeep)
	var kept []byte
	dropped := false
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e struct {
			TS string `json:"ts"`
		}
		if json.Unmarshal(line, &e) == nil {
			if at, err := time.Parse(time.RFC3339Nano, e.TS); err == nil && at.Before(cutoff) {
				dropped = true
				continue
			}
		}
		kept = append(kept, line...)
	}
	if !dropped {
		return nil
	}
	if gid >= 0 {
		return d.S.FS.WriteFileAs(file, kept, AuditMode, 0, gid)
	}
	return d.S.FS.WriteFile(file, kept, AuditMode)
}

type AuditListArgs struct {
	N int `json:"n"`
}

type AuditList struct {
	File    string       `json:"file"`
	Entries []AuditEntry `json:"entries"`
}

func auditList(_ context.Context, d Deps, a AuditListArgs) (AuditList, error) {
	n := a.N
	switch {
	case n < 0 || n > AuditListMax:
		return AuditList{}, BadRequest("n must be between 0 and %d", AuditListMax)
	case n == 0:
		n = AuditListDefault
	}
	file := AuditPath(d.P)
	out := AuditList{File: file, Entries: []AuditEntry{}}
	info, err := d.S.FS.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if !info.Mode().IsRegular() {
		return out, Refused("%s is not a regular file", file)
	}
	f, err := d.S.FS.Open(file)
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	offset := max(info.Size()-auditTail, 0)
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return out, err
	}
	data, err := io.ReadAll(io.LimitReader(f, auditTail))
	if err != nil {
		return out, err
	}
	if offset > 0 { // the first line read is a part of one
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0 && len(out.Entries) < n; i-- {
		var e AuditEntry
		if len(bytes.TrimSpace(lines[i])) == 0 || json.Unmarshal(lines[i], &e) != nil {
			continue
		}
		out.Entries = append(out.Entries, e)
	}
	for i, j := 0, len(out.Entries)-1; i < j; i, j = i+1, j-1 {
		out.Entries[i], out.Entries[j] = out.Entries[j], out.Entries[i]
	}
	return out, nil
}
