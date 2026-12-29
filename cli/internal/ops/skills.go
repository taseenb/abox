package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The skills store: skills.write checks each skill again as root, backs up what it replaces and writes each whole. An
// extension's skill is never written or removed here.
func init() {
	register(
		&Op{Name: "skills.state", Root: true, Timeout: time.Minute, AnswerMax: 16 << 20, Decode: strict[SkillsStateArgs],
			Run: typed(skillsState)},
		&Op{Name: "skills.write", Write: true, Root: true, Sensitive: true, Proposed: true, Timeout: 2 * time.Minute, Decode: strict[SkillsWriteArgs],
			Run: typed(skillsWrite), AuditArgs: skillsAudit},
	)
}

// SkillsStateArgs: Files asks the admin's skills' contents too (a client's sync pulls them).
type SkillsStateArgs struct {
	Files bool `json:"files"`
}

// SkillRow: a stored skill. InSync: the disk holds what abox wrote.
type SkillRow struct {
	Name        string             `json:"name"`
	Owner       string             `json:"owner"`
	Source      string             `json:"source"`
	Description string             `json:"description"`
	Files       syncstate.Manifest `json:"files"`
	InSync      bool               `json:"in_sync"`
	Content     map[string][]byte  `json:"content,omitempty"`
}

type SkillsState struct {
	Dir    string     `json:"dir"`
	Digest string     `json:"digest"`
	Skills []SkillRow `json:"skills"`
}

type SkillPut struct {
	Name   string            `json:"name"`
	Source string            `json:"source"`
	Files  map[string][]byte `json:"files"`
}

// SkillsWriteArgs: Digest, when given, is the state's the change was planned on; another refuses the write. Step: "plan"
// writes nothing and answers SkillsPlanned; "apply" writes with the plan's digest; none writes at once
// (skills add, skills sync and the web's Skills page).
type SkillsWriteArgs struct {
	Put    []SkillPut `json:"put"`
	Remove []string   `json:"remove"`
	Digest string     `json:"digest"`
	Step   string     `json:"step,omitempty"`
}

// SkillsPlanned: skills.write's plan: what each skill named becomes, and the store's digest its apply carries.
type SkillsPlanned struct {
	Digest string         `json:"digest"`
	Skills []SkillPlanned `json:"skills"`
	// Unchanged: every skill is the one the box holds and none is removed; a proposal's Review offers no save.
	Unchanged bool `json:"unchanged,omitempty"`
}

// SkillPlanned: Action is add, replace or remove; Files each put file's whole text by its path; Diff, for a skill that
// exists, the unified diff of its files (a file that is not text: a line that says it differs).
type SkillPlanned struct {
	Name   string          `json:"name"`
	Action string          `json:"action"`
	Files  []SkillFileText `json:"files,omitempty"`
	Diff   []string        `json:"diff,omitempty"`
}

// SkillFileText: a file's text, or Binary (its text not shown) and its size.
type SkillFileText struct {
	Path   string `json:"path"`
	Text   string `json:"text,omitempty"`
	Binary bool   `json:"binary,omitempty"`
	Bytes  int    `json:"bytes"`
}

type SkillsWritten struct {
	Backup  string   `json:"backup,omitempty"`
	Put     []string `json:"put"`
	Removed []string `json:"removed"`
}

func openStore(ctx context.Context, d Deps) (*skills.Store, error) {
	a := box.AgentAccountOf(d.P, d.S.Getenv, func(name string) (box.Account, bool) { return sys.LookupAccount(ctx, d.S.Runner, name) })
	s, err := skills.Open(d.S.FS, d.P, a, !testhooks.Test(d.S.Getenv), d.S.Now)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	s.Info = d.warn
	return s, nil
}

