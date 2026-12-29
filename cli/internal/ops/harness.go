package ops

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The default harness: harness.show reads it with the release's harnesses, harness.default sets it, a
// planned edit of the admin's file (the root harness) as ext.add's.

func init() {
	register(
		&Op{Name: "harness.show", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(harnessShow)},
		&Op{Name: "harness.default", Write: true, Root: true, Plan: true, Proposed: true, Timeout: configTimeout, Decode: strict[HarnessDefaultArgs],
			Run: typed(harnessDefault), AuditArgs: harnessDefaultAudit},
	)
}

// HarnessShow: the configuration's default harness ("": none) and the release's harnesses, each with its name, whether
// the admin's file holds it (installed) and whether it is the default.
type HarnessShow struct {
	Default   string         `json:"default"`
	Harnesses []HarnessEntry `json:"harnesses"`
}

type HarnessEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Default   bool   `json:"default"`
	// Model: an installed harness's default model in the admin's file ("": none, so it runs nothing)
	Model string `json:"model,omitempty"`
}

// ModelOf: harness id's default model in the admin's file, "" none.
func (s *HarnessShow) ModelOf(id string) string {
	for _, h := range s.Harnesses {
		if h.ID == id {
			return h.Model
		}
	}
	return ""
}

// Installed: whether the admin's file holds the harness id.
func (s *HarnessShow) Installed(id string) bool {
	for _, h := range s.Harnesses {
		if h.ID == id {
			return h.Installed
		}
	}
	return false
}

// NameOf: the harness's name and its id in brackets, "Name (id)"; the id alone when it has no other name.
func (s *HarnessShow) NameOf(id string) string {
	for _, h := range s.Harnesses {
		if h.ID == id && h.Name != "" && h.Name != id {
			return h.Name + " (" + id + ")"
		}
	}
	return id
}

func harnessShow(ctx context.Context, d Deps, _ NoArgs) (*HarnessShow, error) {
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	res := &HarnessShow{Harnesses: []HarnessEntry{}}
	doc, err := adminDocOf(d, v)
	if err != nil {
		return nil, err
	}
	res.Default = box.HarnessIn(doc)
	cfg := box.ConfigFrom(doc)
	for _, id := range box.HarnessIDs() {
		h := HarnessEntry{ID: id, Name: id, Installed: v.Config[id], Default: id == res.Default}
		if h.Installed {
			h.Model = cfg.ForHarness(id).Models.Default
		}
		if m := v.Cat[id]; m != nil && m.Name != "" {
			h.Name = m.Name
		}
		res.Harnesses = append(res.Harnesses, h)
	}
	return res, nil
}

