package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// The repository operations, each planned first. Adding and removing is sensitive (what the agents work on);
// changing an entry's fields is not.

func init() {
	register(
		&Op{Name: "repos.list", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(reposList)},
		&Op{Name: "repos.candidates", Root: true, Timeout: probeTimeout, Decode: strict[NoArgs], Run: typed(reposCandidates)},
		&Op{Name: "repos.inspect", Root: true, Timeout: probeTimeout, Decode: strict[SlugArgs], Run: typed(reposInspect)},
		&Op{Name: "repos.host", Root: true, Timeout: probeTimeout, Decode: strict[NoArgs], Run: typed(reposHost)},
		&Op{Name: "repos.add", Write: true, Root: true, Sensitive: true, Plan: true, Proposed: true, Timeout: configTimeout + probeTimeout,
			Decode: strict[RepoAddArgs], Run: typed(reposAdd), AuditArgs: repoAudit},
		&Op{Name: "repos.set", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout, Decode: strict[RepoSetArgs],
			Run: typed(reposSet), AuditArgs: repoAudit},
		&Op{Name: "repos.remove", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: strict[RepoRemoveArgs], Run: typed(reposRemove), AuditArgs: repoAudit},
	)
}

type SlugArgs struct {
	Slug string `json:"slug"`
}

func slugOf(slug string) (string, error) {
	if !box.ValidRepoSlug(slug) {
		return "", BadRequest("slug is OWNER/REPO")
	}
	return slug, nil
}

type ReposList struct {
	File  string      `json:"file"`
	Repos []RepoEntry `json:"repos"`
}

type RepoEntry struct {
	Slug       string          `json:"slug"`
	Entry      json.RawMessage `json:"entry"`
	Values     int             `json:"values"`
	Deployed   bool            `json:"deployed"`
	Visibility string          `json:"visibility,omitempty"`
	// Project: the project the repository is in (projects[]), "" when none.
	Project string `json:"project,omitempty"`
}

func reposList(ctx context.Context, d Deps, _ NoArgs) (*ReposList, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	data, err := d.S.FS.ReadFile(a.File)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: "no admin configuration at " + a.File + ". Run the installer first", Err: err}
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, Refused("%s is not valid JSON. config.read shows it", a.File)
	}
	deployed := map[string]bool{}
	for _, s := range apply.ReadConfig(d.S.FS, d.P.ConfigDeployed).RepoSlugs() {
		deployed[strings.ToLower(s)] = true
	}
	values := map[string]int{}
	if in, err := box.LoadInstance(d.S.FS, d.P.Instance); err == nil {
		for _, r := range in.RepoSecrets {
			values[strings.ToLower(r.Repo)]++
		}
	}
	known := apply.KnownVisibility(d.S.FS, d.P)
	c := box.ConfigFrom(doc)
	res := &ReposList{File: a.File, Repos: []RepoEntry{}}
	list, _ := box.FieldOf(doc, "repos").([]any)
	for _, item := range list {
		slug, _ := box.FieldOf(item, "slug").(string)
		if slug == "" {
			continue
		}
		key := strings.ToLower(slug)
		project, _ := c.ProjectOf(slug)
		res.Repos = append(res.Repos, RepoEntry{Slug: slug, Entry: json.RawMessage(box.FormatCompact(item)), Values: values[key],
			Deployed: deployed[key], Visibility: known[key], Project: project.Name})
	}
	return res, nil
}

func reposCandidates(ctx context.Context, d Deps, _ NoArgs) (*repoflow.Candidates, error) {
	res, err := repoflow.CandidatesOf(ctx, d.env())
	return res, repoError(err)
}

func reposInspect(ctx context.Context, d Deps, args SlugArgs) (*repoflow.Inspected, error) {
	slug, err := slugOf(args.Slug)
	if err != nil {
		return nil, err
	}
	res, err := repoflow.InspectOf(ctx, d.env(), slug)
	return res, repoError(err)
}

// reposHost: the box's connection to its repo host, as the repo host's own command shows it (repoflow.HostView): the mode, who the
// box acts as, the credential's state and one row per configured repository, in the provider's own words.
func reposHost(ctx context.Context, d Deps, _ NoArgs) (*repoflow.HostStatus, error) {
	res, err := repoflow.HostView(ctx, d.env(), d.P)
	if err != nil {
		return nil, repoError(err)
	}
	return res, nil
}

