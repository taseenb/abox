package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The configuration operations: every write to the admin's config.json takes the adminfiles lock and keeps a backup. A
// change is applied with its plan's digest, recomputed under both locks: a different digest is a conflict.

const configTimeout = 15 * time.Minute

const (
	StepPlan  = "plan"
	StepApply = "apply"
)

const AdminBackupsKept = 10

const configLockID = "config"

func init() {
	register(
		&Op{Name: "config.read", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(configRead)},
		&Op{Name: "config.deployed", Root: true, Timeout: 30 * time.Second, AnswerMax: configDeployedMax, Decode: strict[NoArgs],
			Run: typed(configDeployed)},
		&Op{Name: "config.validate", Root: true, Timeout: 2 * time.Minute, Decode: strict[ConfigText], Run: typed(configValidate)},
		&Op{Name: "config.replace", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout, Decode: strict[ReplaceArgs],
			Run: typed(configReplace), AuditArgs: stepAudit},
		&Op{Name: "config.backups", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(configBackups)},
		&Op{Name: "config.restore", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout, Decode: strict[RestoreArgs],
			Run: typed(configRestore), AuditArgs: restoreAudit},
	)
}

// adminOf is the manifest's admin (the helper has no SUDO_USER).
func adminOf(ctx context.Context, d Deps) (sys.Admin, error) {
	a, err := d.env().Admin(ctx, d.P)
	if err != nil {
		return sys.Admin{}, &Error{Kind: KindFailed, Detail: "cannot determine the admin account", Err: err}
	}
	return a, nil
}

func AdminBackupDir(home string) string { return filepath.Join(home, ".abox", "backups") }

func holdAdminFile(ctx context.Context, d Deps, a sys.Admin) (*adminfiles.Held, error) {
	via := ""
	if d.Actor.Via == ViaWeb {
		via = "web"
	}
	f := &adminfiles.Flow{Env: d.env(), Admin: a}
	h, err := f.Hold(ctx, configLockID, a.File, adminfiles.Holder{User: a.User, Via: via})
	var busy *adminfiles.BusyError
	if errors.As(err, &busy) {
		return nil, Conflict("%s", busy.Words)
	}
	return h, err
}

func backupAdminFile(d Deps, h *adminfiles.Held, a sys.Admin, data []byte) (string, error) {
	dir := AdminBackupDir(a.Home)
	path := filepath.Join(dir, "config.json."+d.S.Now().UTC().Format("20060102T150405.000Z"))
	if err := h.Write(path, data, 0o600); err != nil {
		return "", err
	}
	stamps := backupStamps(d, a)
	for len(stamps) > AdminBackupsKept {
		_ = h.Remove(filepath.Join(dir, "config.json."+stamps[0]))
		stamps = stamps[1:]
	}
	return path, nil
}

func backupStamps(d Deps, a sys.Admin) []string {
	entries, err := d.S.FS.ReadDir(AdminBackupDir(a.Home))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if stamp, ok := strings.CutPrefix(e.Name(), "config.json."); ok && e.Type().IsRegular() && validStamp(stamp) {
			out = append(out, stamp)
		}
	}
	sort.Strings(out)
	return out
}

// validStamp is a backup's stamp as the writer makes it: never a path.
func validStamp(s string) bool {
	_, err := time.Parse("20060102T150405.000Z", s)
	return err == nil
}

