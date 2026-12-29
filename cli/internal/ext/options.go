package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/taseenb/abox/cli/internal/box"
)

type Format struct {
	Type  string
	Words string
	OK    func(v any) bool
}

var (
	providerIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	httpURLPattern    = regexp.MustCompile(`^https?://[^\s]+$`)
)

var Formats = map[string]Format{
	"provider-id": {"string", "a provider id (lower-case letters, digits, . and -)", func(v any) bool {
		s, _ := v.(string)
		return providerIDPattern.MatchString(s)
	}},
	"http-url": {"string", "an http(s) URL", func(v any) bool {
		s, _ := v.(string)
		return httpURLPattern.MatchString(s)
	}},
	"non-empty": {"string", "a non-empty string", func(v any) bool {
		s, _ := v.(string)
		return strings.TrimSpace(s) != ""
	}},
	"model-ref": {"string", "a model reference (provider/model or provider/model#variant)", func(v any) bool { return v == "" || box.ModelRefOK(v) }},
	"port": {"number", "an integer port 1-65535", func(v any) bool {
		f, ok := number(v)
		return ok && f == math.Trunc(f) && f >= 1 && f <= 65535
	}},
}

func formatNames(typ string) []string {
	var out []string
	for name, f := range Formats {
		if f.Type == typ {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func checkScalar(typ string, v any) error {
	ok := false
	switch typ {
	case "string":
		_, ok = v.(string)
	case "boolean":
		_, ok = v.(bool)
	case "number":
		switch v.(type) {
		case json.Number, float64, int:
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("%s is not a %s", show(v), typ)
	}
	// a value is rendered into files, units and the terminal
	if s, isString := v.(string); isString && strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return errors.New("a control character is not allowed")
	}
	return nil
}

func checkValue(o Option, v any) error {
	if o.Type == "object" {
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is not an object", show(v))
		}
		for _, k := range sortedKeys(obj) {
			p, known := o.Properties[k]
			if !known {
				return fmt.Errorf("unknown key %q", k)
			}
			if err := checkValue(p, obj[k]); err != nil {
				return fmt.Errorf("%s: %v", k, err)
			}
		}
		return nil
	}
	if err := checkScalar(o.Type, v); err != nil {
		return err
	}
	// a URL with a user and password carries a key: refused without echoing it
	if s, ok := v.(string); ok && o.Format == "http-url" && box.URLHasUserinfo(s) {
		return errors.New(box.UserinfoMessage)
	}
	if f, ok := Formats[o.Format]; ok && !f.OK(v) {
		return fmt.Errorf("%s is not %s", show(v), f.Words)
	}
	if len(o.Enum) > 0 {
		for _, e := range o.Enum {
			if sameScalar(e, v) {
				return nil
			}
		}
		return fmt.Errorf("%s is not one of %s", show(v), showList(o.Enum))
	}
	return nil
}

func sameScalar(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return reflect.DeepEqual(a, b)
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}

func Resolve(options map[string]Option, given any, at string) (map[string]any, []string) {
	var obj map[string]any
	switch g := given.(type) {
	case nil:
		obj = map[string]any{}
	case map[string]any:
		obj = g
	default:
		return nil, []string{fmt.Sprintf("%s: %s is not an object", at, show(given))}
	}
	var problems []string
	out := map[string]any{}
	for _, k := range sortedKeys(obj) {
		if _, known := options[k]; known {
			continue
		}
		problems = append(problems, fmt.Sprintf("%s: unknown option %q", at, k))
	}
	for _, name := range sortedKeys(options) {
		o := options[name]
		v, set := obj[name]
		if o.Type == "object" {
			if set {
				given, isObj := v.(map[string]any)
				if !isObj {
					problems = append(problems, fmt.Sprintf("%s.%s: %s is not an object", at, name, show(v)))
					continue
				}
				for _, r := range o.Required {
					if _, ok := given[r]; !ok {
						problems = append(problems, fmt.Sprintf("%s.%s.%s: is required", at, name, r))
					}
				}
			}
			sub, p := Resolve(o.Properties, v, at+"."+name)
			problems = append(problems, p...)
			if len(sub) > 0 {
				out[name] = sub
			}
			continue
		}
		if !set {
			if o.Default != nil {
				out[name] = o.Default
			}
			continue
		}
		if err := checkValue(o, v); err != nil {
			problems = append(problems, fmt.Sprintf("%s.%s: %v", at, name, err))
			continue
		}
		out[name] = v
	}
	return out, problems
}

func Hash(resolved map[string]any) string {
	data, _ := json.Marshal(canonical(resolved))
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// canonical turns json.Number into normalised float text, so 8888 and 8888.0 hash alike.
func canonical(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = canonical(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = canonical(x)
		}
		return out
	}
	if f, ok := number(v); ok {
		return f
	}
	return v
}

// PortValue is a port option (format port, object properties too) by dotted name, with its resolved value.
type PortValue struct {
	Option string
	Port   int
}

// PortValues: m's port options with a resolved value (defaults count).
func PortValues(m *Manifest, resolved map[string]any) []PortValue {
	var out []PortValue
	var walk func(prefix string, options map[string]Option, values map[string]any)
	walk = func(prefix string, options map[string]Option, values map[string]any) {
		for _, name := range sortedKeys(options) {
			o := options[name]
			switch {
			case o.Type == "object":
				sub, _ := values[name].(map[string]any)
				walk(prefix+name+".", o.Properties, sub)
			case o.Format == "port":
				if f, ok := number(values[name]); ok && f == math.Trunc(f) && f >= 1 && f <= 65535 {
					out = append(out, PortValue{Option: prefix + name, Port: int(f)})
				}
			}
		}
	}
	if m != nil {
		walk("", m.Options, resolved)
	}
	return out
}

func Lookup(resolved map[string]any, dotted string) (string, bool) {
	var cur any = resolved
	for _, part := range strings.Split(dotted, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		if cur, ok = obj[part]; !ok {
			return "", false
		}
	}
	switch v := cur.(type) {
	case string:
		return v, true
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case json.Number:
		return v.String(), true
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%g", v), ".0"), true
	case int:
		return fmt.Sprint(v), true
	}
	return "", false
}

func show(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func showList(list []any) string {
	parts := make([]string, len(list))
	for i, v := range list {
		parts[i] = show(v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}
