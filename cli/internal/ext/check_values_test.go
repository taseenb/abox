package ext

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestALeftOutOutsideExtensionIsSaidOnce(t *testing.T) {
	cat := Catalog{"docker": &Manifest{ID: "docker"}}
	entries := []OutsideEntry{
		{ID: "hello", Problems: []string{"extension hello: its tree changed since it was approved (x)", "extension hello: a second"}},
		{ID: "fine", Manifest: &Manifest{ID: "fine"}},
	}
	hello := "extensions.hello: the outside extension hello is on this box, but the catalog leaves it out because its tree " +
		"changed since it was approved (x). Run sudo abox doctor to see the problem"
	out, ids, only := LeftOut(cat, []string{unknownLine(cat, "hello"), unknownLine(cat, "nope")}, entries)
	if want := []string{hello, unknownLine(cat, "nope")}; !slices.Equal(out, want) || !slices.Equal(ids, []string{"hello"}) || only {
		t.Errorf("with another problem: %q %q %v", out, ids, only)
	}
	out, ids, only = LeftOut(cat, []string{unknownLine(cat, "hello")}, entries)
	if !slices.Equal(out, []string{hello}) || !slices.Equal(ids, []string{"hello"}) || !only {
		t.Errorf("alone: %q %q %v", out, ids, only)
	}
}

// A JSON null is refused where the schema gives a type; JSON Schema's integer takes 5.0, so Check does (5.5 and "5" are
// refused).
func TestCheckAndTheSchemaAgreeOnNullAndOnAWholeNumber(t *testing.T) {
	data, err := os.ReadFile("testdata/ext-test/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	swap := func(old, new string) []byte {
		t.Helper()
		if bytes.Count(data, []byte(old)) != 1 {
			t.Fatalf("%q is not once in the manifest", old)
		}
		return bytes.Replace(data, []byte(old), []byte(new), 1)
	}
	for in, want := range map[string]string{
		`"provides": { "trigger@1": { "service": "echo" } }`:                           `provides: null`,
		`"packages": { "apt": ["ext-test-pkg"] }`:                                      `packages.apt[0]: null`,
		`"verbose": { "type": "boolean", "default": false, "description": "A flag." }`: `options.verbose: null`,
	} {
		null := `"provides": null`
		switch {
		case strings.HasPrefix(in, `"packages"`):
			null = `"packages": { "apt": [null] }`
		case strings.HasPrefix(in, `"verbose"`):
			null = `"verbose": null`
		}
		if _, err := Parse(swap(in, null), "ext-test"); err == nil || !strings.Contains(err.Error(), want+" is not allowed. Leave the key out") {
			t.Errorf("%s: %v, want %q", null, err, want)
		}
	}
	if _, err := Parse([]byte("null"), "ext-test"); err == nil || !strings.Contains(err.Error(), "ext-test/extension.json:1:1: an object, not null") {
		t.Errorf("a null manifest: %v", err)
	}
	m, err := Parse(swap(`"default": false, "description": "A flag."`, `"default": null, "description": "A flag."`), "ext-test")
	if err != nil || m.Options["verbose"].Default != nil {
		t.Errorf("a default of null (the schema's untyped value): %v", err)
	}

	for timeout, want := range map[string]Seconds{"5.0": 5, "30": 30, "3e1": 30} {
		m, err := Parse(swap(`"timeout": 5 }`, `"timeout": `+timeout+` }`), "ext-test")
		if err != nil || m.Checks[0].Timeout != want {
			t.Errorf("timeout %s: %v, %v", timeout, err, m)
		}
	}
	for _, timeout := range []string{"5.5", `"5"`, "true", "1e300"} {
		if _, err := Parse(swap(`"timeout": 5 }`, `"timeout": `+timeout+` }`), "ext-test"); err == nil ||
			!strings.Contains(err.Error(), "a timeout must be a whole number of seconds") {
			t.Errorf("timeout %s: %v", timeout, err)
		}
	}
}

func TestAScalarOptionNamesTheObjectKeyItWasGiven(t *testing.T) {
	m := &Manifest{ID: "ext-test", Version: "1.0.0", Name: "x", Description: "x", Options: map[string]Option{
		"port": {Type: "number", Description: "A port.", Required: []string{"a"}},
	}}
	got := strings.Join(m.Check("ext-test", func(string) bool { return true }), "\n")
	if want := "options.port: required is for an object option only (this one is a number)"; !strings.Contains(got, want) {
		t.Errorf("no %q in:\n%s", want, got)
	}
	if strings.Contains(got, "properties is for") {
		t.Errorf("a key not given is named:\n%s", got)
	}
}
