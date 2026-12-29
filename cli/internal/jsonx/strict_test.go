package jsonx

import (
	"encoding/json"
	"errors"
	"testing"
)

type inner struct {
	Name string `json:"name"`
}

type doc struct {
	ID      string            `json:"id"`
	Count   json.Number       `json:"count"`
	Inner   *inner            `json:"inner"`
	List    []inner           `json:"list"`
	Labels  map[string]string `json:"labels"`
	Free    any               `json:"free"`
	Raw     json.RawMessage   `json:"raw"`
	Skipped string            `json:"-"`
	embedded
}

type embedded struct {
	Extra string `json:"extra"`
}

func TestStrictAccepts(t *testing.T) {
	var d doc
	in := `{"id":"a","count":3,"inner":{"name":"n"},"list":[{"name":"x"},{"name":"y"}],` +
		`"labels":{"A":"1","a":"2"},"free":{"Any":1,"any":2},"raw":{"k":1},"extra":"e"}`
	if err := Strict([]byte(in), &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != "a" || d.Count != "3" || d.Inner.Name != "n" || len(d.List) != 2 || d.Labels["A"] != "1" || d.Extra != "e" {
		t.Fatalf("decoded %+v", d)
	}
	if _, ok := d.Free.(map[string]any)["Any"].(json.Number); !ok {
		t.Errorf("numbers in an any are json.Number: %#v", d.Free)
	}
}

func TestStrictRefuses(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"a key twice", `{"id":"a","id":"b"}`, `key "id" given twice`},
		{"a key twice in two cases", `{"id":"a","Id":"b"}`, `key "Id" given twice`},
		{"a key in another case", `{"ID":"a"}`, `key "ID": the name is "id"`},
		{"nested in an object", `{"inner":{"Name":"n"}}`, `key "Name": the name is "name"`},
		{"nested in a list", `{"list":[{"name":"x"},{"name":"x","name":"y"}]}`, `key "name" given twice`},
		{"a promoted field's case", `{"EXTRA":"e"}`, `key "EXTRA": the name is "extra"`},
		{"a map's key twice", `{"labels":{"a":"1","a":"2"}}`, `key "a" given twice`},
		{"twice in an any", `{"free":{"k":1,"k":2}}`, `key "k" given twice`},
		{"twice in a raw message", `{"raw":{"k":1,"k":2}}`, `key "k" given twice`},
		{"an unknown key", `{"nope":1}`, `json: unknown field "nope"`},
		{"a wrong type", `{"id":1}`, `json: cannot unmarshal number into Go struct field doc.id of type string`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var d doc
			err := Strict([]byte(c.in), &d)
			if err == nil || err.Error() != c.want {
				t.Fatalf("got %v, want %s", err, c.want)
			}
		})
	}
}

func TestStrictOneValue(t *testing.T) {
	for _, in := range []string{`{"id":"a"} {}`, `{"id":"a"}]`, `{"id":"a"} x`} {
		var d doc
		if err := Strict([]byte(in), &d); !errors.Is(err, ErrTrailing) {
			t.Errorf("%s: got %v, want ErrTrailing", in, err)
		}
	}
	var d doc
	if err := Strict([]byte("{\"id\":\"a\"}\n"), &d); err != nil {
		t.Errorf("a trailing newline: %v", err)
	}
}

func TestStrictKeyErrorIsTyped(t *testing.T) {
	var d doc
	err := Strict([]byte(`{"ID":"a"}`), &d)
	var k *KeyError
	if !errors.As(err, &k) || k.Key != "ID" || k.Name != "id" || k.Twice {
		t.Fatalf("got %#v", err)
	}
}
