package life

import (
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// seedModels takes the models of --model and --small-model, or the harness's own given as options, which win: the
// install asks for none of them.
func (in *Install) seedModels() {
	o := in.Opts
	in.seedModel, in.seedSmall = o.Model, o.SmallModel
	for _, opt := range o.Options {
		switch {
		case opt.ID != o.Harness:
		case opt.Key == "models.default":
			in.seedModel = opt.Value
		case opt.Key == "models.small":
			in.seedSmall = opt.Value
		}
	}
}

// badModel: the refusal of value, given with flag, which is no model reference.
func badModel(flag, value string) error {
	if strings.Contains(value, "#") {
		return fmt.Errorf("%s must be provider/model or provider/model#variant, got '%s'", flag, value)
	}
	return fmt.Errorf("%s must be provider/model, got '%s'", flag, value)
}

// adds: --ext's, --harness's and the release's default extensions, with what each requires. A harness the install takes
// with no --harness (asked, the box's or the release's default) is not known yet.
func (in *Install) adds(cat ext.Catalog) []string {
	ids := append(in.Opts.exts(), in.Opts.Harness) // "" and none are not in the catalog
	if installs, problems := apply.Installs(in.S.FS, in.Src, cat); problems == nil && !in.Opts.NoDefaults {
		for _, id := range cat.IDs() {
			if installs.Default(id) {
				ids = append(ids, id)
			}
		}
	}
	var want []string
	var add func(id string)
	add = func(id string) {
		if cat[id] == nil {
			return
		}
		for _, r := range cat[id].Requires {
			add(r)
		}
		if !slices.Contains(want, id) {
			want = append(want, id)
		}
	}
	for _, id := range ids {
		add(id)
	}
	return want
}

// addedOptions: the extensions that the install adds, each with the options it will have: the admin's kept entry's, else
// --option's, over the defaults.
func (in *Install) addedOptions() map[string]map[string]any {
	cat, _ := apply.Catalog(in.session().FS, in.Src, in.p)
	kept, _ := apply.ConfigAt(in.S.FS, in.keptAdminConfig())
	out := map[string]map[string]any{}
	for _, id := range in.adds(cat) {
		cfg := kept
		if kept.Extension(id) == nil {
			opts := box.NewObject()
			for _, o := range in.Opts.Options {
				if o.ID == id {
					_ = ext.SetOption(cat[id], opts, o.Key, o.Value) // checkGiven refused a bad one
				}
			}
			cfg = &box.Config{Extensions: []box.Named[any]{{ID: id, Value: opts}}}
		}
		out[id] = ext.ConfiguredOptions(cat[id], cfg)
	}
	return out
}

// setOptions sets --option's of extension m on opts.
func (a *AdminConfig) setOptions(m *ext.Manifest, opts *box.Object) error {
	for _, o := range a.Options {
		if o.ID != m.ID {
			continue
		}
		if err := ext.SetOption(m, opts, o.Key, o.Value); err != nil {
			return fmt.Errorf("--option %s.%s: %v", o.ID, o.Key, err)
		}
	}
	return nil
}

// keptOptions refuses, before any step, an --option of an extension that the admin's kept configuration holds with another
// value: the install never changes an entry that is there. The same value is no change, so a failed install runs again.
func (in *Install) keptOptions() error {
	file := in.keptAdminConfig()
	if len(in.Opts.Options) == 0 || !fileIn(in.S.FS, file) {
		return nil
	}
	data, err := in.S.FS.ReadFile(file)
	if err != nil {
		return err
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil // the configuration's step says what is wrong with it
	}
	cat, _ := apply.Catalog(in.session().FS, in.Src, in.p)
	for _, o := range in.Opts.Options {
		entry, _ := box.EditConfig(doc).ExtensionEntry(o.ID)
		opts, there := entry.(*box.Object)
		if !there || cat[o.ID] == nil {
			continue
		}
		before := string(box.Format(opts))
		if err := ext.SetOption(cat[o.ID], opts, o.Key, o.Value); err != nil {
			return fmt.Errorf("--option %s.%s: %v", o.ID, o.Key, err)
		}
		if string(box.Format(opts)) != before {
			return fmt.Errorf("--option %s.%s: %s already has the extension %s, and the install does not change its options. Install without this --option, then run sudo abox ext set %s %s=VALUE",
				o.ID, o.Key, file, o.ID, o.ID, o.Key)
		}
	}
	return nil
}

// seededOptions sets --option's on the harness that a new configuration holds from the start (its models seeded):
// extensions() adds none that is there.
func (a *AdminConfig) seededOptions(data []byte) ([]byte, error) {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, err
	}
	entry, _ := box.EditConfig(doc).ExtensionEntry(a.Harness)
	opts, ok := entry.(*box.Object)
	if !ok || len(a.Options) == 0 {
		return data, nil
	}
	cat, _ := apply.Catalog(a.S.FS, a.Box.Src, a.P) // its problems are extensions()'s to say
	if cat[a.Harness] == nil {
		return data, nil
	}
	if err := a.setOptions(cat[a.Harness], opts); err != nil {
		return nil, err
	}
	return box.Format(doc), nil
}
