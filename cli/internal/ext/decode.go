package ext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// decodeProblems walks a manifest's JSON against t and says every problem, each FILE:LINE:COL: PATH: WHAT: a syntax
// error (alone), an unknown key with the nearest known, a duplicate key (any case), a wrong type, a null where the type
// has none, trailing data. nil: it decodes strictly.
func decodeProblems(data []byte, file string, t reflect.Type) []string {
	d := &walker{data: data, file: file}
	check := json.NewDecoder(bytes.NewReader(data))
	var raw json.RawMessage
	switch err := check.Decode(&raw); {
	case errors.Is(err, io.EOF):
		return []string{file + ": the file is empty"}
	case errors.Is(err, io.ErrUnexpectedEOF):
		d.add(len(data), "", "the file ends inside a value")
		return d.problems
	case err != nil:
		var syntax *json.SyntaxError
		if !errors.As(err, &syntax) {
			return []string{fmt.Sprintf("%s: %v", file, err)}
		}
		d.add(int(syntax.Offset)-1, "", syntax.Error())
		return d.problems
	}
	if end := int(check.InputOffset()); !errors.Is(second(check.Token()), io.EOF) {
		d.add(d.skip(end), "", "data after the manifest")
		return d.problems
	}
	d.dec = json.NewDecoder(bytes.NewReader(data))
	d.dec.UseNumber()
	d.value(t, "")
	return d.problems
}

func second[T any](_ T, err error) error { return err }

type walker struct {
	data     []byte
	file     string
	dec      *json.Decoder
	problems []string
}

var unmarshaler = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func (d *walker) skip(off int) int {
	for off < len(d.data) && strings.IndexByte(" \t\r\n:,", d.data[off]) >= 0 {
		off++
	}
	return off
}

func (d *walker) add(off int, at, what string) {
	off = min(max(off, 0), len(d.data))
	before := d.data[:off]
	line := bytes.Count(before, []byte("\n")) + 1
	col := utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:]) + 1
	if at != "" {
		what = at + ": " + what
	}
	d.problems = append(d.problems, fmt.Sprintf("%s:%d:%d: %s", d.file, line, col, what))
}

func keyPath(at, key string) string {
	if at == "" {
		return key
	}
	return at + "." + key
}

func (d *walker) value(t reflect.Type, at string) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	start := d.skip(int(d.dec.InputOffset()))
	if t != nil && (t.Implements(unmarshaler) || reflect.PointerTo(t).Implements(unmarshaler)) {
		var raw json.RawMessage
		_ = d.dec.Decode(&raw)
		if string(raw) == "null" {
			d.add(start, at, "null is not allowed. Leave the key out")
		} else if err := reflect.New(t).Interface().(json.Unmarshaler).UnmarshalJSON(raw); err != nil {
			d.add(start, at, err.Error())
		}
		return
	}
	tok, _ := d.dec.Token()
	anything := t == nil || t.Kind() == reflect.Interface
	wrong := func(got string) { d.add(start, at, one(t)+", not "+got) }
	switch v := tok.(type) {
	case nil:
		switch {
		case at == "":
			wrong("null")
		case !anything:
			d.add(start, at, "null is not allowed. Leave the key out")
		}
	case json.Delim:
		switch {
		case v == '{' && !anything && t.Kind() == reflect.Struct:
			d.object(fields(t), nil, at)
		case v == '{' && !anything && t.Kind() == reflect.Map:
			d.object(nil, t.Elem(), at)
		case v == '[' && !anything && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array):
			for i := 0; d.dec.More(); i++ {
				d.value(t.Elem(), fmt.Sprintf("%s[%d]", at, i))
			}
			_, _ = d.dec.Token()
		default:
			if !anything {
				wrong(map[json.Delim]string{'{': "an object", '[': "a list"}[v])
			}
			d.rest()
		}
	case string:
		if !anything && t.Kind() != reflect.String {
			wrong("a string")
		}
	case bool:
		if !anything && t.Kind() != reflect.Bool {
			wrong("a boolean")
		}
	case json.Number:
		if anything {
			return
		}
		var err error
		switch t.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			_, err = strconv.ParseInt(string(v), 10, t.Bits())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			_, err = strconv.ParseUint(string(v), 10, t.Bits())
		case reflect.Float32, reflect.Float64:
			_, err = strconv.ParseFloat(string(v), t.Bits())
		default:
			wrong("a number")
			return
		}
		if err != nil {
			d.add(start, at, one(t)+", not "+string(v))
		}
	}
}

func (d *walker) object(known map[string]reflect.Type, elem reflect.Type, at string) {
	var seen []string
	for d.dec.More() {
		start := d.skip(int(d.dec.InputOffset()))
		tok, _ := d.dec.Token()
		key, _ := tok.(string)
		twice := slices.ContainsFunc(seen, func(s string) bool { return s == key || (known != nil && strings.EqualFold(s, key)) })
		seen = append(seen, key)
		next, ok := elem, true
		if known != nil {
			next, ok = known[key]
		}
		switch {
		case twice:
			d.add(start, keyPath(at, key), "given twice")
		case !ok:
			d.add(start, keyPath(at, key), "unknown key"+suggest(key, known))
		default:
			d.value(next, keyPath(at, key))
			continue
		}
		var skipped json.RawMessage
		_ = d.dec.Decode(&skipped)
	}
	_, _ = d.dec.Token()
}

func (d *walker) rest() {
	for depth := 1; depth > 0; {
		tok, err := d.dec.Token()
		if err != nil {
			return
		}
		if v, ok := tok.(json.Delim); ok {
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
		}
	}
}

// suggest: `. Did you mean "K"?` for the nearest known key (case variant first), "" for none.
func suggest(key string, known map[string]reflect.Type) string {
	names := make([]string, 0, len(known))
	for name := range known {
		names = append(names, name)
	}
	sort.Strings(names)
	near := Nearest(key, names)
	for _, name := range names {
		if strings.EqualFold(name, key) {
			near = name
		}
	}
	if near == "" {
		return ""
	}
	return fmt.Sprintf(". Did you mean %q?", near)
}

func fields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if ft := f.Type; f.Anonymous && name == "" {
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				for k, v := range fields(ft) {
					out[k] = v
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}

func one(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "a list of " + many(t.Elem())
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.Interface:
		return "a value"
	}
	return "a whole number"
}

func many(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "strings"
	case reflect.Bool:
		return "booleans"
	case reflect.Float32, reflect.Float64:
		return "numbers"
	case reflect.Slice, reflect.Array:
		return "lists"
	case reflect.Map, reflect.Struct:
		return "objects"
	case reflect.Interface:
		return "values"
	}
	return "whole numbers"
}