func readAdminFile(d Deps, a sys.Admin) ([]byte, error) {
	data, err := d.S.FS.ReadFile(a.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", a.File, err)
	}
	return data, nil
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// changeDigest adds the admin's file to the plan's digest, so an edit after the plan refuses the apply too.
func changeDigest(p *apply.Plan, current []byte) string {
	return digestOf([]byte(p.Digest + ":" + digestOf(current)))
}

type Planned struct {
	Plan    *apply.Plan      `json:"plan"`
	Digest  string           `json:"digest"`
	Repo    *RepoProbe       `json:"repo,omitempty"`
	Consent *extflow.Consent `json:"consent,omitempty"`
	Deletes []string         `json:"deletes,omitempty"`
	// Moves: the repositories a project edit takes from other projects (projects.set with move).
	Moves []repoflow.Move `json:"moves,omitempty"`
	Note  string          `json:"note,omitempty"` // what the change means beyond the plan (people.add's new list for a project)
	// Warnings: what the plan keeps that the box doubts (ext.add's model its harness's catalog lacks).
	Warnings []string `json:"warnings,omitempty"`
	// Unchanged: the edited file holds what the current one does (sameDoc) and its plan deploys nothing (Plan.Deploys:
	// an edit left undeployed still does); a proposal's Review offers no apply.
	Unchanged bool `json:"unchanged,omitempty"`
}

type ConfigApplied struct {
	Plan           *apply.Plan     `json:"plan"`
	Applied        bool            `json:"applied"`
	Restarted      []string        `json:"restarted"`
	Reloaded       []string        `json:"reloaded,omitempty"`
	Backup         string          `json:"backup,omitempty"`
	DeployedBackup string          `json:"deployed_backup,omitempty"`
	Repo           *RepoProbe      `json:"repo,omitempty"`
	Deleted        []string        `json:"deleted,omitempty"`
	Moves          []repoflow.Move `json:"moves,omitempty"`
	// ExtensionsFailed: the extensions whose change failed while the core applied the configuration
	ExtensionsFailed []string `json:"extensions_failed,omitempty"`
	// NotConnected: an added extension's connect command while it is not connected yet (engine.NotConnected)
	NotConnected string `json:"not_connected,omitempty"`
}

type change func(current []byte) ([]byte, error)

func planBox(ctx context.Context, d Deps) (*apply.Box, string, error) {
	b, source, err := adminfiles.ApplyBox(ctx, d.env(), "")
	if err != nil {
		return nil, "", &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return b, source, nil
}

func planStaged(d Deps, b *apply.Box, a sys.Admin, next []byte) (*apply.Plan, error) {
	dir, err := d.S.FS.MkdirTemp(d.S.Getenv("TMPDIR"), "abox-config-plan-*")
	if err != nil {
		return nil, fmt.Errorf("could not make a temporary directory: %w", err)
	}
	defer func() { _ = d.S.FS.RemoveAll(dir) }()
	staged := filepath.Join(dir, "config.json")
	if err := d.S.FS.CreateFile(staged, next, 0o600); err != nil {
		return nil, fmt.Errorf("could not stage the configuration: %w", err)
	}
	return b.PlanStaged(a.File, staged), nil
}

func planned(ctx context.Context, d Deps, step, digest string, edit change) (any, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	b, _, err := planBox(ctx, d)
	if err != nil {
		return nil, err
	}
	switch step {
	case StepPlan:
		if digest != "" {
			return nil, BadRequest("digest is for step apply only")
		}
		current, err := readAdminFile(d, a)
		if err != nil {
			return nil, err
		}
		next, err := edit(current)
		if err != nil {
			return nil, err
		}
		p, err := planStaged(d, b, a, next)
		if err != nil {
			return nil, err
		}
		res := &Planned{Plan: p, Unchanged: sameDoc(next, current) && !p.Deploys()}
		if p.Valid {
			res.Digest = changeDigest(p, current)
		}
		return res, nil
	case StepApply:
		if digest == "" {
			return nil, BadRequest("step apply needs the digest of its plan")
		}
		return applyChange(ctx, d, b, a, digest, edit)
	}
	return nil, BadRequest("step is plan or apply")
}

func applyChange(ctx context.Context, d Deps, b *apply.Box, a sys.Admin, digest string, edit change) (any, error) {
	held, release, err := holdAndLock(ctx, d, a)
	if err != nil {
		return nil, err
	}
	defer release()
	current, err := readAdminFile(d, a)
	if err != nil {
		return nil, err
	}
	next, err := edit(current)
	if err != nil {
		return nil, err
	}
	p, err := planStaged(d, b, a, next)
	if err != nil {
		return nil, err
	}
	if !p.Valid {
		return nil, Refused("the configuration is not valid: %s", problemWords(p.Problems))
	}
	if now := changeDigest(p, current); now != digest {
		return nil, stalePlan(p, now)
	}
	res := &ConfigApplied{Plan: p, Restarted: []string{}}
	if current != nil {
		if res.Backup, err = backupAdminFile(d, held, a, current); err != nil {
			return nil, err
		}
	}
	if err := held.Write(a.File, next, 0o600); err != nil {
		return nil, err
	}
	b.Expect = p.Digest
	run := d.Apply
	if run == nil {
		run = engine.ApplyLocked
	}
	err = run(ctx, b, a.File)
	res.Restarted = append(res.Restarted, b.Restarted...)
	res.Reloaded = b.Reloaded
	res.DeployedBackup = b.Backup
	res.ExtensionsFailed = apply.FailedIDs(err)
	if err != nil {
		if !b.Started {
			// nothing was applied: restore the admin's file (remove it when this write made it)
			if current != nil {
				_ = held.Write(a.File, current, 0o600)
			} else {
				_ = held.Remove(a.File)
			}
			if errors.Is(err, apply.ErrStale) {
				return nil, Conflict("%v", err)
			}
		}
		return res, &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
	}
	res.Applied = true
	return res, nil
}

func stalePlan(p *apply.Plan, digest string) error {
	return &Error{Kind: KindConflict, Detail: "the configuration changed since its plan. Plan it again",
		Planned: &Planned{Plan: p, Digest: digest}}
}

func applyWords(err error) string {
	if errors.Is(err, apply.ErrSaid) {
		return "the configuration was not applied. Run sudo abox doctor"
	}
	return err.Error()
}

func ProblemWords(problems []box.Problem) string { return problemWords(problems) }

func problemWords(problems []box.Problem) string {
	var words []string
	for _, p := range problems {
		if p.Path == "" {
			words = append(words, p.Message)
		} else {
			words = append(words, p.Path+": "+p.Message)
		}
	}
	return strings.Join(words, "; ")
}

func stepAudit(args any) map[string]any {
	switch a := args.(type) {
	case ReplaceArgs:
		if a.Step == StepPlan || a.Step == StepApply {
			return map[string]any{"step": a.Step}
		}
	}
	return nil
}

// ConfigRead holds no secret value: a key belongs in a sealed credential (a base URL with a user and password is
// refused).
type ConfigRead struct {
	Doc    json.RawMessage `json:"doc"`
	Text   string          `json:"text"`
	Digest string          `json:"digest"`
	File   string          `json:"file"`
	Mtime  string          `json:"mtime"`
	// LimitDefaults are in the schema's order; the limits form shows an absent key as its default.
	LimitDefaults []LimitDefault `json:"limit_defaults"`
}

type LimitDefault struct {
	Key     string `json:"key"`
	Default any    `json:"default"`
}

func limitDefaults() []LimitDefault {
	out := make([]LimitDefault, 0, len(box.LimitKeys))
	for _, k := range box.LimitKeys {
		out = append(out, LimitDefault{Key: k, Default: box.LimitDefaults[k]})
	}
	return out
}

func configRead(ctx context.Context, d Deps, _ NoArgs) (*ConfigRead, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	data, err := d.S.FS.ReadFile(a.File)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "no admin configuration at " + a.File + ". Run the installer first", Err: err}
	}
	res := &ConfigRead{Text: string(data), Digest: digestOf(data), File: a.File, Doc: json.RawMessage("null"),
		LimitDefaults: limitDefaults()}
	if json.Valid(data) {
		res.Doc = json.RawMessage(data)
	}
	if info, err := d.S.FS.Stat(a.File); err == nil {
		res.Mtime = info.ModTime().UTC().Format(time.RFC3339)
	}
	return res, nil
}

