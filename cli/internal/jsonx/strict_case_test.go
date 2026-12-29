package jsonx

import "testing"

// List and map values are typed: a key in another case is refused inside them.
type typedValues struct {
	List   []inner          `json:"list"`
	Array  [1]inner         `json:"array"`
	ByName map[string]inner `json:"by_name"`
}

func TestStrictChecksTheCaseInsideAListsAndAMapsValues(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"in a slice's element", `{"list":[{"name":"x"},{"NAME":"y"}]}`, `key "NAME": the name is "name"`},
		{"in an array's element", `{"array":[{"Name":"x"}]}`, `key "Name": the name is "name"`},
		{"twice in two cases in a slice's element", `{"list":[{"name":"x","Name":"y"}]}`, `key "Name" given twice`},
		{"in a map's value", `{"by_name":{"a":{"NAME":"x"}}}`, `key "NAME": the name is "name"`},
		{"twice in two cases in a map's value", `{"by_name":{"a":{"name":"x","nAme":"y"}}}`, `key "nAme" given twice`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var v typedValues
			if err := Strict([]byte(c.in), &v); err == nil || err.Error() != c.want {
				t.Fatalf("got %v, want %s", err, c.want)
			}
		})
	}
	var v typedValues
	ok := `{"list":[{"name":"x"}],"array":[{"name":"y"}],"by_name":{"A":{"name":"z"},"a":{"name":"w"}}}`
	if err := Strict([]byte(ok), &v); err != nil || v.List[0].Name != "x" || v.Array[0].Name != "y" || v.ByName["A"].Name != "z" {
		t.Fatalf("got %v, %+v", err, v)
	}
}
