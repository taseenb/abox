package box

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Doc keeps key order and numbers as written; Format prints as `jq .` does (jsonfile_test.go checks the real jq).

type Object struct {
	keys   []string
	values map[string]any
}

func NewObject() *Object { return &Object{values: map[string]any{}} }

func (o *Object) Get(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

func (o *Object) Set(key string, v any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

// SetAfter sets key, a new one placed right after the key after (last when there is none); an existing key keeps its
// place.
func (o *Object) SetAfter(key, after string, v any) {
	if _, ok := o.values[key]; ok {
		o.values[key] = v
		return
	}
	o.values[key] = v
	for i, k := range o.keys {
		if k == after {
			o.keys = append(o.keys[:i+1:i+1], append([]string{key}, o.keys[i+1:]...)...)
			return
		}
	}
	o.keys = append(o.keys, key)
}

func (o *Object) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

// ParseDoc: a repeated key keeps its first place and its last value, as jq does.
func ParseDoc(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := NewObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("an object key that is not a string: %v", kt)
				}
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Set(key, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return tok, nil
	}
}

func Format(v any) []byte {
	var b bytes.Buffer
	format(&b, v, 0, true)
	b.WriteByte('\n')
	return b.Bytes()
}

func FormatCompact(v any) []byte {
	var b bytes.Buffer
	format(&b, v, 0, false)
	b.WriteByte('\n')
	return b.Bytes()
}

func format(b *bytes.Buffer, v any, depth int, pretty bool) {
	indent := func(d int) {
		if pretty {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat("  ", d))
		}
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case json.Number:
		b.WriteString(x.String())
	case int:
		fmt.Fprintf(b, "%d", x)
	case int64:
		fmt.Fprintf(b, "%d", x)
	case string:
		Quote(b, x)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			indent(depth + 1)
			format(b, e, depth+1, pretty)
		}
		indent(depth)
		b.WriteByte(']')
	case *Object:
		if len(x.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			indent(depth + 1)
			Quote(b, k)
			b.WriteByte(':')
			if pretty {
				b.WriteByte(' ')
			}
			format(b, x.values[k], depth+1, pretty)
		}
		indent(depth)
		b.WriteByte('}')
	default:
		panic(fmt.Sprintf("box.Format: a %T is not a JSON value of a Doc", v))
	}
}

// Quote writes a string as jq does: C0 and DEL as \u00xx, `/`, `<` and U+2028 as they are, invalid UTF-8 as U+FFFD.
func Quote(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(b, `\u%04x`, c)
		case c == utf8.RuneError:
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
}