func readState(s *skills.Store, content bool) (*SkillsState, error) {
	m, err := s.Load()
	if err != nil {
		return nil, err
	}
	names, err := s.OnDisk()
	if err != nil {
		return nil, err
	}
	all := map[string]bool{}
	for _, n := range names {
		all[n] = true
	}
	for n := range m.Skills {
		all[n] = true
	}
	out := &SkillsState{Dir: s.Dir, Skills: []SkillRow{}}
	whole := syncstate.Manifest{}
	for _, name := range skillNames(all) {
		e, recorded := m.Skills[name]
		row := SkillRow{Name: name, Owner: e.Owner, Source: e.Source, Files: syncstate.Manifest{}}
		if !recorded {
			row.Owner = skills.OwnerAdmin
		}
		if slices.Contains(names, name) {
			files, err := s.Read(name)
			if err != nil {
				return nil, err
			}
			row.Files = skills.Hashes(files)
			sk := skills.Skill{Name: name, Files: files}
			if skills.Check(&sk) == nil {
				row.Description = sk.Description
			}
			if content && row.Owner == skills.OwnerAdmin {
				row.Content = files
			}
		}
		row.InSync = recorded && row.Files.Digest() == e.Files.Digest() && len(row.Files) > 0
		whole["#"+name] = row.Owner
		for rel, h := range row.Files {
			whole[name+"/"+rel] = h
		}
		out.Skills = append(out.Skills, row)
	}
	out.Digest = whole.Digest()
	return out, nil
}

func skillNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func skillsState(ctx context.Context, d Deps, args SkillsStateArgs) (*SkillsState, error) {
	s, err := openStore(ctx, d)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return readState(s, args.Files)
}

func skillsWrite(ctx context.Context, d Deps, args SkillsWriteArgs) (any, error) {
	switch {
	case args.Step != "" && args.Step != StepPlan && args.Step != StepApply:
		return nil, BadRequest("step is plan or apply")
	case args.Step == StepPlan && args.Digest != "":
		return nil, BadRequest("digest is for step apply only")
	case args.Step == StepApply && args.Digest == "":
		return nil, BadRequest("step apply needs the digest of its plan")
	case len(args.Put) == 0 && len(args.Remove) == 0:
		return nil, BadRequest("put or remove at least one skill")
	}
	seen := map[string]bool{}
	for _, p := range args.Put {
		sk := skills.Skill{Name: p.Name, Files: p.Files}
		if err := skills.Check(&sk); err != nil {
			return nil, Refused("%v", err)
		}
		if seen[p.Name] {
			return nil, BadRequest("skill %s is named twice", p.Name)
		}
		seen[p.Name] = true
	}
	for _, n := range args.Remove {
		if !skills.NameRule.MatchString(n) {
			return nil, BadRequest("%s is not a skill name", quotedName(n))
		}
		if seen[n] {
			return nil, BadRequest("skill %s is named twice", n)
		}
		seen[n] = true
	}
	if args.Step == StepPlan {
		return skillsPlan(ctx, d, args, seen)
	}
	lock, err := sys.AcquireApplyLock(ctx, d.P.Etc, d.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return nil, Conflict("%v", err)
	}
	defer lock.Release()
	s, err := openStore(ctx, d)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	st, err := readState(s, false)
	if err != nil {
		return nil, err
	}
	switch {
	case args.Step == StepApply && args.Digest != skillsDigest(st.Digest, args):
		return nil, Conflict("the skills store or the change differs from its plan. Plan the change again")
	case args.Step != StepApply && args.Digest != "" && args.Digest != st.Digest:
		return nil, Conflict("the skills store changed since it was read. Run the command again")
	}
	if _, err := writable(st, args, seen); err != nil {
		return nil, err
	}
	res := &SkillsWritten{Put: []string{}, Removed: []string{}}
	if res.Backup, err = s.Backup(skillNames(seen)); err != nil {
		return nil, err
	}
	for _, p := range args.Put {
		if err := s.Put(skills.Skill{Name: p.Name, Files: p.Files}, skills.OwnerAdmin, p.Source); err != nil {
			return res, failed(err)
		}
		res.Put = append(res.Put, p.Name)
	}
	for _, n := range args.Remove {
		if err := s.Drop(n); err != nil {
			return res, failed(err)
		}
		res.Removed = append(res.Removed, n)
	}
	return res, nil
}

