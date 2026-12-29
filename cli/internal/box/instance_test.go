package box

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestInstanceReadsTheServiceAccount(t *testing.T) {
	in, err := ReadInstance([]byte(`{"schema":"abox/instance@1","schema_version":1,
		"account":{"name":"abox","uid":1001,"group":"abox","home":"/home/abox","marker":"abox-service-account"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.Account != (InstanceAccount{Name: "abox", UID: 1001, Group: "abox", Home: "/home/abox", Marker: "abox-service-account"}) {
		t.Errorf("account = %+v", in.Account)
	}
	plain, err := ReadInstance([]byte(`{"schema":"abox/instance@1","schema_version":1}`))
	if err != nil || !plain.Valid() || plain.Account != (InstanceAccount{}) || !plain.WebEnabled() {
		t.Errorf("a minimal manifest: %+v, %v", plain, err)
	}
}

// A manifest with every key reads as it is, and re-encoded it reads again the same.
func TestInstanceReadsEveryKey(t *testing.T) {
	data, err := os.ReadFile("testdata/instance.json")
	if err != nil {
		t.Fatal(err)
	}
	in, err := ReadInstance(data)
	if err != nil {
		t.Fatal(err)
	}
	if !in.Valid() || in.WebEnabled() || in.AgentAccount.UID != 1002 || in.Files[1].Target != nil ||
		*in.Files[0].Target != "/opt/abox/bin/abox" || *in.Secrets.Key != "tpm" || in.JournalN != 9 ||
		len(in.RepoSecrets[0].Hosts) != 1 || len(in.Extensions) != 1 || len(in.Core) == 0 {
		t.Errorf("read %+v", in)
	}
	out, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	again, err := ReadInstance(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, again) {
		t.Errorf("the round trip changed the manifest:\n%+v\n%+v", in, again)
	}
	var keys []string
	dec := json.NewDecoder(bytes.NewReader(out))
	_, _ = dec.Token()
	for dec.More() {
		k, _ := dec.Token()
		keys = append(keys, k.(string))
		var skip json.RawMessage
		_ = dec.Decode(&skip)
	}
	want := "schema schema_version install_id created_at updated_at admin account agent_account web_account paths files " +
		"admin_files units secrets web service_reset packages apt_sources repo_secrets defaults_added upgrades extensions " +
		"journal_n core"
	if strings.Join(keys, " ") != want {
		t.Errorf("the keys' order: %s", strings.Join(keys, " "))
	}
}

func TestInstanceRefusesByName(t *testing.T) {
	head := `{"schema":"abox/instance@1","schema_version":1,`
	for _, c := range []struct{ doc, want string }{
		{head + `"x":1}`, `unknown key "x"`},
		{head + `"units":[],"units":[]}`, `key "units" given twice`},
		{head + `"Units":[]}`, `key "Units"`},
		{head + `"account":{"name":"abox","uid":"1001"}}`, `account.uid: not a number`},
		{head + `"account":{"name":"abox","uid":-1}}`, `account.uid: -1 is out of range`},
		{head + `"units":"abox-agentd.service"}`, `units: not a list`},
		{`{"schema":"abox/instance@1","schema_version":1.0}`, `schema_version: 1.0 is not a whole number`},
		{head + `"paths":[{"path":3}]}`, `paths.0.path: not a string`},
		{head + `"web":{"enabled":"no"}}`, `web.enabled: not true or false`},
		{head + `"units":[]} {}`, `data after the value`},
		{`[]`, `not a JSON object`},
		{`null`, `not a JSON object`},
		{``, `not a JSON object`},
		{`{"schema":`, `unexpected EOF`},
	} {
		_, err := ReadInstance([]byte(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.doc, err, c.want)
		}
	}
}

// Marshal writes the install's lists empty, never null, and escapes no HTML.
func TestInstanceMarshal(t *testing.T) {
	in := &Instance{Schema: InstanceSchema, SchemaVersion: 1, Paths: []InstancePath{{Path: "/a<b>&c", Kind: "dir", Provenance: "created"}}}
	out, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{`"files": []`, `"admin_files": []`, `"units": []`, `"items": []`, `"key": null`, `"packages": []`,
		`"apt_sources": []`, `"/a<b>&c"`} {
		if !bytes.Contains(out, []byte(l)) {
			t.Errorf("no %s in:\n%s", l, out)
		}
	}
	for _, l := range []string{`"web"`, `"account"`, `"service_reset"`, `"upgrades"`, `"extensions"`, `"core"`, `"admin"`} {
		if bytes.Contains(out, []byte(l)) {
			t.Errorf("%s written unset:\n%s", l, out)
		}
	}
	if !bytes.HasSuffix(out, []byte("}\n")) || bytes.HasSuffix(out, []byte("\n\n")) {
		t.Errorf("not one trailing newline: %q", out)
	}
}

// The writers: units sorted and unique; a recorded file keeps its record; Finalize; the last three upgrades; Init.
func TestInstanceWriters(t *testing.T) {
	in := &Instance{Units: []string{"b.service", "a.service"}}
	in.AddUnit("c.service")
	in.AddUnit("a.service")
	if !reflect.DeepEqual(in.Units, []string{"a.service", "b.service", "c.service"}) {
		t.Errorf("units %v", in.Units)
	}
	in.RemoveUnit("b.service")
	in.AddFile("/etc/x", "file", "")
	in.AddFile("/etc/x", "symlink", "/y") // already recorded: kept as it was
	in.AddFile("/usr/l", "symlink", "/t")
	if len(in.Files) != 2 || in.Files[0].Target != nil || in.Files[0].Kind != "file" || *in.Files[1].Target != "/t" {
		t.Errorf("files %+v", in.Files)
	}
	in.RemoveFile("/etc/x")
	if len(in.Files) != 1 || in.Files[0].Path != "/usr/l" || !reflect.DeepEqual(in.Units, []string{"a.service", "c.service"}) {
		t.Errorf("after the removes: %+v %v", in.Files, in.Units)
	}

	in.AddPath("/z", "dir")
	in.AddPath("/a", "tree")
	in.AddPath("/z", "tree") // a second record of /z: the first stays
	in.AddAdminFile("/home/a/b", "file")
	in.AddAdminFile("/home/a/a", "file")
	in.AddPackage("zstd", "created")
	in.AddPackage("curl", "pre-existing")
	in.AddPackage("zstd", "pre-existing")
	in.AddAptSource("/etc/apt/b.list", "created")
	in.AddAptSource("/etc/apt/a.list", "created")
	in.AddSecret("b", "/c/b", "created")
	in.AddSecret("a", "/c/a", "created")
	in.AddUnit("Z.service") // byte order: upper case first
	in.Finalize()
	if !reflect.DeepEqual(in.Paths, []InstancePath{{"/a", "tree", "created"}, {"/z", "dir", "created"}}) ||
		in.AdminFiles[0].Path != "/home/a/a" ||
		!reflect.DeepEqual(in.Packages, []InstancePackage{{"curl", "pre-existing"}, {"zstd", "created"}}) ||
		in.AptSources[0].Path != "/etc/apt/a.list" || in.Secrets.Items[0].Name != "a" ||
		!reflect.DeepEqual(in.Units, []string{"Z.service", "a.service", "c.service"}) {
		t.Errorf("finalized: %+v", in)
	}
	in.RemovePath("/z")
	in.RemovePackage("curl")
	if len(in.Paths) != 1 || len(in.Packages) != 1 {
		t.Errorf("%+v %+v", in.Paths, in.Packages)
	}

	for i, at := range []string{"t1", "t2", "t3", "t4"} {
		in.RecordUpgrade(at, "0.1", "0.2", "/s/"+at)
		if in.UpdatedAt != at || len(in.Upgrades) != min(i+1, 3) {
			t.Fatalf("upgrade %d: %+v", i, in.Upgrades)
		}
	}
	if in.Upgrades[0].At != "t2" || in.Upgrades[2] != (InstanceUpgrade{"t4", "0.1", "0.2", "/s/t4", "ok"}) {
		t.Errorf("the last three: %+v", in.Upgrades)
	}
	in.RecordDefault("b", "t5")
	in.RecordDefault("a", "t6")
	in.RecordDefault("b", "t7")
	if !reflect.DeepEqual(in.DefaultsAdded, []string{"a", "b"}) || in.UpdatedAt != "t7" {
		t.Errorf("defaults %v %s", in.DefaultsAdded, in.UpdatedAt)
	}

	in.CreatedAt = "t0"
	in.Init("id", "t8", "admin", "/home/admin")
	if !in.Valid() || in.CreatedAt != "t0" || in.UpdatedAt != "t8" || in.InstallID != "id" || in.Admin != (InstanceAdmin{"admin", "/home/admin"}) {
		t.Errorf("init: %+v", in)
	}
	if _, err := NewInstanceAccount("abox", "x", "abox", "/h", "m"); err == nil {
		t.Error("a uid that is not a number was taken")
	}
	if a, err := NewInstanceAccount("abox", "1001", "abox", "/h", "m"); err != nil || a.UID != 1001 {
		t.Errorf("%+v %v", a, err)
	}
}

// The marshalled keys are in the struct's order, the install's lists written empty (never null), no HTML escapes.
func TestInstanceMarshalOrderAndLists(t *testing.T) {
	in := &Instance{}
	in.Init("3f1c2b4a-0000-4000-8000-000000000001", "t", "admin", "/home/admin")
	in.SetWebEnabled(false)
	in.AddPath("/a<b>&c", "dir")
	data, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "schema": "abox/instance@1",
  "schema_version": 1,
  "install_id": "3f1c2b4a-0000-4000-8000-000000000001",
  "created_at": "t",
  "updated_at": "t",
  "admin": {
    "name": "admin",
    "home": "/home/admin"
  },
  "paths": [
    {
      "path": "/a<b>&c",
      "kind": "dir",
      "provenance": "created"
    }
  ],
  "files": [],
  "admin_files": [],
  "units": [],
  "secrets": {
    "key": null,
    "items": []
  },
  "web": {
    "enabled": false
  },
  "packages": [],
  "apt_sources": []
}
`
	if string(data) != want {
		t.Errorf("got\n%s", data)
	}
	if !ValidInstallID(in.InstallID) || ValidInstallID("x") {
		t.Error("install id check")
	}
}
