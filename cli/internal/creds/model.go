package creds

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Model struct {
	Kind   string `json:"kind"` // default | small | abox | role NAME
	Ref    string `json:"ref"`
	Sealed bool   `json:"key_sealed"`
	// SignIn: no key is sealed and the harness runs the provider on its own sign-in (status's "sign-in")
	SignIn   bool     `json:"sign_in,omitempty"`
	Found    *bool    `json:"found"` // null: could not be checked
	Price    string   `json:"price"`
	Input    any      `json:"input,omitempty"`
	Output   any      `json:"output,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	Variants []string `json:"variants,omitempty"`
	Context  any      `json:"context,omitempty"`
}

type ModelShow struct {
	Models     []Model `json:"models"`
	HasDefault bool    `json:"has_default"`
	HasSmall   bool    `json:"has_small"`
	// CostNotice: one sentence per installed extension with a model: what they spend is not counted.
	CostNotice string `json:"cost_notice,omitempty"`
	// Harness: the harness by its manifest's name (the model view's header); "" when it cannot be told.
	Harness string `json:"harness,omitempty"`
	// HarnessID: the harness whose models these are, by its id ("" with no harness); Default: it is the box's default.
	HarnessID string `json:"harness_id,omitempty"`
	Default   bool   `json:"default,omitempty"`
}

// HarnessName: the world's harness by its manifest's name, "" when it cannot be told.
func (w *World) HarnessName() string {
	m := apply.ActiveHarnessManifest(w.e.FS, w.p)
	if w.harness != "" {
		m = apply.HarnessManifest(w.e.FS, w.p, w.harness)
	}
	if m != nil {
		return m.Name
	}
	return ""
}

func (w *World) Models() (*ModelShow, error) {
	cfg, err := w.deployed()
	if err != nil {
		return nil, err
	}
	keys := w.keys()
	s := &ModelShow{Models: []Model{}}
	for _, c := range cfg.ModelsConfigured() {
		id, _ := box.SplitModelRef(c.Ref)
		info := box.LookupModel(cfg, w.cat(), c.Ref)
		m := Model{Kind: c.Kind, Ref: c.Ref, Sealed: box.ValidProviderID(id) && keys.HasKey(id), Found: info.Found,
			Price: info.PriceText(), Notes: info.Notes(c.Ref), Context: info.Context}
		m.SignIn = !m.Sealed && cfg.SignIn(id)
		if info.Priced {
			m.Input, m.Output = info.Input, info.Output
		}
		vc := box.CheckVariant(cfg, w.cat(), c.Ref, info)
		m.Variants = info.Variants
		if vc.Variants != nil {
			m.Variants = vc.Variants
		}
		if vc.Problem != "" {
			m.Notes = append(m.Notes, "warning: "+vc.Problem)
		}
		s.Models = append(s.Models, m)
		s.HasDefault = s.HasDefault || c.Kind == "default"
		s.HasSmall = s.HasSmall || c.Kind == "small"
	}
	slices.SortStableFunc(s.Models, func(a, b Model) int { return kindRank(a.Kind) - kindRank(b.Kind) })
	var notices []string
	for _, c := range w.ab.ModelCosts() {
		notices = append(notices, c.Notice)
	}
	s.CostNotice = strings.Join(notices, " ")
	s.Harness, s.HarnessID, s.Default = w.HarnessName(), cfg.Harness, cfg.Harness != "" && w.harness == ""
	return s, nil
}

type ModelRequest struct {
	Clear      bool
	SecretFile string
	NoTest     bool
}

func RoleKind(role string) string { return "role " + role }

// kindRank: a model's place in model show and the picker: default, small, abox, then box.Roles' order, then any other
// role.
func kindRank(kind string) int {
	switch kind {
	case "default":
		return 0
	case "small":
		return 1
	case "abox":
		return 2
	}
	if i := slices.Index(box.Roles, roleOf(kind)); i >= 0 {
		return 3 + i
	}
	return 3 + len(box.Roles)
}

func roleOf(kind string) string { return strings.TrimPrefix(kind, "role ") }

func (w *World) SetModel(kind, ref string, r ModelRequest) error {
	if err := modelWords(kind, ref, r.Clear); err != nil {
		return err
	}
	if _, _, data, err := w.adminConfig(); err == nil {
		if err := noModelPlace(data, w.harness); err != nil {
			return err // before any test of the model: it has no place
		}
	}
	if r.Clear {
		if err := w.writeModel(kind, ""); err != nil {
			return err
		}
		w.sayChange(kind, "")
		w.applyConfig()
		return nil
	}
	return w.setModel(kind, ref, &r)
}

// sayChange: a converted command's line for the change (flow.Env.Progress), "default → provider/model #variant  $4 in /
// $20 out per 1M"; nothing without one (the lines said it).
func (w *World) sayChange(kind, ref string) {
	p := w.e.Progress
	if p == nil {
		return
	}
	role := roleOf(kind)
	switch {
	case ref == "" && kind == "small":
		p.Say("small cleared · session titles use the default model")
		return
	case ref == "" && kind == "abox":
		p.Say("abox cleared · abox ask uses the default model")
		return
	case ref == "":
		p.Say(role + " cleared · its agents use the default model")
		return
	}
	line := role + " → " + box.StripVariant(ref)
	if _, _, variant, _ := box.ParseModelRef(ref); variant != "" {
		line += " #" + variant
	}
	p.Say(line + "  " + strings.TrimSuffix(w.LookupModel(ref).PriceText(), " tokens"))
}

func modelWords(kind, ref string, clear bool) error {
	role := ""
	if strings.HasPrefix(kind, "role ") {
		if role = roleOf(kind); !box.ValidRole(role) {
			return flow.Usagef("--role is one of %s", strings.Join(box.Roles, ", "))
		}
	}
	if clear {
		if kind != "small" && kind != "abox" && role == "" {
			return errors.New("only the small model, the abox model and a role's model can be cleared. Run sudo abox model set default <provider/model> to replace the default model")
		}
		if ref != "" {
			return flow.Usagef("--clear takes no model")
		}
		return nil
	}
	if ref == "" {
		if role != "" {
			return flow.Usagef("model set --role %s needs a model, PROVIDER/MODEL", role)
		}
		return flow.Usagef("model set %s needs a model, PROVIDER/MODEL", kind)
	}
	if !box.ValidModelRef(ref) {
		// a value with `#` is told the variant's form; others keep the recorded words
		if strings.Contains(ref, "#") {
			return fmt.Errorf("'%s' is not a model reference. Use provider/model or provider/model#variant, with the provider's id from the catalog", ref)
		}
		return fmt.Errorf("'%s' is not a model reference. Use provider/model, with the provider's id from the catalog", ref)
	}
	return nil
}