// HarnessDefaultArgs: the harness to make the default, by its id.
type HarnessDefaultArgs struct {
	ID     string `json:"id"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func harnessDefaultAudit(args any) map[string]any {
	a, ok := args.(HarnessDefaultArgs)
	if !ok || !box.IsHarness(a.ID) {
		return nil
	}
	out := map[string]any{"id": a.ID}
	if a.Step == StepPlan || a.Step == StepApply {
		out["step"] = a.Step
	}
	return out
}

// harnessDefault names args.ID the default: a release harness the admin's file holds (one it does not hold is refused,
// naming its ext add). Changing the default removes nothing.
func harnessDefault(ctx context.Context, d Deps, args HarnessDefaultArgs) (any, error) {
	if !box.IsHarness(args.ID) {
		return nil, BadRequest("id is a harness's id (%s)", strings.Join(box.HarnessIDs(), " or "))
	}
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	if v.File == "" {
		return nil, &Error{Kind: KindFailed, Detail: "cannot determine the admin account"}
	}
	if !v.Config[args.ID] {
		return nil, NotInstalled(args.ID)
	}
	if doc, err := adminDocOf(d, v); err != nil {
		return nil, err
	} else if box.HarnessIn(doc) != args.ID && box.ConfigFrom(doc).ForHarness(args.ID).Models.Default == "" {
		return nil, NoModel(args.ID)
	}
	return planned(ctx, d, args.Step, args.Digest, docEdit(v.File, func(doc any) error {
		exts, err := extensionsOf(doc, v.File)
		if err != nil {
			return err
		}
		if _, there := exts.Get(args.ID); !there {
			return NotInstalled(args.ID)
		}
		box.EditConfig(doc).SetHarness(args.ID)
		return nil
	}))
}

// namedHarness refuses removing harness id while a repository or project names it, naming the command that clears
// that one's own harness (its runs then start on its project's, else the default).
func namedHarness(c *box.Config, id string) error {
	for _, r := range c.Repos {
		if r.Harness == id {
			return Refused("%s runs on %s. Run sudo abox repos set %s --harness '' first, then remove %s", r.Slug, id, r.Slug, id)
		}
	}
	for _, p := range c.Projects {
		if p.Harness == id {
			return Refused("The project %s runs on %s. Run sudo abox project set %s --harness '' first, then remove %s",
				p.Name, id, p.Name, id)
		}
	}
	return nil
}

// NotInstalled: the refusal of a harness the admin's file does not hold, naming its ext add.
func NotInstalled(id string) error {
	return Refused("%s is not installed. Run sudo abox ext add %s", id, id)
}

// NoModel: the refusal to make a harness with no default model the default: it would run nothing.
func NoModel(id string) error {
	return &Error{Kind: KindRefused, Detail: fmt.Sprintf("%s has no model, so the runs that name no harness would run nothing. "+
		"Run sudo abox model set --harness %s default PROVIDER/MODEL first", id, id),
		Hint: "Choose its default model on the Models page first."}
}

// forHarness checks a model op's harness argument: none is the default; another must be a release harness
// the admin's file holds, else it is refused naming its ext add. The model verbs and the catalog then act on its models.
func forHarness(ctx context.Context, d Deps, id string) error {
	if id == "" {
		return nil
	}
	if !box.IsHarness(id) {
		return BadRequest("harness is a harness's id (%s)", strings.Join(box.HarnessIDs(), " or "))
	}
	v, _, err := extView(ctx, d)
	if err != nil {
		return err
	}
	if !v.Config[id] {
		return NotInstalled(id)
	}
	return nil
}

// addModelArg checks ext.add's model: none, or a model reference for a harness.
func addModelArg(id, ref string) error {
	switch {
	case ref == "":
		return nil
	case !box.IsHarness(id):
		return BadRequest("model is for a harness (%s), and %s is not one", strings.Join(box.HarnessIDs(), " or "), id)
	case !box.ModelRefOK(ref):
		return BadRequest("model is provider/model or provider/model#variant")
	}
	return nil
}

// modelWarnings: ext.add's plan of a harness given a model (args.Model, else its options' models.default, as the web's
// add and the Review give it, else --set's), the harness not in the file yet (configured), looks the model up on its
// catalog, as the CLI's --model does: one it lacks is kept, with a warning.
func modelWarnings(ctx context.Context, d Deps, res any, err error, args ExtAddArgs, configured bool) {
	ref := cmp.Or(args.Model, optionsModel(args.Options), SetModel(args.Set))
	if p, ok := res.(*Planned); ok && err == nil && ref != "" && box.IsHarness(args.ID) && !configured {
		p.Warnings = append(p.Warnings, harnessModelWarnings(ctx, d, args.ID, ref)...)
	}
}

// optionsModel: the default model a harness's options give (models.default), "" without one.
func optionsModel(options json.RawMessage) string {
	var o struct {
		Models struct {
			Default string `json:"default"`
		} `json:"models"`
	}
	if json.Unmarshal(options, &o) != nil {
		return ""
	}
	return o.Models.Default
}

// SetModel: the default model the CLI's --set gives (models.default=REF), "" without one.
func SetModel(set []string) string {
	for _, kv := range set {
		if ref, ok := strings.CutPrefix(kv, "models.default="); ok {
			return ref
		}
	}
	return ""
}

// harnessModelWarnings: why harness id's catalog lacks model ref, as box.ModelMissing says it, with how to set another;
// none when the catalog has it or cannot tell (the box checks it when it starts). The box's own lines stay unsaid.
func harnessModelWarnings(ctx context.Context, d Deps, id, ref string) []string {
	quiet := d
	quiet.Env = quietEnv(d.env())
	b, _, err := planBox(ctx, quiet)
	if err != nil {
		return nil
	}
	why, _ := box.ModelMissing(b.ProviderConfig().ForHarness(id), b.CatalogOf(id), ref)
	if why == "" {
		return nil
	}
	return []string{fmt.Sprintf("%s. It is set anyway; set another with abox model set --harness %s default PROVIDER/MODEL", why, id)}
}

// adminDocOf: the admin's file's document (nil: no file, or one that does not parse).
func adminDocOf(d Deps, v *extflow.View) (any, error) {
	if v.File == "" {
		return nil, nil
	}
	data, err := readAdminFile(d, sys.Admin{File: v.File})
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, nil
	}
	return doc, nil
}

// harnessRemovable: ext.remove's guards for a harness the admin's file holds. The default is not removed
// while another harness is installed: that one is made the default first. A repository or project that names the
// harness keeps it (its own harness is cleared first). A run in flight or waiting for a slot refuses removing
// the default (runs use it), one on another harness removing that one, and an open session of the harness removing it
// (engine.HarnessHeld, which every apply that drops the harness asks again). The last harness may go: the box is then
// bare.
func harnessRemovable(ctx context.Context, d Deps, v *extflow.View, id string) error {
	doc, err := adminDocOf(d, v)
	if err != nil {
		return err
	}
	def := box.HarnessIn(doc)
	if id == def {
		for _, other := range box.HarnessIDs() {
			if other != id && v.Config[other] {
				return Refused("Runs that name no harness use %s. Run sudo abox harness default %s first, then remove %s", id, other, id)
			}
		}
	}
	if err := namedHarness(box.ConfigFrom(doc), id); err != nil {
		return err
	}
	if why := engine.HarnessHeld(ctx, d.S.Runner, d.P, id, id == def, "remove "+id); why != "" {
		return Refused("%s", why)
	}
	return nil
}
