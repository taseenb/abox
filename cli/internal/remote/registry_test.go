package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigPath(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"XDG wins", map[string]string{"XDG_CONFIG_HOME": "/x/cfg", "HOME": "/h"}, "/x/cfg/abox/boxes.json"},
		{"HOME otherwise", map[string]string{"HOME": "/h"}, "/h/.config/abox/boxes.json"},
		{"a relative XDG is ignored", map[string]string{"XDG_CONFIG_HOME": "cfg", "HOME": "/h"}, "/h/.config/abox/boxes.json"},
	}
	for _, c := range cases {
		if got, err := ConfigPath(env(c.env)); err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	if _, err := ConfigPath(env(nil)); err == nil {
		t.Error("no home is an error")
	}
}

func newRegistry(t *testing.T) (*Registry, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cfg", "abox", "boxes.json")
	r, err := Load(sys.OSFS{NoSync: true}, path)
	if err != nil {
		t.Fatal(err)
	}
	return r, path
}

func TestARoundTripKeepsThePermissionsPrivate(t *testing.T) {
	r, path := newRegistry(t)
	if len(r.Boxes()) != 0 {
		t.Fatal("a missing file is an empty registry")
	}
	if err := r.Add(Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Box{Name: "home", Dest: "pi@10.0.0.7:2222", WebPort: 50000}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	file, _ := os.Stat(path)
	dir, _ := os.Stat(filepath.Dir(path))
	if file.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Fatalf("file %v, directory %v", file.Mode(), dir.Mode())
	}
	raw, _ := os.ReadFile(path)
	want := "{\n  \"schema\": 1,\n  \"default\": \"prod\",\n  \"boxes\": [\n    {\n      \"name\": \"home\",\n      \"dest\": \"pi@10.0.0.7:2222\",\n      \"web_port\": 50000\n    },\n    {\n      \"name\": \"prod\",\n      \"dest\": \"admin@box.example.com\",\n      \"web_port\": 49390\n    }\n  ]\n}\n"
	if string(raw) != want {
		t.Fatalf("file:\n%s", raw)
	}
	again, err := Load(sys.OSFS{NoSync: true}, path)
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := again.Get("home"); !ok || b.WebPort != 50000 || b.Dest != "pi@10.0.0.7:2222" {
		t.Fatalf("%+v %v", b, ok)
	}
	if names := again.Boxes(); names[0].Name != "home" || names[1].Name != "prod" {
		t.Fatalf("listed by name: %+v", names)
	}
}

func TestAddAndRemoveEnforceTheRules(t *testing.T) {
	r, _ := newRegistry(t)
	reserved := func(w string) bool { return w == "status" || w == "box" }
	cases := []struct {
		name string
		box  Box
		want string
	}{
		{"an upper-case name", Box{Name: "Prod", Dest: "h"}, "not a valid box name"},
		{"a name starting with a digit", Box{Name: "1box", Dest: "h"}, "not a valid box name"},
		{"a long name", Box{Name: strings.Repeat("a", 33), Dest: "h"}, "not a valid box name"},
		{"a command word", Box{Name: "status", Dest: "h"}, "is an abox command"},
		{"the box word", Box{Name: "box", Dest: "h"}, "is an abox command"},
		{"a bad destination", Box{Name: "ok", Dest: "-oProxyCommand=x"}, "starts with a dash"},
		{"a bad port", Box{Name: "ok", Dest: "h", WebPort: 70000}, "not a port"},
	}
	for _, c := range cases {
		if err := r.Add(c.box, reserved); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if err := r.Add(Box{Name: "prod", Dest: "h"}, reserved); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Box{Name: "prod", Dest: "h2"}, reserved); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("duplicate: %v", err)
	}
	if err := r.Remove("nope"); err == nil {
		t.Fatal("removing an unknown box is an error")
	}
	if err := r.Remove("prod"); err != nil || len(r.Boxes()) != 0 {
		t.Fatalf("%v %v", err, r.Boxes())
	}
}

func TestADamagedOrNewerFileIsRefusedNotOverwritten(t *testing.T) {
	_, path := newRegistry(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		"{not json":                       "is damaged",
		`{"schema":2,"boxes":[]}`:         "newer abox",
		`{"schema":1,"boxes":"nonsense"}`: "is damaged",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(sys.OSFS{NoSync: true}, path); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v, want %q naming the file", body, err, want)
		}
		if got, _ := os.ReadFile(path); string(got) != body {
			t.Errorf("Load changed the file")
		}
	}
}