func repoError(err error) error {
	if err == nil {
		return nil
	}
	var own *Error
	if errors.As(err, &own) {
		return err
	}
	var u *flow.UsageError
	if errors.As(err, &u) {
		return &Error{Kind: KindBadRequest, Detail: u.Msg, Err: err}
	}
	var eu *extflow.UsageError
	if errors.As(err, &eu) {
		return &Error{Kind: KindBadRequest, Detail: eu.Msg, Err: err}
	}
	return &Error{Kind: KindRefused, Detail: err.Error(), Err: err}
}

type RepoProbe struct {
	Slug       string `json:"slug"`
	Base       string `json:"base"`
	Probed     bool   `json:"probed"`
	Visibility string `json:"visibility,omitempty"`
}

func docEdit(file string, edit func(doc any) error) change {
	return func(current []byte) ([]byte, error) {
		doc, err := box.ParseDoc(current)
		if err != nil {
			return nil, Refused("%s is not valid JSON. config.read shows it", file)
		}
		if err := edit(doc); err != nil {
			return nil, repoError(err)
		}
		return box.Format(doc), nil
	}
}

// sameDoc: an edit leaves the admin's file as it was: both read and formatted as abox writes the file (a layout of
// its own is no change by itself), or, when one does not parse, the same bytes.
func sameDoc(a, b []byte) bool {
	da, errA := box.ParseDoc(a)
	db, errB := box.ParseDoc(b)
	if errA != nil || errB != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(box.Format(da), box.Format(db))
}

func repoAudit(args any) map[string]any {
	out := map[string]any{}
	switch a := args.(type) {
	case RepoAddArgs:
		out["slug"], out["step"] = a.Slug, a.Step
	case RepoSetArgs:
		out["slug"], out["step"] = a.Slug, a.Step
		if f, err := a.Fields.fields(); err == nil {
			out["fields"] = strings.Join(repoflow.FieldNames(f), ",")
		}
	case RepoRemoveArgs:
		out["slug"], out["step"] = a.Slug, a.Step
	default:
		return nil
	}
	if !box.ValidRepoSlug(out["slug"].(string)) {
		delete(out, "slug")
	}
	if s := out["step"]; s != StepPlan && s != StepApply {
		delete(out, "step")
	}
	return out
}

type RepoAddArgs struct {
	Slug   string   `json:"slug"`
	Base   string   `json:"base"`
	Setup  []string `json:"setup"`
	Test   []string `json:"test"`
	Step   string   `json:"step"`
	Digest string   `json:"digest"`
}

func reposAdd(ctx context.Context, d Deps, args RepoAddArgs) (any, error) {
	slug, err := slugOf(args.Slug)
	if err != nil {
		return nil, err
	}
	if args.Step != StepPlan && args.Step != StepApply {
		return nil, BadRequest("step is plan or apply")
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	e := d.env()
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	// the repo host is asked at each step: the apply's entry is the one its plan showed only when it says the same; its
	// answer is the probe's, no step of its own (the CLI said it before its plan)
	asked := *e
	asked.Progress = nil
	add, err := repoflow.ResolveAdd(ctx, &asked, p, slug, &repoflow.AddRequest{Base: args.Base, Setup: args.Setup, Test: args.Test})
	if err != nil {
		return nil, repoError(err)
	}
	var written any
	res, err := planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		if !box.EditConfig(doc).AddRepo(add.Entry) {
			return Refused("%s: the repos key is not a list", a.File)
		}
		written = doc
		return nil
	}))
	if err != nil {
		return nil, err
	}
	probe := &RepoProbe{Slug: slug, Base: add.Added.Base, Probed: add.Added.Probed, Visibility: add.Added.Visibility}
	switch r := res.(type) {
	case *Planned:
		r.Repo = probe
	case *ConfigApplied:
		r.Repo = probe
		add.RecordVisibility(ctx, e, p, written)
	}
	return res, nil
}

type RepoSetArgs struct {
	Slug   string        `json:"slug"`
	Fields RepoSetFields `json:"fields"`
	Step   string        `json:"step"`
	Digest string        `json:"digest"`
}

