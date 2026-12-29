package clitest

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// WithHarness copies extensions/ID into ROOT/opt/abox/extensions/ID: a model choice needs the catalog to validate.
func WithHarness(t testing.TB, root, id string) {
	t.Helper()
	src := filepath.Join(filepath.Dir(filepath.Dir(BoxGoldenDir(t))), "..", "..", "extensions", id)
	dst := filepath.Join(root, "opt", "abox", "extensions", id)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The harnesses a test box can have: each one's manifest and the unit it names (the core derives it).
var StubH = HarnessFixture{ID: "stubharness", Manifest: "cli/internal/ext/testdata/stubharness/stubharness/extension.json"}

// ReleaseHarness: the release's harness extension id's fixture (its manifest as the release ships it).
func ReleaseHarness(id string) HarnessFixture {
	return HarnessFixture{ID: id, Manifest: "extensions/" + id + "/extension.json"}
}

type HarnessFixture struct{ ID, Manifest string }

// ActiveHarness makes root a box whose harness is h, as an install leaves it, with unit in place.
func ActiveHarness(t testing.TB, root string, h HarnessFixture, unit string) {
	t.Helper()
	extensions := map[string]any{}
	if h != StubH {
		extensions[h.ID] = map[string]any{}
	}
	harnessBox(t, root, map[string]any{"schema_version": 4, "extensions": extensions},
		map[string]any{h.ID: HarnessRecord(t, h)}, unit)
}

// TwoHarnesses makes root a box with two release harnesses installed, def its default (the configuration's root
// harness) and other beside it, with each unit in place (ReleaseUnit). The configuration is the file an add leaves,
// written, not validated.
func TwoHarnesses(t testing.TB, root string, def, other HarnessFixture) {
	t.Helper()
	config := map[string]any{"schema_version": 4, "harness": def.ID,
		"extensions": map[string]any{def.ID: map[string]any{}, other.ID: map[string]any{}}}
	harnessBox(t, root, config, map[string]any{def.ID: HarnessRecord(t, def), other.ID: HarnessRecord(t, other)},
		ReleaseUnit(def.ID), ReleaseUnit(other.ID))
}

// ReleaseUnit: the unit of release harness id's fixture (abox-ID.service).
func ReleaseUnit(id string) string { return "abox-" + id + ".service" }

func harnessBox(t testing.TB, root string, config, records map[string]any, units ...string) {
	t.Helper()
	instance, _ := json.Marshal(map[string]any{"schema": "abox/instance@1", "schema_version": 1, "extensions": records})
	data, _ := json.Marshal(config)
	files := map[string][]byte{
		filepath.Join(root, "etc", "abox", "instance.json"): append(instance, '\n'),
		filepath.Join(root, "etc", "abox", "config.json"):   append(data, '\n'),
	}
	for _, unit := range units {
		files[filepath.Join(root, "etc", "systemd", "system", unit)] = []byte("[Unit]\n")
	}
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func HarnessRecord(t testing.TB, h HarnessFixture) json.RawMessage {
	t.Helper()
	repo := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(BoxGoldenDir(t)))))
	manifest, err := os.ReadFile(filepath.Join(repo, h.Manifest))
	if err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(map[string]any{"v": 3, "origin": "abox", "version": "1.0.0", "status": "installed",
		"manifest": json.RawMessage(manifest)})
	return record
}