// writable: the state's rows by name, or why the change cannot be made: an extension's skill named, a removed skill
// the box does not hold.
func writable(st *SkillsState, args SkillsWriteArgs, seen map[string]bool) (map[string]SkillRow, error) {
	rows := map[string]SkillRow{}
	for _, r := range st.Skills {
		rows[r.Name] = r
	}
	for _, name := range skillNames(seen) {
		if id := skills.ExtensionOf(rows[name].Owner); id != "" {
			return nil, Refused("skill %s belongs to extension %s and goes with it. Run abox ext remove %s to remove both", name, id, id)
		}
	}
	for _, n := range args.Remove {
		if _, ok := rows[n]; !ok {
			return nil, Refused("the box has no skill %s. Run abox skills list to list them", n)
		}
	}
	return rows, nil
}

// skillsPlan: skills.write's plan step, refused as its write would be; it writes nothing.
func skillsPlan(ctx context.Context, d Deps, args SkillsWriteArgs, seen map[string]bool) (*SkillsPlanned, error) {
	s, err := openStore(ctx, d)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	st, err := readState(s, false)
	if err != nil {
		return nil, err
	}
	rows, err := writable(st, args, seen)
	if err != nil {
		return nil, err
	}
	out := &SkillsPlanned{Digest: skillsDigest(st.Digest, args), Skills: []SkillPlanned{}}
	for _, p := range args.Put {
		row := SkillPlanned{Name: p.Name, Action: "add"}
		for _, rel := range slices.Sorted(maps.Keys(p.Files)) {
			row.Files = append(row.Files, fileText(rel, p.Files[rel]))
		}
		if _, ok := rows[p.Name]; ok {
			row.Action = "replace"
			old, err := s.Read(p.Name)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, failed(err)
			}
			row.Diff = skillDiff(p.Name, old, p.Files)
		}
		out.Skills = append(out.Skills, row)
	}
	for _, n := range args.Remove {
		out.Skills = append(out.Skills, SkillPlanned{Name: n, Action: "remove"})
	}
	out.Unchanged = !slices.ContainsFunc(out.Skills, func(r SkillPlanned) bool { return r.Action != "replace" || len(r.Diff) > 0 })
	return out, nil
}

// skillsDigest: a plan's digest, the store's bound to the planned put and remove, so its apply writes only what the plan
// showed.
func skillsDigest(store string, args SkillsWriteArgs) string {
	planned, _ := json.Marshal(struct {
		Put    []SkillPut `json:"put,omitempty"`
		Remove []string   `json:"remove,omitempty"`
	}{args.Put, args.Remove})
	return digestOf([]byte(store + ":" + digestOf(planned)))
}

func fileText(rel string, data []byte) SkillFileText {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return SkillFileText{Path: rel, Binary: true, Bytes: len(data)}
	}
	return SkillFileText{Path: rel, Text: string(data), Bytes: len(data)}
}

// skillDiff: the unified diff of a skill's files, old to new, by path; a file that is not text says it differs.
func skillDiff(name string, old, next map[string][]byte) []string {
	paths := map[string]bool{}
	for rel := range old {
		paths[rel] = true
	}
	for rel := range next {
		paths[rel] = true
	}
	var out []string
	for _, rel := range skillNames(paths) {
		a, b := old[rel], next[rel]
		if bytes.Equal(a, b) {
			continue
		}
		if fileText(rel, a).Binary || fileText(rel, b).Binary {
			out = append(out, fmt.Sprintf("Binary file %s/%s differs", name, rel))
			continue
		}
		out = append(out, apply.UnifiedDiff("a/"+name+"/"+rel, "b/"+name+"/"+rel, textLines(a), textLines(b))...)
	}
	return out
}

func textLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func failed(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return err
	}
	return &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
}

// skillsAudit: the names (each checked against the name rule) and how many, never a file.
func skillsAudit(args any) map[string]any {
	a, ok := args.(SkillsWriteArgs)
	if !ok {
		return nil
	}
	var put, removed []string
	for _, p := range a.Put {
		if skills.NameRule.MatchString(p.Name) {
			put = append(put, p.Name)
		}
	}
	for _, n := range a.Remove {
		if skills.NameRule.MatchString(n) {
			removed = append(removed, n)
		}
	}
	out := map[string]any{"put": strings.Join(put, ","), "remove": strings.Join(removed, ",")}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	return out
}
