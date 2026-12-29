package box

import (
	"strings"
	"testing"
)

// The record's bytes: keys in order, lists sorted and unique, the optional keys last and only when set.
func TestRetainedBytes(t *testing.T) {
	r := NewRetained("id-1", "2026-01-02T03:04:05Z", []string{"/var/log/abox", "/var/backups/abox", "/var/log/abox"}, []string{"b", "a", "b"},
		[]InstancePackage{{"jq", "created"}, {"docker-ce", "created"}, {"jq", "pre-existing"}},
		[]InstanceAptSource{{"/etc/apt/sources.list.d/<b>&.list", "created"}, {"/etc/apt/keyrings/a.gpg", "created"}})
	r.ExtensionData, r.CredentialKey = []string{"/var/lib/hello"}, "host"
	got, err := r.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "schema": "abox/retained@1",
  "schema_version": 1,
  "install_id": "id-1",
  "uninstalled_at": "2026-01-02T03:04:05Z",
  "paths": [
    "/var/backups/abox",
    "/var/log/abox"
  ],
  "credentials": [
    "a",
    "b"
  ],
  "packages": [
    {
      "name": "docker-ce",
      "provenance": "created"
    },
    {
      "name": "jq",
      "provenance": "created"
    }
  ],
  "apt_sources": [
    {
      "path": "/etc/apt/keyrings/a.gpg",
      "provenance": "created"
    },
    {
      "path": "/etc/apt/sources.list.d/<b>&.list",
      "provenance": "created"
    }
  ],
  "extension_data": [
    "/var/lib/hello"
  ],
  "credential_key": "host"
}
`
	if string(got) != want {
		t.Errorf("got\n%s", got)
	}
	back, err := ReadRetained(got)
	if err != nil || back.CredentialKey != "host" || len(back.Packages) != 2 {
		t.Errorf("read back: %+v %v", back, err)
	}
	empty, _ := NewRetained("", "t", nil, nil, nil, nil).Marshal()
	if !strings.Contains(string(empty), `"paths": [],`) || strings.Contains(string(empty), "null") || strings.Contains(string(empty), "extension_data") {
		t.Errorf("an empty record:\n%s", empty)
	}
}

func TestReadRetainedIsStrict(t *testing.T) {
	for doc, want := range map[string]string{
		`{"paths":"x"}`:                      "paths: not a list",
		`{"packages":[{"name":1}]}`:          "packages.0.name: not a string",
		`{"extension_data":[],"other":true}`: `unknown key "other"`,
		``:                                   "not a JSON object",
	} {
		if _, err := ReadRetained([]byte(doc)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", doc, err)
		}
	}
	if r, err := ReadRetained([]byte(`{"extension_data":["/var/lib/x"]}`)); err != nil || r.ExtensionData[0] != "/var/lib/x" {
		t.Errorf("a partial record: %+v %v", r, err)
	}
}
