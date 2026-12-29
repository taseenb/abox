package configsync

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestEditedKeepsTheDocumentsLayout(t *testing.T) {
	tabs := "{\n\t\"z\": 1,\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2]\n\t},\n\t\"m\": true\n}\n"
	for _, c := range []struct{ name, doc, want, out string }{
		{"one value", tabs, `{"a": {"x": [1, 2], "y": "new"}, "m": true, "z": 1}`,
			"{\n\t\"z\": 1,\n\t\"a\": {\n\t\t\"y\": \"new\",\n\t\t\"x\": [1, 2]\n\t},\n\t\"m\": true\n}\n"},
		{"nothing changed", tabs, `{"m":true,"a":{"x":[1,2],"y":"old"},"z":1}`, tabs},
		{"a member removed in the middle", tabs, `{"z": 1, "m": true}`, "{\n\t\"z\": 1,\n\t\"m\": true\n}\n"},
		{"the last members removed", tabs, `{"z": 1}`, "{\n\t\"z\": 1\n}\n"},
		{"the first removed", tabs, `{"a": {"y": "old", "x": [1, 2]}, "m": true}`,
			"{\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2]\n\t},\n\t\"m\": true\n}\n"},
		{"members added in want's order", tabs, `{"z": 1, "a": {"y": "old", "x": [1, 2], "w": {"k": 2}}, "m": true, "q": "s"}`,
			"{\n\t\"z\": 1,\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2],\n\t\t\"w\": {\n\t\t\t\"k\": 2\n\t\t}\n\t},\n\t\"m\": true,\n\t\"q\": \"s\"\n}\n"},
		{"removed last and added", tabs, `{"z": 1, "a": {"y": "old", "x": [1, 2]}, "n": null}`,
			"{\n\t\"z\": 1,\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2]\n\t},\n\t\"n\": null\n}\n"},
		{"an element appended", tabs, `{"z": 1, "a": {"y": "old", "x": [1, 2, 3]}, "m": true}`,
			"{\n\t\"z\": 1,\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2, 3]\n\t},\n\t\"m\": true\n}\n"},
		{"a scalar becomes an object", tabs, `{"z": {"p": [1]}, "a": {"y": "old", "x": [1, 2]}, "m": true}`,
			"{\n\t\"z\": {\n\t\t\"p\": [\n\t\t\t1\n\t\t]\n\t},\n\t\"a\": {\n\t\t\"y\": \"old\",\n\t\t\"x\": [1, 2]\n\t},\n\t\"m\": true\n}\n"},
		{"an empty object filled", "{\n  \"e\": {},\n  \"k\": 1\n}", `{"e": {"a": 1}, "k": 1}`, "{\n  \"e\": {\n    \"a\": 1\n  },\n  \"k\": 1\n}"},
		{"compact", `{"b":1,"a":[1,2]}`, `{"a":[1],"b":2,"c":{"d":true}}`, `{"b":2,"a":[1],"c":{"d":true}}`},
		{"a key with a colon", `{"a:b": 1}`, `{"a:b": 1, "c:d": 2}`, `{"a:b": 1,"c:d": 2}`},
	} {
		got, ok := Edited([]byte(c.doc), []byte(c.want))
		if !ok || string(got) != c.out {
			t.Errorf("%s: %v\n got %q\nwant %q", c.name, ok, got, c.out)
			continue
		}
		var a, b any
		if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(c.want), &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the value is not want's: %s", c.name, got)
		}
	}
	for _, c := range [][2]string{{`[1]`, `{}`}, {`{}`, `[1]`}, {`{"a": 1, "a": 2}`, `{"a": 3}`}, {`{"a": 1}`, `{"b": 1, "b": 2}`}, {`{`, `{}`}} {
		if _, ok := Edited([]byte(c[0]), []byte(c[1])); ok {
			t.Errorf("%q to %q was edited", c[0], c[1])
		}
	}
}