// ConfigDeployed is config sync's copy and the admin's file against it. No secret value.
type ConfigDeployed struct {
	Text   string   `json:"text"`
	Digest string   `json:"digest"`
	File   string   `json:"file"`
	Mtime  string   `json:"mtime"`
	State  string   `json:"state"`
	Diff   []string `json:"diff"`
}

func configDeployed(ctx context.Context, d Deps, _ NoArgs) (*ConfigDeployed, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	// nothing bounds either file on the box: each is read within the editor's limit (configDeployedMax is made for it)
	src, err := d.S.FS.ReadFileLimit(a.File, maxConfigBytes)
	switch {
	case errors.Is(err, sys.ErrTooLarge):
		return nil, Refused("%s is longer than %d bytes. Run sudo abox config sync --dry-run to compare it", a.File, maxConfigBytes)
	case err != nil:
		return nil, &Error{Kind: KindFailed, Detail: "no admin configuration at " + a.File + ". Run the installer first", Err: err}
	}
	file := d.P.ConfigDeployed
	res := &ConfigDeployed{File: file, Diff: []string{}}
	old, err := d.S.FS.ReadFileLimit(file, maxConfigBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		res.State, _ = apply.Compare(file, a.File, nil, src, false)
		return res, nil
	case errors.Is(err, sys.ErrTooLarge):
		return nil, Refused("%s is longer than %d bytes. Run sudo abox config show --deployed to print it", file, maxConfigBytes)
	case err != nil:
		return nil, &Error{Kind: KindFailed, Detail: fmt.Sprintf("cannot read %s: %v", file, err), Err: err}
	}
	res.Text, res.Digest = string(old), digestOf(old)
	if info, err := d.S.FS.Stat(file); err == nil {
		res.Mtime = info.ModTime().UTC().Format(time.RFC3339)
	}
	var diff []string
	if res.State, diff = apply.Compare(file, a.File, old, src, true); diff != nil {
		res.Diff = diff
	}
	return res, nil
}

type ConfigText struct {
	Text string `json:"text"`
}

// Rendered: the harness's rendered config passed its own check (only when it differs from the deployed one).
type ConfigValid struct {
	Valid    bool          `json:"valid"`
	Problems []box.Problem `json:"problems"`
	Rendered bool          `json:"rendered"`
}

