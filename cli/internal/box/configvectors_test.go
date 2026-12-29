package box

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// Vector is one case of cli/testdata/config-vectors.json: a config, the Go and runner answers (null = accepted). The
// file writes the config as a change of one of its bases; Doc is the whole of it.
type Vector struct {
	Name       string          `json:"name"`
	Base       string          `json:"base,omitempty"`
	Set        json.RawMessage `json:"set,omitempty"`   // an object: values by path (repos[0].slug), a new key or item goes last
	Unset      []string        `json:"unset,omitempty"` // paths
	Doc        json.RawMessage `json:"doc,omitempty"`   // in the file only where there is no base
	CLI        *[]Problem      `json:"cli"`
	Runner     *string         `json:"runner"`
	Divergence string          `json:"divergence,omitempty"`
}

type VectorsDoc struct {
	About         string          `json:"about"`
	LimitDefaults json.RawMessage `json:"limit_defaults"`
	Bases         json.RawMessage `json:"bases"`
	Cases         []Vector        `json:"cases"`
}

const vectorsFile = "../../testdata/config-vectors.json"

// ReadVectors is the file as it is written.
func ReadVectors(t *testing.T) VectorsDoc {
	t.Helper()
	data, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	var file VectorsDoc
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 200 {
		t.Fatalf("only %d vectors", len(file.Cases))
	}
	return file
}

// LoadVectors is every case with its whole Doc.
func LoadVectors(t *testing.T) []Vector {
	t.Helper()
	file := ReadVectors(t)
	for i := range file.Cases {
		c := &file.Cases[i]
		if c.Base == "" {
			continue
		}
		doc := FieldOf(docOf(t, string(file.Bases)), c.Base) // read again for each case, which changes it
		if doc == nil {
			t.Fatalf("%s: no base %q", c.Name, c.Base)
		}
		if c.Set != nil {
			values := docOf(t, string(c.Set)).(*Object)
			for _, path := range values.Keys() {
				value, _ := values.Get(path)
				doc = putAt(t, doc, path, value)
			}
		}
		for _, path := range c.Unset {
			doc = putAt(t, doc, path, nothing{})
		}
		c.Doc = FormatCompact(doc)
	}
	return file.Cases
}

type nothing struct{}

var pathStep = regexp.MustCompile(`^(?:\.?([A-Za-z0-9_-]+)|\[([0-9]+)\])`)

// putAt is at with value at path; nothing takes the key away. A number stays as it is written.
func putAt(t *testing.T, at any, path string, value any) any {
	t.Helper()
	if path == "" {
		return value
	}
	m := pathStep.FindStringSubmatch(path)
	if m == nil {
		t.Fatalf("the path %q", path)
	}
	rest := path[len(m[0]):]
	if m[2] != "" {
		list, _ := at.([]any)
		i, _ := strconv.Atoi(m[2])
		if i == len(list) {
			return append(list, putAt(t, nil, rest, value))
		}
		list[i] = putAt(t, list[i], rest, value)
		return list
	}
	object, ok := at.(*Object)
	if !ok {
		t.Fatalf("no object at %q", path)
	}
	if _, gone := value.(nothing); gone && rest == "" {
		if _, there := object.Get(m[1]); !there {
			t.Fatalf("no key %q to take away", path)
		}
		object.Delete(m[1])
		return object
	}
	old, _ := object.Get(m[1])
	object.Set(m[1], putAt(t, old, rest, value))
	return object
}

// WriteVectors writes the file: one line for each base and each case.
func WriteVectors(t *testing.T, file VectorsDoc) {
	t.Helper()
	var out bytes.Buffer
	enc := func(v any) string {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if err := e.Encode(v); err != nil {
			t.Fatal(err)
		}
		return string(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	}
	comma := func(i, n int) string {
		if i < n-1 {
			return ",\n"
		}
		return "\n"
	}
	out.WriteString("{\n  \"about\": " + enc(file.About) + ",\n  \"limit_defaults\": " + enc(file.LimitDefaults) + ",\n  \"bases\": {\n")
	bases := docOf(t, string(file.Bases)).(*Object)
	for i, name := range bases.Keys() {
		base, _ := bases.Get(name)
		out.WriteString("    " + enc(name) + ": " + string(bytes.TrimSuffix(FormatCompact(base), []byte("\n"))) + comma(i, len(bases.Keys())))
	}
	out.WriteString("  },\n  \"cases\": [\n")
	for i, c := range file.Cases {
		out.WriteString("    " + enc(c) + comma(i, len(file.Cases)))
	}
	out.WriteString("  ]\n}\n")
	if err := os.WriteFile(vectorsFile, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
