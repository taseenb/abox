package configsync

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// MergeConfig is config.json's three-way merge per key: base is the last sync's. A key changed on one side takes that
// side (removal included); an object changed on both merges key by key; any other value changed differently on both is
// a conflict, named by its dotted path. Without conflicts it returns the merged file as an edit of local's text (Edited:
// its layout and key order kept, a key new from the box after its neighbours in the box's order); ok is false when a
// side is not a JSON object (settled whole).
func MergeConfig(base, local, box []byte) (merged []byte, conflicts []string, ok bool) {
	b, l, x := objectOf(base), objectOf(local), objectOf(box)
	if b == nil || l == nil || x == nil {
		return nil, nil, false
	}
	out := mergeObject(b, l, x, "", &conflicts)
	if len(conflicts) > 0 {
		return nil, conflicts, true
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if enc.Encode(out) != nil {
		return nil, nil, false
	}
	merged = buf.Bytes()
	if ordered, ok := Edited(box, merged); ok { // the box's order for what local does not have
		if kept, ok := Edited(local, ordered); ok {
			merged = kept
		}
	}
	return merged, nil, true
}

// absent marks a key a side does not have.
type absent struct{}

func mergeObject(b, l, x map[string]any, at string, conflicts *[]string) map[string]any {
	keys := map[string]bool{}
	for _, m := range []map[string]any{b, l, x} {
		for k := range m {
			keys[k] = true
		}
	}
	out := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		bv, lv, xv := valueOf(b, k), valueOf(l, k), valueOf(x, k)
		var v any
		switch {
		case reflect.DeepEqual(lv, xv):
			v = lv
		case reflect.DeepEqual(xv, bv):
			v = lv
		case reflect.DeepEqual(lv, bv):
			v = xv
		default:
			bo, _ := bv.(map[string]any)
			lo, lok := lv.(map[string]any)
			xo, xok := xv.(map[string]any)
			if !lok || !xok {
				*conflicts = append(*conflicts, strings.TrimPrefix(at+"."+k, "."))
				continue
			}
			v = mergeObject(bo, lo, xo, at+"."+k, conflicts)
		}
		if _, gone := v.(absent); !gone {
			out[k] = v
		}
	}
	return out
}

func valueOf(m map[string]any, k string) any {
	if v, ok := m[k]; ok {
		return v
	}
	return absent{}
}

// objectOf: a JSON object, its numbers kept as written (nil when data is not one).
func objectOf(data []byte) map[string]any {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil || dec.More() {
		return nil
	}
	return m
}