// ModelEdit: what SetModel would write; quiet leaves the checks' lines to the caller's apply.
func (w *World) ModelEdit(kind, ref string, clear, quiet bool) (file string, before, after []byte, err error) {
	if err := modelWords(kind, ref, clear); err != nil {
		return "", nil, nil, err
	}
	a, _, data, err := w.adminConfig()
	if err != nil {
		return "", nil, nil, err
	}
	if err := noModelPlace(data, w.harness); err != nil {
		return "", nil, nil, err // before any test of the model: it has no place
	}
	if !clear {
		check := w
		if quiet {
			check = w.muted()
		}
		if err := check.checkModel(w.config(), ref); err != nil {
			return "", nil, nil, err
		}
	}
	out, _, err := editModel(data, a.File, w.harness, kind, ref, w.e.Err)
	if err != nil {
		return "", nil, nil, err
	}
	return a.File, data, out, nil
}

func (w *World) muted() *World {
	q, e := *w, *w.e
	e.Out, e.Err, e.TermOut, e.TermErr = io.Discard, io.Discard, io.Discard, io.Discard
	e.Progress = nil
	q.e = &e
	return &q
}

func (w *World) setModel(kind, ref string, r *ModelRequest) error {
	id, _ := box.SplitModelRef(ref)
	if err := w.checkModel(w.config(), ref); err != nil {
		return err
	}
	if err := w.writeModel(kind, ref); err != nil {
		return err
	}
	w.sayChange(kind, ref)
	switch {
	case w.keys().HasKey(id):
		w.applyConfig()
		// a good key may lack balance for this model: one test request warns here, before the first blocked run
		if !r.NoTest && r.SecretFile == "" {
			if ok, err := w.testProviders(id); err != nil || !ok {
				w.warn("provider %s failed its test (above). The model is set, but check the key and the model id. Run sudo abox provider test %s", id, id)
			}
		}
	case r.SecretFile == "" && w.config().SignIn(id):
		// a sealed key wins over a sign-in: asking for one here would move the box to per-token billing
		w.applyConfig()
		w.info("provider %s needs no key, because it runs on the harness's sign-in", id)
	case r.SecretFile != "" || w.src != nil || sys.PromptAvailable(w.e.Getenv, w.e.Prompt):
		// the key is tested on the model being set: in the admin's configuration, not yet deployed
		o := loginOptions{secretFile: r.SecretFile, test: !r.NoTest}
		if a, err := w.e.Admin(w.ctx, w.p); err == nil {
			if admin, ok := apply.ConfigAt(w.e.FS, a.File); ok {
				o.models = admin.ForHarness(w.harness)
			}
		}
		return w.login(id, o)
	default:
		w.applyConfig()
		w.warn("provider %s has no key yet, so the box cannot use %s. Run sudo abox provider login %s", id, ref, id)
	}
	return nil
}

// checkModel: the variant, the catalog's word (not found refuses, not checked warns), the provider's key.
func (w *World) checkModel(cfg *box.Config, ref string) error {
	id, _ := box.SplitModelRef(ref)
	info := box.LookupModel(cfg, w.cat(), ref)
	if info.Found != nil && *info.Found {
		if err := w.checkVariant(cfg, ref, info, ""); err != nil {
			return err
		}
	}
	switch {
	case info.Found == nil:
		w.warn("%s could not be checked against the harness's catalog. Is the harness installed? The box checks it when the server starts", ref)
	case *info.Found:
		w.info("%s: %s", ref, info.PriceText())
	default:
		return errors.New(info.NotFoundText(ref))
	}
	for _, n := range info.Notes(ref) {
		w.warn("%s", strings.TrimPrefix(n, "warning: "))
	}
	_, err := box.ProviderEnvNames(cfg, w.cat(), id)
	return err
}