func TestResolver(t *testing.T) {
	home := t.TempDir()
	r, _ := newRegistry(t)
	_ = r
	path := filepath.Join(home, ".config", "abox", "boxes.json")
	reg, err := Load(sys.OSFS{NoSync: true}, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(Box{Name: "prod", Dest: "h"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	res := NewResolver(sys.OSFS{NoSync: true}, env(map[string]string{"HOME": home}))
	if ok, err := res.Known("prod"); err != nil || !ok {
		t.Fatalf("prod: %v %v", ok, err)
	}
	if ok, err := res.Known("other"); err != nil || ok {
		t.Fatalf("other: %v %v", ok, err)
	}
	// no home directory: no registry, so no box, and no error that would break every mistyped command
	if ok, err := NewResolver(sys.OSFS{NoSync: true}, env(nil)).Known("prod"); err != nil || ok {
		t.Fatalf("no home: %v %v", ok, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewResolver(sys.OSFS{NoSync: true}, env(map[string]string{"HOME": home})).Known("prod"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a damaged registry is an error: %v", err)
	}
}

func TestACommandsWordIsReserved(t *testing.T) {
	words := []string{"install", "upgrade", "pause", "resume", "logs", "journal", "version", "history", "web", "repos", "auth",
		"provider", "model", "config", "backup", "restore", "status", "doctor", "run", "uninstall",
		"purge-retained", "export"}
	for _, word := range words {
		if err := ValidateName(word, nil); err == nil {
			t.Errorf("%q is a command and may name a box", word)
		}
	}
}

func TestEachBoxHasAWebPortOfItsOwn(t *testing.T) {
	r, _ := newRegistry(t)
	for _, b := range []Box{{Name: "prod", Dest: "h"}, {Name: "home", Dest: "h", WebPort: 49391}, {Name: "vm", Dest: "h"}} {
		if err := r.Add(b, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]int{}
	for _, b := range r.Boxes() {
		got[b.Name] = b.WebPort
	}
	if FirstWebPort != 49390 || got["prod"] != 49390 || got["home"] != 49391 || got["vm"] != 49392 {
		t.Fatalf("%v", got)
	}
	if err := r.Add(Box{Name: "lab", Dest: "h", WebPort: 49392}, nil); err == nil || !strings.Contains(err.Error(), "already used by vm") {
		t.Fatalf("a port another box has: %v", err)
	}
	if shared, inBlock := r.AssignWebPorts(); len(shared)+len(inBlock) != 0 {
		t.Fatalf("a registry with a port per box is left alone: %v %v", shared, inBlock)
	}

	r.boxes = []Box{{Name: "prod", Dest: "h"}, {Name: "home", Dest: "h", WebPort: 50000}, {Name: "vm", Dest: "h", WebPort: 50000}, {Name: "alpha", Dest: "h"}}
	shared, inBlock := r.AssignWebPorts()
	got = map[string]int{}
	for _, b := range r.Boxes() {
		got[b.Name] = b.WebPort
	}
	if strings.Join(shared, ",") != "alpha,prod,vm" || len(inBlock) != 0 || got["home"] != 50000 || got["alpha"] != 49390 || got["prod"] != 49391 || got["vm"] != 49392 {
		t.Fatalf("shared %v, in the block %v, ports %v", shared, inBlock, got)
	}

	r.boxes = []Box{{Name: "prod", Dest: "h"}}
	if shared, inBlock := r.AssignWebPorts(); len(shared)+len(inBlock) != 0 || r.boxes[0].WebPort != 0 {
		t.Fatalf("%v %v %+v", shared, inBlock, r.boxes)
	}
}

// A box's own ports (49380-49389) are never a box's local web port: a VM on this machine forwards them here.
func TestNoLocalWebPortIsOneOfABoxsOwn(t *testing.T) {
	r, _ := newRegistry(t)
	for _, port := range []int{49380, 49384, 49389} {
		err := r.Add(Box{Name: "box-1", Dest: "h", WebPort: port}, nil)
		want := fmt.Sprintf("%d is one of a box's own ports (49380-49389), which a VM on this machine can forward here. Leave out --web-port to use the next free one", port)
		if err == nil || err.Error() != want {
			t.Fatalf("--web-port %d: %v", port, err)
		}
	}
	r.boxes = []Box{{Name: "a", Dest: "h", WebPort: 49390}, {Name: "b", Dest: "h", WebPort: 49392}}
	if got := r.nextWebPort(); got != 49391 {
		t.Fatalf("the next free port is %d", got)
	}

	// every port inside the block moves, in name order; a port above it stays
	r.boxes = []Box{{Name: "my-box", Dest: "h", WebPort: 49381}, {Name: "vm", Dest: "h", WebPort: 49382},
		{Name: "my-box-ip", Dest: "h", WebPort: 49383}, {Name: "vm-2", Dest: "h", WebPort: 49384}, {Name: "home", Dest: "h", WebPort: 50000}}
	shared, inBlock := r.AssignWebPorts()
	got := map[string]int{}
	for _, b := range r.Boxes() {
		got[b.Name] = b.WebPort
	}
	if len(shared) != 0 || strings.Join(inBlock, ",") != "my-box,my-box-ip,vm,vm-2" ||
		got["my-box"] != 49390 || got["my-box-ip"] != 49391 || got["vm"] != 49392 || got["vm-2"] != 49393 || got["home"] != 50000 {
		t.Fatalf("shared %v, in the block %v, ports %v", shared, inBlock, got)
	}

	r.boxes = []Box{{Name: "my-box", Dest: "h", WebPort: 49381}}
	if shared, inBlock := r.AssignWebPorts(); len(shared) != 0 || strings.Join(inBlock, ",") != "my-box" || r.boxes[0].WebPort != 49390 {
		t.Fatalf("one box alone: %v %v %+v", shared, inBlock, r.boxes)
	}
}