func configValidate(ctx context.Context, d Deps, args ConfigText) (*ConfigValid, error) {
	if len(args.Text) > maxConfigBytes {
		return nil, BadRequest("text is longer than %d bytes", maxConfigBytes)
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	b, _, err := planBox(ctx, d)
	if err != nil {
		return nil, err
	}
	dir, err := d.S.FS.MkdirTemp(d.S.Getenv("TMPDIR"), "abox-config-validate-*")
	if err != nil {
		return nil, fmt.Errorf("could not make a temporary directory: %w", err)
	}
	defer func() { _ = d.S.FS.RemoveAll(dir) }()
	staged := filepath.Join(dir, "config.json")
	if err := d.S.FS.CreateFile(staged, []byte(args.Text), 0o600); err != nil {
		return nil, fmt.Errorf("could not stage the configuration: %w", err)
	}
	p := b.PlanStaged(a.File, staged)
	res := &ConfigValid{Valid: p.Valid, Problems: p.Problems}
	if !p.Valid {
		return res, nil
	}
	render := false
	for i, h := range append([]apply.PlanHarness{p.Harness}, p.Harnesses...) {
		switch h.State {
		case apply.HarnessInvalid:
			// the plan only warns (config sync then fails at its render); a validation says it is not valid
			var problems []string
			for _, l := range h.Problems {
				if i > 0 {
					l = h.ID + ": " + l
				}
				problems = append(problems, l)
			}
			res.Valid, res.Problems = false, apply.SaidProblems("", problems)
			return res, nil
		case apply.HarnessNew, apply.HarnessChanged:
			render = true
		}
	}
	if !render {
		return res, nil
	}
	lines, err := b.CheckRender(staged)
	if err != nil {
		return nil, err
	}
	if lines != nil {
		res.Valid, res.Problems = false, apply.SaidProblems("", lines)
	} else {
		res.Rendered = true
	}
	return res, nil
}

// configDeployedMax is the longest config.deployed answer the web server reads.
const configDeployedMax = 8 << 20

// maxConfigBytes is the longest configuration an operation takes (the helper reads one request of at most 1 MiB).
const maxConfigBytes = 512 << 10

type ReplaceArgs struct {
	Text   string `json:"text"`
	Base   string `json:"base"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func configReplace(ctx context.Context, d Deps, args ReplaceArgs) (any, error) {
	if len(args.Text) > maxConfigBytes {
		return nil, BadRequest("text is longer than %d bytes", maxConfigBytes)
	}
	return planned(ctx, d, args.Step, args.Digest, func(current []byte) ([]byte, error) {
		if args.Base != "" && args.Base != digestOf(current) {
			return nil, Conflict("the configuration changed since it was read. Read it again")
		}
		return []byte(args.Text), nil
	})
}

type ConfigBackup struct {
	Stamp  string `json:"stamp"`
	Bytes  int    `json:"bytes"`
	Digest string `json:"digest"`
}

func configBackups(ctx context.Context, d Deps, _ NoArgs) ([]ConfigBackup, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	out := []ConfigBackup{}
	stamps := backupStamps(d, a)
	for i := len(stamps) - 1; i >= 0; i-- {
		data, err := d.S.FS.ReadFile(filepath.Join(AdminBackupDir(a.Home), "config.json."+stamps[i]))
		if err != nil {
			continue
		}
		out = append(out, ConfigBackup{Stamp: stamps[i], Bytes: len(data), Digest: digestOf(data)})
	}
	return out, nil
}

type RestoreArgs struct {
	Stamp  string `json:"stamp"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func restoreAudit(args any) map[string]any {
	a, ok := args.(RestoreArgs)
	if !ok || !validStamp(a.Stamp) || (a.Step != StepPlan && a.Step != StepApply) {
		return nil
	}
	return map[string]any{"stamp": a.Stamp, "step": a.Step}
}

func configRestore(ctx context.Context, d Deps, args RestoreArgs) (any, error) {
	if !validStamp(args.Stamp) {
		return nil, BadRequest("stamp is not a backup's stamp. config.backups lists them")
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	backup := filepath.Join(AdminBackupDir(a.Home), "config.json."+args.Stamp)
	return planned(ctx, d, args.Step, args.Digest, func([]byte) ([]byte, error) {
		data, err := readBackup(a, backup)
		if err != nil {
			return nil, Refused("there is no backup %s", args.Stamp)
		}
		return data, nil
	})
}

// readBackup reads without following a link, before the apply's backup prunes the oldest (the source may be that one).
func readBackup(a sys.Admin, path string) ([]byte, error) {
	h, err := sys.OpenHome(a.Home, -1, -1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = h.Close() }()
	return h.ReadRegularLimit(path, maxConfigBytes)
}
