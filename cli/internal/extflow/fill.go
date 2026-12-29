package extflow

import (
	"cmp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// ConsentOption is an option a stage's consent asks to be filled: one the manifest declares with no default and the
// request did not give. The web's stage dialog draws a field for each and sends the values with the plan and the apply.
type ConsentOption struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Enum        []any  `json:"enum,omitempty"`
}

// ToFill is m's options with no default (an object option's own properties aside) that given does not set, by name.
func ToFill(m *ext.Manifest, given *box.Object) []ConsentOption {
	var out []ConsentOption
	for name, o := range m.Options {
		if o.Default != nil || o.Type == "object" {
			continue
		}
		if given != nil {
			if _, set := given.Get(name); set {
				continue
			}
		}
		out = append(out, ConsentOption{Name: name, Type: o.Type, Description: o.Description, Enum: o.Enum})
	}
	slices.SortFunc(out, func(a, b ConsentOption) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func optionsOf(m *ext.Manifest, given *box.Object, set []string) (*box.Object, string) {
	opts := given
	if opts == nil {
		opts = box.NewObject()
	}
	if err := SetOptions(m, opts, set); err != nil {
		return nil, err.Error()
	}
	return opts, ""
}

// SetOptions sets each KEY=VALUE (--set) in opts by m's schema.
func SetOptions(m *ext.Manifest, opts *box.Object, set []string) error {
	for _, kv := range set {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			return usagef("--set takes KEY=VALUE, not %q", kv)
		}
		if err := ext.SetOption(m, opts, key, value); err != nil {
			return usagef("--set %s: %v", key, err)
		}
	}
	return nil
}
