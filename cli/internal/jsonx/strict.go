// Package jsonx is abox's strict JSON decoding, for manifests and the admin helper's requests.
package jsonx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

var ErrTrailing = errors.New("data after the value")

type KeyError struct {
	Key, Name string
	Twice     bool
}

func (e *KeyError) Error() string {
	if e.Twice {
		return fmt.Sprintf("key %q given twice", e.Key)
	}
	return fmt.Sprintf("key %q: the name is %q", e.Key, e.Name)
}

// Strict decodes one JSON value and nothing after it into v: unknown keys are refused, numbers in an any are
// json.Number, and a key given twice or in another case than its field's is a KeyError (map keys are data).
func Strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return ErrTrailing
	}
	walk := json.NewDecoder(bytes.NewReader(data))
	walk.UseNumber()
	return keys(walk, reflect.TypeOf(v))
}

var unmarshaler = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func keys(dec *json.Decoder, t reflect.Type) error {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && (t.Implements(unmarshaler) || reflect.PointerTo(t).Implements(unmarshaler)) {
		t = nil
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		return object(dec, t)
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for dec.More() {
			if err := keys(dec, elem); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	}
	return nil
}

func object(dec *json.Decoder, t reflect.Type) error {
	var fields map[string]reflect.Type
	var elem reflect.Type
	switch {
	case t != nil && t.Kind() == reflect.Struct:
		fields = map[string]reflect.Type{}
		fieldsOf(t, fields)
	case t != nil && t.Kind() == reflect.Map:
		elem = t.Elem()
	}
	var seen []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string)
		for _, s := range seen {
			if s == key || (fields != nil && strings.EqualFold(s, key)) {
				return &KeyError{Key: key, Twice: true}
			}
		}
		seen = append(seen, key)
		next := elem
		if fields != nil {
			ft, exact := fields[key]
			if !exact {
				for name := range fields {
					if strings.EqualFold(name, key) {
						return &KeyError{Key: key, Name: name}
					}
				}
			}
			next = ft
		}
		if err := keys(dec, next); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func fieldsOf(t reflect.Type, out map[string]reflect.Type) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		ft := f.Type
		if f.Anonymous && name == "" {
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				fieldsOf(ft, out)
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
}