// RepoSetFields: absent is unchanged; an empty list clears the commands; null removes max_parallel_runs's own limit
// and puts agentd's five keys back to their defaults; harness "" removes the repository's own harness.
type RepoSetFields struct {
	Base            *string         `json:"base"`
	Setup           *[]string       `json:"setup"`
	Test            *[]string       `json:"test"`
	Enabled         *bool           `json:"enabled"`
	TimeoutMin      *int            `json:"timeout_min"`
	MaxParallelRuns json.RawMessage `json:"max_parallel_runs"`
	Harness         *string         `json:"harness"`
	NewThreadHint   json.RawMessage `json:"new_thread_hint,omitempty"`
	PlanFirst       json.RawMessage `json:"plan_first,omitempty"`
	KeepPlan        json.RawMessage `json:"keep_plan,omitempty"`
	PlanFolder      json.RawMessage `json:"plan_folder,omitempty"`
	HandoffTokens   json.RawMessage `json:"handoff_tokens,omitempty"`
}

func (f RepoSetFields) fields() (box.RepoFields, error) {
	out := box.RepoFields{Base: f.Base, Setup: f.Setup, Test: f.Test, Enabled: f.Enabled, TimeoutMin: f.TimeoutMin}
	harness, err := harnessField(f.Harness)
	if err != nil {
		return out, err
	}
	out.Harness = harness
	if out.MaxParallelRuns, err = nullable(f.MaxParallelRuns, 0, func(n int) bool { return n >= 1 },
		"max_parallel_runs is a number from 1, or null"); err != nil {
		return out, err
	}
	for _, t := range []struct {
		raw  json.RawMessage
		to   **box.Toggle
		name string
	}{{f.NewThreadHint, &out.NewThreadHint, "new_thread_hint"}, {f.PlanFirst, &out.PlanFirst, "plan_first"},
		{f.KeepPlan, &out.KeepPlan, "keep_plan"}} {
		if *t.to, err = toggleField(t.raw, t.name); err != nil {
			return out, err
		}
	}
	// the range and the folder's rule are the plan's (box.Validate); here only what cannot be written
	if out.PlanFolder, err = nullable(f.PlanFolder, "", func(s string) bool { return s != "" },
		"plan_folder is a folder, or null"); err != nil {
		return out, err
	}
	if out.HandoffTokens, err = nullable(f.HandoffTokens, 0, func(n int) bool { return n >= 1 },
		"handoff_tokens is a whole number of tokens, or null"); err != nil {
		return out, err
	}
	if out.Empty() {
		return out, BadRequest("fields names at least one field to change")
	}
	return out, nil
}

// nullable: a field's argument: absent nil, null none (the key removed), else its value when ok accepts it.
func nullable[T any](raw json.RawMessage, none T, ok func(T) bool, bad string) (*T, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	v := none
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &v); err != nil || !ok(v) {
			return nil, BadRequest("%s", bad)
		}
	}
	return &v, nil
}

// toggleField: a boolean key's argument: absent nil, null the default (the key removed), else true or false.
func toggleField(raw json.RawMessage, name string) (*box.Toggle, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	t := box.ToggleDefault
	if string(raw) != "null" {
		var on bool
		if err := json.Unmarshal(raw, &on); err != nil {
			return nil, BadRequest("%s is true, false or null", name)
		}
		t = box.ToggleOff
		if on {
			t = box.ToggleOn
		}
	}
	return &t, nil
}

// harnessField: a repository's or project's harness argument: absent is unchanged, "" the default, else a harness's id
// or alias (its id written).
func harnessField(word *string) (*string, error) {
	if word == nil || *word == "" {
		return word, nil
	}
	id, ok := box.HarnessWord(*word)
	if !ok {
		return nil, BadRequest("harness is a harness's id (%s), or \"\" for none of its own", strings.Join(box.HarnessIDs(), " or "))
	}
	return &id, nil
}

func reposSet(ctx context.Context, d Deps, args RepoSetArgs) (any, error) {
	slug, err := slugOf(args.Slug)
	if err != nil {
		return nil, err
	}
	f, err := args.Fields.fields()
	if err != nil {
		return nil, err
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		return repoflow.WithFields(doc, slug, f, a.File)
	}))
}

type RepoRemoveArgs struct {
	Slug   string `json:"slug"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func reposRemove(ctx context.Context, d Deps, args RepoRemoveArgs) (any, error) {
	slug, err := slugOf(args.Slug)
	if err != nil {
		return nil, err
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(a.File, func(doc any) error {
		return repoflow.Without(doc, slug, a.File)
	}))
}
