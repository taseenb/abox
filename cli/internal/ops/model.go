package ops

import (
	"bytes"
	"context"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The model ops (registered in creds.go): model.show and model.set, a planned edit of the admin's file.

// ModelShowArgs: the harness whose models to show, by its id; none: the default.
type ModelShowArgs struct {
	Harness string `json:"harness,omitempty"`
}

func modelShow(ctx context.Context, d Deps, a ModelShowArgs) (*creds.ModelShow, error) {
	if err := forHarness(ctx, d, a.Harness); err != nil {
		return nil, err
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	w.ForHarness(a.Harness)
	s, err := w.Models()
	return s, credsError(err, "")
}

// Target is default, small, abox or role (with Role); Ref is provider/model[#variant]; Clear is for small, abox and roles
// only. Harness: the harness whose model it is, by its id; none: the default.
type ModelSetArgs struct {
	Harness string `json:"harness,omitempty"`
	Target  string `json:"target"`
	Role    string `json:"role"`
	Ref     string `json:"ref"`
	Clear   bool   `json:"clear"`
	Step    string `json:"step"`
	Digest  string `json:"digest"`
	// SecretFile and NoTest are CLI-only: the web sets a key with provider.login first and never tests here.
	SecretFile string `json:"-"`
	NoTest     bool   `json:"-"`
}

func modelAudit(args any) map[string]any {
	a, ok := args.(ModelSetArgs)
	if !ok || (a.Target != "default" && a.Target != "small" && a.Target != "abox" && (a.Target != "role" || !box.ValidRole(a.Role))) {
		return nil
	}
	out := map[string]any{"target": a.Target, "clear": a.Clear}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	if a.Target == "role" {
		out["role"] = a.Role
	}
	if a.Ref != "" && box.ValidModelRef(a.Ref) {
		out["ref"] = a.Ref
	}
	if box.IsHarness(a.Harness) {
		out["harness"] = a.Harness
	}
	return out
}

// ModelSetFrom reads model set's words as the verb does (and a proposal of abox ask): its words (default,
// small or abox, and a model), --harness's word (an id or an alias), --role and --clear. A wrong one is a usage error
// in the verb's words.
func ModelSetFrom(harnessWord, role string, clear bool, words []string) (ModelSetArgs, error) {
	harness := ""
	if harnessWord != "" {
		id, known := box.HarnessWord(harnessWord)
		if !known {
			return ModelSetArgs{}, flow.Usagef("--harness is one of %s", strings.Join(box.HarnessIDs(), ", "))
		}
		harness = id
	}
	kind, ref := "", ""
	for _, a := range words {
		switch {
		case a == "default" || a == "small" || a == "abox":
			if kind != "" {
				return ModelSetArgs{}, flow.Usagef("model set takes one of default, small or abox")
			}
			kind = a
		case ref != "":
			return ModelSetArgs{}, flow.Usagef("model set takes one model")
		default:
			ref = a
		}
	}
	target := kind
	switch {
	case role != "" && kind != "":
		return ModelSetArgs{}, flow.Usagef("model set takes default, small, abox or --role ROLE, not two of them")
	case role != "" && !box.ValidRole(role):
		return ModelSetArgs{}, flow.Usagef("--role is one of %s", strings.Join(box.Roles, ", "))
	case role != "":
		target = "role"
	case kind == "":
		return ModelSetArgs{}, flow.Usagef("model set needs default, small or abox and a model, such as sudo abox model set default PROVIDER/MODEL")
	}
	return ModelSetArgs{Harness: harness, Target: target, Role: role, Ref: ref, Clear: clear}, nil
}

// KeySealed: the model is set without a key for its provider, and the box cannot use it until provider.login.
type ModelSet struct {
	Target    string      `json:"target"`
	Role      string      `json:"role,omitempty"`
	Ref       string      `json:"ref"`
	Found     *bool       `json:"found"`
	Price     string      `json:"price"`
	KeySealed bool        `json:"key_sealed"`
	Applied   bool        `json:"applied"`
	Plan      *apply.Plan `json:"plan,omitempty"`
	Backup    string      `json:"backup,omitempty"`
}

func modelSet(ctx context.Context, d Deps, a ModelSetArgs) (any, error) {
	kind := a.Target
	switch a.Target {
	case "default", "small", "abox":
		if a.Role != "" {
			return nil, BadRequest("role is for target role only")
		}
	case "role":
		if !box.ValidRole(a.Role) {
			return nil, BadRequest("role is one of %s", strings.Join(box.Roles, ", "))
		}
		kind = creds.RoleKind(a.Role)
	default:
		return nil, BadRequest("target is default, small, abox or role")
	}
	if err := forHarness(ctx, d, a.Harness); err != nil {
		return nil, err
	}
	web := d.Actor.Via == ViaWeb
	if web {
		a.SecretFile, a.NoTest = "", true
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	w.ForHarness(a.Harness)
	switch a.Step {
	case StepPlan:
		if a.Digest != "" {
			return nil, BadRequest("digest is for step apply only")
		}
		return modelPlan(ctx, d, w, kind, a)
	case StepApply:
		if a.Digest == "" {
			return nil, BadRequest("step apply needs the digest of its plan")
		}
	default:
		return nil, BadRequest("step is plan or apply")
	}
	admin, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	res := &ModelSet{Target: a.Target, Role: a.Role}
	// the admin's file is written under its adminfiles lock (a terminal's `config edit` holds it)
	held, err := holdAdminFile(ctx, d, admin)
	if err != nil {
		return nil, err
	}
	defer held.Release()
	err = locked(ctx, d, w, func() error {
		p, before, _, perr := modelPlanned(ctx, d, w, kind, a, true)
		if perr != nil {
			return perr
		}
		if !p.Valid {
			return Refused("the configuration is not valid: %s", problemWords(p.Problems))
		}
		if now := changeDigest(p, before); now != a.Digest {
			return stalePlan(p, now)
		}
		res.Plan = p
		if res.Backup, perr = backupAdminFile(d, held, admin, before); perr != nil {
			return perr
		}
		perr = w.SetModel(kind, a.Ref, creds.ModelRequest{Clear: a.Clear, SecretFile: a.SecretFile, NoTest: a.NoTest})
		if ran, _ := w.Applied(); perr != nil && !ran {
			// nothing was applied (a key refused at login): restore the admin's file
			if now, rerr := readAdminFile(d, admin); rerr == nil && !bytes.Equal(now, before) {
				_ = held.Write(admin.File, before, 0o600)
			}
		}
		return perr
	})
	if err == nil && !a.Clear {
		res.Ref = a.Ref
		info := w.LookupModel(a.Ref)
		res.Found, res.Price = info.Found, info.PriceText()
		if id, _ := box.SplitModelRef(a.Ref); box.ValidProviderID(id) {
			res.KeySealed = w.Store().Has(w.CredName(id))
		}
	}
	_, res.Applied = w.Applied()
	return res, credsError(err, "")
}

func modelPlan(ctx context.Context, d Deps, w *creds.World, kind string, a ModelSetArgs) (*Planned, error) {
	p, before, after, err := modelPlanned(ctx, d, w, kind, a, false)
	if err != nil {
		return nil, err
	}
	// a key given changes the box's secret, not the file: only a plan without one changes nothing, and
	// only when nothing waits to deploy
	res := &Planned{Plan: p, Unchanged: a.SecretFile == "" && sameDoc(after, before) && !p.Deploys()}
	if p.Valid {
		res.Digest = changeDigest(p, before)
	}
	return res, nil
}

func modelPlanned(ctx context.Context, d Deps, w *creds.World, kind string, a ModelSetArgs, unsaid bool) (*apply.Plan, []byte, []byte, error) {
	file, before, after, err := w.ModelEdit(kind, a.Ref, a.Clear, unsaid)
	if err != nil {
		return nil, nil, nil, credsError(err, "")
	}
	// the box's own lines (its no-model warning) are the world's, said when it opened
	quiet := d
	quiet.Env = quietEnv(d.env())
	b, _, err := planBox(ctx, quiet)
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := planStaged(d, b, sys.Admin{File: file}, after)
	if err != nil {
		return nil, nil, nil, err
	}
	return p, before, after, nil
}