func (w *World) checkVariant(cfg *box.Config, ref string, info box.ModelInfo, what string) error {
	vc := box.CheckVariant(cfg, w.cat(), ref, info)
	if vc.Problem != "" {
		return errors.New(vc.Problem)
	}
	if vc.Unchecked && info.Found != nil {
		_, _, variant, _ := box.ParseModelRef(ref)
		said := fmt.Sprintf("%svariant %s of %s could not be checked against the harness's catalog. The box checks it when the server starts",
			prefixed(what), variant, box.StripVariant(ref))
		if w.e.Progress != nil {
			w.e.Progress.Warn(said) // a converted command shows it: the variant may still be refused
		} else {
			w.info("%s", said)
		}
	}
	return nil
}

func prefixed(what string) string {
	if what == "" {
		return ""
	}
	return what + ": "
}

// writeModel edits the admin's configuration in place (owner and mode kept).
func (w *World) writeModel(kind, ref string) error {
	a, st, data, err := w.adminConfig()
	if err != nil {
		return err
	}
	out, key, err := editModel(data, a.File, w.harness, kind, ref, w.e.Err)
	if err != nil {
		return err
	}
	uid, gid := -1, -1
	if u, g, ok := sys.FileOwner(st); ok {
		uid, gid = u, g
	}
	if err := w.e.FS.WriteFileAs(a.File, out, st.Mode().Perm(), uid, gid); err != nil {
		return fmt.Errorf("could not edit %s: %w", a.File, err)
	}
	shown := ref
	if shown == "" {
		shown = "(cleared)"
	}
	w.info("%s: %s.%s = %s", a.File, box.ModelsKeyOf(w.modelsHarness(out)), key, shown)
	return nil
}

// modelsHarness: the harness whose models the world edits in the admin's file data ("" none: no place for a model).
func (w *World) modelsHarness(data []byte) string {
	return box.EditConfig(mustDoc(data)).OfHarness(w.harness).ModelsHarness()
}

// noModelPlace: why harness's models ("" the default's) have no place in the admin's file data, nil when they have one:
// with no harness, the harnesses to add; a harness the file does not hold, its ext add.
func noModelPlace(data []byte, harness string) error {
	switch {
	case box.EditConfig(mustDoc(data)).OfHarness(harness).ModelsHarness() != "":
		return nil
	case harness != "":
		return fmt.Errorf("%s is not installed. Run sudo abox ext add %s", harness, harness)
	}
	return box.NoHarnessModel()
}

func (w *World) adminConfig() (sys.Admin, fs.FileInfo, []byte, error) {
	a, err := w.e.Admin(w.ctx, w.p)
	if err != nil {
		return sys.Admin{}, nil, nil, errors.New("could not find the admin configuration (~/.abox/config.json). Run the command with sudo from the admin account")
	}
	st, err := w.e.FS.Stat(a.File)
	if err != nil || !st.Mode().IsRegular() {
		return sys.Admin{}, nil, nil, errors.New("could not find the admin configuration (~/.abox/config.json). Run the command with sudo from the admin account")
	}
	data, err := w.e.FS.ReadFile(a.File)
	if err != nil {
		return sys.Admin{}, nil, nil, fmt.Errorf("could not edit %s", a.File)
	}
	return a, st, data, nil
}

// editModel: data with harness's model of kind set to ref ("" the default harness's; a harness data does not hold has
// no place for one).
func editModel(data []byte, file, harness, kind, ref string, errOut io.Writer) ([]byte, string, error) {
	doc, err := box.ParseDoc(data)
	cfg := box.EditConfig(doc).OfHarness(harness)
	if err != nil || !cfg.IsObject() {
		return nil, "", fmt.Errorf("could not edit %s", file)
	}
	if err := noModelPlace(data, harness); err != nil {
		return nil, "", err
	}
	var key string
	var edited bool
	switch role, isRole := strings.CutPrefix(kind, "role "); {
	case kind == "small":
		key, edited = "small", cfg.SetSmallModel(ref)
	case kind == "abox":
		key, edited = "abox", cfg.SetAboxModel(ref)
	case isRole && ref == "":
		key, edited = "roles."+role, cfg.DropRole(role)
	case isRole:
		key, edited = "roles."+role, cfg.SetRole(role, ref)
	default:
		key, edited = "default", cfg.SetModel(ref)
	}
	if !edited {
		return nil, "", fmt.Errorf("could not edit %s", file)
	}
	out := cfg.Bytes()
	if _, bad := box.CheckConfig(file, out); bad != nil {
		fmt.Fprintln(errOut, strings.Join(bad, "\n"))
		return nil, "", errors.New("the configuration would not be valid with that model, so nothing was changed")
	}
	return out, key, nil
}

// mustDoc: data's document, nil when it does not parse (HarnessIn then names none).
func mustDoc(data []byte) any {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil
	}
	return doc
}
