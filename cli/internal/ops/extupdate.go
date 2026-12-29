package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/exttree"
)

// ext.update: an outside git extension fetched again at a ref. plan stages the tree and answers its diff with a digest;
// apply puts that staged tree, and only that tree, in place.

type ExtUpdateArgs struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
	// AllowRootEquivalent: the apply's consent to a root-equivalent tree (its id entered on the page).
	AllowRootEquivalent bool `json:"allow_root_equivalent"`
	// Back: the plan stages the previous tree (the one the last update replaced) instead of fetching; no ref.
	Back bool `json:"back"`
	// The CLI's own, in process only.
	From      string   `json:"-"`
	Path      string   `json:"-"`
	Set       []string `json:"-"`
	Unplanned bool     `json:"-"`
}

type ExtUpdatePlan struct {
	Consent *extflow.Consent `json:"consent,omitempty"`
	Digest  string           `json:"digest"`
	Pinned  string           `json:"pinned,omitempty"`
	// Tag: the newest version tag above the recorded one, which the plan fetched; Newest: the recorded version tag,
	// when the remote has none above it (nothing to update).
	Tag    string `json:"tag,omitempty"`
	Newest string `json:"newest,omitempty"`
}

var updateDigest = regexp.MustCompile(`^sha256:([0-9a-f]{64}):([0-9a-f]{64})$`)

func extUpdate(ctx context.Context, d Deps, args ExtUpdateArgs) (res any, err error) {
	if args.Ref != "" {
		if err := exttree.CheckRef(args.Ref); err != nil {
			return nil, BadRequest("ref: %v", err)
		}
	}
	if args.Step == StepCheck {
		return extCheck(ctx, d, args)
	}
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	m, err := v.Updatable(args.ID)
	if err != nil {
		return nil, repoError(err)
	}
	// the web fetches a git repository again; the CLI names a folder or a zip too, and says its own refusal
	if src := m.Source; d.Actor.Via == ViaWeb && (src == nil || src.Kind != "git") {
		return nil, Refused("%s did not come from a git repository. Update it from the admin's machine with abox ext update %s --from SOURCE", args.ID, args.ID)
	}
	switch args.Step {
	case StepPlan:
		if args.Digest != "" {
			return nil, BadRequest("digest is for step apply only")
		}
		if args.Back {
			return backPlan(ctx, d, args)
		}
		from, path := args.From, args.Path
		if from == "" {
			if m.Source != nil {
				path = m.Source.Path
			}
			ref, tag := args.Ref, ""
			if ref == "" {
				if tag, err = newerTag(ctx, d, m.Source); err != nil {
					return nil, err
				}
				if tag == "" && m.Source != nil && m.Source.Kind == "git" && ext.TagVersion(m.Source.Ref) != "" &&
					len(args.Set) == 0 && !v.Repairs(args.ID) {
					return &ExtUpdatePlan{Newest: m.Source.Ref}, nil
				}
				ref = tag
			}
			defer func() {
				if p, ok := res.(*ExtUpdatePlan); ok && p.Consent != nil {
					p.Tag = tag
				}
			}()
			var pinned bool
			if from, pinned, err = extflow.UpdateFrom(args.ID, m.Source, ref, v.Repairs(args.ID)); err != nil {
				return nil, repoError(err)
			}
			if pinned && len(args.Set) == 0 {
				return &ExtUpdatePlan{Pinned: m.Source.Ref}, nil
			}
			if pinned { // an option to set: the commit fetched again, its tree the installed one
				if from, _, err = extflow.UpdateFrom(args.ID, m.Source, args.Ref, true); err != nil {
					return nil, repoError(err)
				}
			}
		}
		c, err := stagePlan(ctx, d, extflow.StageRequest{From: from, Path: path, For: args.ID, Set: args.Set})
		if err != nil {
			return nil, err
		}
		return &ExtUpdatePlan{Consent: c.Consent, Digest: c.Digest}, nil
	case StepApply:
		hex, planDigest, err := stagedDigest(args.Digest, args.Unplanned)
		if err != nil {
			return nil, err
		}
		return applyStaged(ctx, d, args.ID, planDigest, args.ID+"'s new tree", args.AllowRootEquivalent, nil, args.Set,
			func(e extflow.Env) (undo, done func() error, err error) {
				_, undo, done, err = extflow.SwapStaged(e, e.P, args.ID, hex)
				return undo, done, err
			})
	}
	return nil, BadRequest("step is plan, apply or check")
}

