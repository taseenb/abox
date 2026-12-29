package ext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"strings"
	"unicode/utf8"
)

// lenient decodes a manifest whose strict decode found problems, unknown keys ignored, so its rules still run in the
// same round (nil: a value of the wrong type, which the decode problems already name).
func lenient(data []byte, dir string) *Manifest {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	m.Dir = dir
	m.placeTool()
	return &m
}

// place puts each rule problem ("extension ID: PATH WHAT") at the position of the key PATH names in the manifest, or
// of its nearest given parent: "extension ID: FILE:LINE:COL: PATH WHAT". A problem that names no manifest key is kept
// as it is.
func place(data []byte, dir string, list []string) []string {
	if len(list) == 0 {
		return list
	}
	file := path.Join(dir, ManifestFile)
	at := keyOffsets(data)
	top := fields(reflect.TypeOf(Manifest{}))
	out := make([]string, 0, len(list))
	for _, line := range list {
		head, rest, ok := strings.Cut(line, ": ")
		if !ok || !strings.HasPrefix(head, "extension ") {
			out = append(out, line)
			continue
		}
		key := rest[:strings.IndexAny(rest+" ", " :")]
		first := key[:strings.IndexAny(key+".[", ".[")]
		if _, known := top[first]; !known {
			out = append(out, line)
			continue
		}
		off, found := at[key]
		for !found && key != "" {
			key = key[:max(strings.LastIndexAny(key, ".["), 0)]
			off, found = at[key]
		}
		before := data[:min(off, len(data))]
		lineNo := bytes.Count(before, []byte("\n")) + 1
		col := utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:]) + 1
		out = append(out, fmt.Sprintf("%s: %s:%d:%d: %s", head, file, lineNo, col, rest))
	}
	return out
}

// keyOffsets: each key path in a JSON document (as decodeProblems names them: a.b, a[0]) and the byte offset where
// its key (or its list item) starts; "" is the document. The first of a key given twice wins.
func keyOffsets(data []byte) map[string]int {
	k := &offsets{w: walker{data: data}, at: map[string]int{}}
	k.w.dec = json.NewDecoder(bytes.NewReader(data))
	k.value("", k.w.skip(0))
	return k.at
}

type offsets struct {
	w  walker
	at map[string]int
}

func (k *offsets) value(at string, start int) {
	if _, given := k.at[at]; !given {
		k.at[at] = start
	}
	tok, err := k.w.dec.Token()
	if err != nil {
		return
	}
	switch tok {
	case json.Delim('{'):
		for k.w.dec.More() {
			start := k.w.skip(int(k.w.dec.InputOffset()))
			tok, err := k.w.dec.Token()
			if err != nil {
				return
			}
			key, _ := tok.(string)
			k.value(keyPath(at, key), start)
		}
		_, _ = k.w.dec.Token()
	case json.Delim('['):
		for i := 0; k.w.dec.More(); i++ {
			k.value(fmt.Sprintf("%s[%d]", at, i), k.w.skip(int(k.w.dec.InputOffset())))
		}
		_, _ = k.w.dec.Token()
	}
}
