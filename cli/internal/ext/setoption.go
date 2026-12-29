package ext

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// SetOption sets an extension's option KEY (dotted for a property) to VALUE, typed by the manifest; an alias is set as
// its enum's value.
func SetOption(m *Manifest, opts *box.Object, key, value string) error {
	parts := strings.Split(key, ".")
	schema, obj := m.Options, opts
	for i, part := range parts {
		o, ok := schema[part]
		if !ok {
			return fmt.Errorf("%s has no option %s", m.ID, strings.Join(parts[:i+1], "."))
		}
		if i < len(parts)-1 {
			if o.Type != "object" {
				return fmt.Errorf("%s is not an object", strings.Join(parts[:i+1], "."))
			}
			child, ok := func() (*box.Object, bool) { c, _ := obj.Get(part); co, ok := c.(*box.Object); return co, ok }()
			if !ok {
				child = box.NewObject()
				obj.Set(part, child)
			}
			schema, obj = o.Properties, child
			continue
		}
		switch o.Type {
		case "boolean":
			b, err := strconv.ParseBool(value)
			if err != nil || (value != "true" && value != "false") {
				return fmt.Errorf("%q is not true or false", value)
			}
			obj.Set(part, b)
		case "number":
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				return fmt.Errorf("%q is not a number", value)
			}
			obj.Set(part, json.Number(value))
		case "object":
			doc, err := box.ParseDoc([]byte(value))
			if _, isObj := doc.(*box.Object); err != nil || !isObj {
				return fmt.Errorf("%q is not a JSON object", value)
			}
			obj.Set(part, doc)
		default:
			obj.Set(part, value)
		}
	}
	return nil
}

// FormatProblem: an option's value that has not its option's format.
type FormatProblem struct {
	Key    string // dotted
	Format string // Formats' name
	Value  any
	Err    error
}

// BadFormat: the first value of opts, m's options as SetOption writes them, that has not its option's format; nil: none.
// The rest (an enum, a required key) is the whole configuration's validation.
func BadFormat(m *Manifest, opts *box.Object) *FormatProblem { return badFormat(m.Options, opts, "") }

func badFormat(schema map[string]Option, obj *box.Object, prefix string) *FormatProblem {
	for _, name := range sortedKeys(schema) {
		v, set := obj.Get(name)
		if !set {
			continue
		}
		o := schema[name]
		if child, ok := v.(*box.Object); ok && o.Type == "object" {
			if p := badFormat(o.Properties, child, prefix+name+"."); p != nil {
				return p
			}
		}
		if o.Format == "" {
			continue
		}
		o.Enum = nil
		if err := checkValue(o, v); err != nil {
			return &FormatProblem{Key: prefix + name, Format: o.Format, Value: v, Err: err}
		}
	}
	return nil
}

// UnsetOption removes an extension's option KEY (dotted for a property) from opts, so its default applies; a KEY the
// manifest does not declare is refused, one opts does not hold is already unset.
func UnsetOption(m *Manifest, opts *box.Object, key string) error {
	parts := strings.Split(key, ".")
	schema, obj := m.Options, opts
	for i, part := range parts {
		o, ok := schema[part]
		if !ok {
			return fmt.Errorf("%s has no option %s", m.ID, strings.Join(parts[:i+1], "."))
		}
		if i == len(parts)-1 {
			obj.Delete(part)
			return nil
		}
		if o.Type != "object" {
			return fmt.Errorf("%s is not an object", strings.Join(parts[:i+1], "."))
		}
		c, _ := obj.Get(part)
		child, ok := c.(*box.Object)
		if !ok {
			return nil
		}
		schema, obj = o.Properties, child
	}
	return nil
}
