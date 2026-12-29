package ops

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/exttree"
)

// ext.stage: plan parses a public git URL (never a path, file:// or ssh), clones with no credential and answers the
// consent; apply installs that staged tree and only that. The CLI stages a folder, a zip or a client's tree too.

type ExtStageArgs struct {
	URL string `json:"url"`
	Ref string `json:"ref"`
	// Path: the repository's folder that holds the extension (none: its root).
	Path string `json:"path"`
	// Options: the manifest's option values (a JSON object, as ext.add's), at the plan and the apply alike.
	Options json.RawMessage `json:"options"`
	ID      string          `json:"id"`
	Step    string          `json:"step"`
	Digest  string          `json:"digest"`
	// AllowRootEquivalent: the apply's consent to a root-equivalent tree (its id entered on the page).
	AllowRootEquivalent bool `json:"allow_root_equivalent"`
	// The CLI's own, in process only.
	From string      `json:"-"`
	In   io.Reader   `json:"-"`
	Sent *ext.Source `json:"-"`
	For  string      `json:"-"`
	Set  []string    `json:"-"`
	// Unplanned: the CLI's --staged (consent given on a client); the digest is the tree's alone.
	Unplanned bool `json:"-"`
}

type ExtStagePlan struct {
	Consent *extflow.Consent `json:"consent,omitempty"`
	Digest  string           `json:"digest"`
}

const maxStageURL = 2048

func extStage(ctx context.Context, d Deps, args ExtStageArgs) (any, error) {
	opts, err := optionsArg(args.Options)
	switch {
	case err != nil:
		return nil, err
	case opts != nil && len(args.Set) > 0:
		return nil, BadRequest("options or set, not both")
	}
	switch args.Step {
	case StepPlan:
		switch {
		case args.Digest != "":
			return nil, BadRequest("digest is for step apply only")
		case args.ID != "":
			return nil, BadRequest("id is for step apply only. The manifest at the URL names the extension")
		case args.Path != "" && exttree.CheckPath(args.Path) != nil:
			return nil, BadRequest("path: %s", strings.TrimPrefix(exttree.CheckPath(args.Path).Error(), "--path "))
		}
		from := args.From
		if from == "" {
			g, err := stageSource(args.URL, args.Ref)
			if err != nil {
				return nil, err
			}
			from = g.String()
		}
		c, err := stagePlan(ctx, d, extflow.StageRequest{From: from, Path: args.Path, In: args.In, Sent: args.Sent, For: args.For, Set: args.Set, Options: opts})
		if err != nil {
			return nil, err
		}
		return &ExtStagePlan{Consent: c.Consent, Digest: c.Digest}, nil
	case StepApply:
		switch {
		case args.URL != "" || args.Ref != "" || args.Path != "":
			return nil, BadRequest("url and ref are for step plan only. The apply installs what its plan staged")
		case !validExtID(args.ID):
			return nil, BadRequest("id must be the id of the extension that its plan staged. An id has lower-case letters, digits and hyphens")
		}
		hex, planDigest, err := stagedDigest(args.Digest, args.Unplanned)
		if err != nil {
			return nil, err
		}
		id := args.ID
		return applyStaged(ctx, d, id, planDigest, id, args.AllowRootEquivalent, opts, args.Set, func(e extflow.Env) (undo, done func() error, err error) {
			in, err := extflow.InstallStaged(ctx, e, id, hex)
			if err != nil {
				return nil, nil, err
			}
			return func() error { return in.PutBack(nil) }, func() error { return nil }, nil
		})
	}
	return nil, BadRequest("step is plan or apply")
}

// stagePlan stages req and answers its consent, with the digest its apply takes when its plan is valid.
func stagePlan(ctx context.Context, d Deps, req extflow.StageRequest) (*ExtStagePlan, error) {
	env, err := extEnv(ctx, d)
	if err != nil {
		return nil, err
	}
	req.Via = d.Actor.Via
	c, err := extflow.Stage(ctx, env, req)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	res := &ExtStagePlan{Consent: c}
	if !c.OK || c.Unchanged || c.Plan == nil || !c.Plan.Valid {
		return res, nil
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	current, err := readAdminFile(d, a)
	if err != nil {
		return nil, err
	}
	res.Digest = c.Digest + ":" + changeDigest(c.Plan, current)
	return res, nil
}

var treeDigest = regexp.MustCompile(`^sha256:([0-9a-f]{64})$`)

// stagedDigest splits sha256:TREE:PLAN; unplanned takes sha256:TREE and checks no plan.
func stagedDigest(digest string, unplanned bool) (hex, plan string, err error) {
	if match := updateDigest.FindStringSubmatch(digest); match != nil {
		return match[1], match[2], nil
	}
	if match := treeDigest.FindStringSubmatch(digest); match != nil && unplanned {
		return match[1], "", nil
	}
	return "", "", BadRequest("step apply needs the digest of its plan")
}

// A refusal says why without the URL (an audit line never holds one).
func stageSource(raw, ref string) (exttree.GitSource, error) {
	switch {
	case raw == "":
		return exttree.GitSource{}, BadRequest("the URL must name a public git repository, like https://HOST/OWNER/REPO[@REF]")
	case len(raw) > maxStageURL:
		return exttree.GitSource{}, BadRequest("the URL is longer than %d bytes", maxStageURL)
	}
	parse := func(s string) (exttree.GitSource, error) {
		g, err := exttree.ParseGit(s)
		if err != nil {
			return exttree.GitSource{}, BadRequest("the URL: %s", strings.TrimPrefix(err.Error(), s+": "))
		}
		return g, nil
	}
	g, err := parse(raw)
	if err != nil || ref == "" {
		return g, err
	}
	if g.Ref != "" {
		return exttree.GitSource{}, BadRequest("the ref is the URL's @REF or ref, not both")
	}
	return parse(raw + "@" + ref)
}

var hostPattern = regexp.MustCompile(`^[a-z0-9.:\[\]-]{1,255}$`)

func stageAudit(a ExtStageArgs) map[string]any {
	out := map[string]any{"step": a.Step}
	switch a.Step {
	case StepPlan:
		g, err := stageSource(a.URL, a.Ref)
		if err != nil {
			break
		}
		if u, err := url.Parse(g.URL); err == nil && hostPattern.MatchString(strings.ToLower(u.Host)) {
			out["host"] = strings.ToLower(u.Host)
		}
		if ref, ok := updateAuditRef(g.Ref); ok {
			out["ref"] = ref
		}
	case StepApply:
		out["id"] = a.ID
		if match := updateDigest.FindStringSubmatch(a.Digest); match != nil {
			out["tree"] = "sha256:" + match[1]
		}
	}
	return out
}