// newerTag: the newest version tag above a git source's recorded one (`git ls-remote --tags`, on the box), or "".
func newerTag(ctx context.Context, d Deps, src *ext.Source) (string, error) {
	if src == nil || src.Kind != "git" || ext.TagVersion(src.Ref) == "" {
		return "", nil
	}
	tags, err := exttree.Tags(ctx, d.S, src.Location, "")
	if err != nil {
		return "", &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return ext.NewerTag(src.Ref, tags), nil
}

// backPlan stages args.ID's previous tree again: the same consent and apply as an update.
func backPlan(ctx context.Context, d Deps, args ExtUpdateArgs) (*ExtUpdatePlan, error) {
	if args.Ref != "" || args.From != "" || args.Path != "" {
		return nil, BadRequest("back goes back to the tree kept from before the last update, so it takes no ref, from or path")
	}
	id := args.ID
	prev := extflow.KeptPrev(d.S.FS, box.OutsideCatalog(d.P), id)
	if prev == nil {
		return nil, Refused("%s has no previous tree: none was kept, or an apply after the update settled it. Run sudo abox ext update %s --ref REF to fetch a ref", id, id)
	}
	c, err := stagePlan(ctx, d, extflow.StageRequest{Back: true, For: id, Set: args.Set})
	if err != nil {
		return nil, err
	}
	if c.Consent != nil && c.Consent.OK {
		c.Consent.Back = prev.Back()
	}
	return &ExtUpdatePlan{Consent: c.Consent, Digest: c.Digest}, nil
}

// putStaged puts a staged tree in place: undo puts the trees back, done is called once the apply ran.
type putStaged func(e extflow.Env) (undo, done func() error, err error)

// rootRefused: the gate of a root-equivalent tree from outside the release.
func rootRefused(id string) error {
	err := &extflow.RootEquivalentError{ID: id}
	return &Error{Kind: KindRefused, Detail: err.Error(), Err: err}
}

// planDigest "": an unplanned apply (the CLI's --staged) checks no plan.
func applyStaged(ctx context.Context, d Deps, id, planDigest, with string, allowRoot bool, options *box.Object, set []string, put putStaged) (*ConfigApplied, error) {
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	held, release, err := holdAndLock(ctx, d, a)
	if err != nil {
		return nil, err
	}
	defer release()
	env, err := extEnv(ctx, d)
	if err != nil {
		return nil, err
	}
	undo, done, err := put(env)
	if err != nil {
		return nil, Conflict("%v. Plan it again", err)
	}
	putBack := func(err error) error {
		if uerr := undo(); uerr != nil {
			return &Error{Kind: KindFailed, Detail: fmt.Sprintf("%v. The extension's files could not be put back either: %v", err, uerr), Err: err}
		}
		return err
	}
	// planned with the new tree in place: the box reads the catalog again
	b, _, err := planBox(ctx, d)
	if err != nil {
		return nil, putBack(err)
	}
	current, err := readAdminFile(d, a)
	if err != nil {
		return nil, putBack(err)
	}
	// what the plan step planned, written when it differs
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, putBack(err)
	}
	m := v.Cat[id]
	if m != nil && m.Risk(v.Contracts()).Level == ext.RiskRoot && !allowRoot {
		return nil, putBack(rootRefused(id))
	}
	opts := options
	if opts == nil {
		opts = box.NewObject()
	}
	if m != nil {
		if err := extflow.SetOptions(m, opts, set); err != nil {
			return nil, putBack(repoError(err))
		}
	}
	next, err := extflow.WithExtension(current, v.Cat, id, opts)
	if err != nil {
		return nil, putBack(Refused("%s: %v", a.File, err))
	}
	p, err := planStaged(d, b, a, next)
	if err != nil {
		return nil, putBack(err)
	}
	if !p.Valid {
		return nil, putBack(Refused("the configuration is not valid with %s: %s", with, problemWords(p.Problems)))
	}
	if planDigest != "" && changeDigest(p, current) != planDigest {
		return nil, putBack(Conflict("the configuration changed since the plan. Plan it again"))
	}
	res := &ConfigApplied{Plan: p, Restarted: []string{}}
	if !bytes.Equal(next, current) {
		if res.Backup, err = backupAdminFile(d, held, a, current); err != nil {
			return nil, putBack(err)
		}
		if err := held.Write(a.File, next, 0o600); err != nil {
			return nil, putBack(err)
		}
		putBack = func(prev func(error) error) func(error) error {
			return func(err error) error {
				_ = held.Write(a.File, current, 0o600) // nothing was applied: the admin's file as it was
				return prev(err)
			}
		}(putBack)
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
	if err != nil && !b.Started {
		if errors.Is(err, apply.ErrStale) {
			return nil, putBack(Conflict("%v", err))
		}
		return nil, putBack(&Error{Kind: KindFailed, Detail: applyWords(err), Err: err})
	}
	if derr := done(); derr != nil {
		fmt.Fprintf(d.S.Err, "abox: warning: the tree %s had before was not kept, so sudo abox ext update %s --back cannot go back to it: %v\n", id, id, derr)
	}
	if err != nil {
		return res, &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
	}
	res.Applied = true
	return res, nil
}

// updateAuditRef: only a ref git takes, short (a request's other strings are never named).
func updateAuditRef(ref string) (string, bool) {
	if ref == "" || len(ref) > 100 || strings.ContainsAny(ref, " \t") || exttree.CheckRef(ref) != nil {
		return "", false
	}
	return ref, true
}
