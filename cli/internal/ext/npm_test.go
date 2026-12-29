package ext

import (
	"errors"
	"strings"
	"testing"
)

// A manifest's npm pins (packages.npm), fetched by hostpkg's fetcher into /opt/abox/ID/.

const testSRI = "sha512-FYQAnneVlLmqy862674vvRVkj8yHuZAFHJGV3UCGQxo8aKG58IHPKrspbxruVajnIEpb0t8PeO63H/oW4vJG5A=="

func npmPin(edit func(p map[string]any)) func(m map[string]any) {
	return func(m map[string]any) {
		p := map[string]any{"name": "@scope/tool", "version": "1.2.3", "integrity": map[string]any{"any": testSRI}, "to": "/opt/abox/ext-test/"}
		if edit != nil {
			edit(p)
		}
		section(m, "packages")["npm"] = []any{p}
	}
}

func TestAnNpmPinIsParsed(t *testing.T) {
	if problems := mutated(t, npmPin(nil), nil); len(problems) > 0 {
		t.Fatalf("a valid npm pin: %v", problems)
	}
	perTarget := npmPin(func(p map[string]any) {
		p["name"] = "@scope/tool-{target}"
		p["integrity"] = map[string]any{"linux-x64": testSRI, "linux-arm64": testSRI}
	})
	if problems := mutated(t, perTarget, nil); len(problems) > 0 {
		t.Fatalf("a per-target npm pin: %v", problems)
	}
	only := func(m map[string]any) { m["packages"] = map[string]any{}; npmPin(nil)(m) }
	if problems := mutated(t, only, nil); len(problems) > 0 {
		t.Fatalf("npm without apt: %v", problems)
	}
	n := NpmPackage{Name: "@scope/tool-{target}", Version: "1.2.3", Integrity: map[string]string{"linux-x64": "a", "linux-arm64": "b"}, To: "/opt/abox/x/"}
	if name, sri, ok := n.For("arm64"); !ok || name != "@scope/tool-linux-arm64" || sri != "b" {
		t.Errorf("For(arm64) = %q %q %v", name, sri, ok)
	}
	if _, _, ok := n.For("riscv64"); ok {
		t.Error("For(riscv64): a target the pin has no integrity for")
	}
}

func TestAnNpmPinIsChecked(t *testing.T) {
	cases := []struct {
		name string
		edit func(p map[string]any)
		want string
	}{
		{"a bad name", func(p map[string]any) { p["name"] = "../x" }, `packages.npm[0].name "../x" is not an npm package name`},
		{"a bad version", func(p map[string]any) { p["version"] = "latest" }, `packages.npm[0].version "latest" is not a pinned version`},
		{"a sha1", func(p map[string]any) { p["integrity"] = map[string]any{"any": "sha1-abc"} }, `packages.npm[0].integrity.any must be sha512-BASE64`},
		{"no integrity", func(p map[string]any) { p["integrity"] = map[string]any{} }, `packages.npm[0].integrity is empty`},
		{"an unknown target", func(p map[string]any) { p["integrity"] = map[string]any{"win-x64": testSRI} }, `packages.npm[0].integrity: "win-x64" is not any, linux-x64 or linux-arm64`},
		{"any beside a target", func(p map[string]any) {
			p["integrity"] = map[string]any{"any": testSRI, "linux-x64": testSRI}
		}, `packages.npm[0].integrity: any or the targets, not both`},
		{"targets without {target}", func(p map[string]any) {
			p["integrity"] = map[string]any{"linux-x64": testSRI}
		}, `packages.npm[0].name: a per-target integrity needs {target} in the name`},
		{"outside the extension's folder", func(p map[string]any) { p["to"] = "/opt/abox/other/" }, `packages.npm[0].to "/opt/abox/other/" must be /opt/abox/ext-test/ or below`},
		{"a tree folder", func(p map[string]any) { p["to"] = "/opt/abox/ext-test/../bin/" }, `packages.npm[0].to "/opt/abox/ext-test/../bin/" must be /opt/abox/ext-test/ or below`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := mutated(t, npmPin(c.edit), nil)
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Errorf("got %q, want %q", problems, c.want)
			}
		})
	}
	tree := mutatedAs(t, "runner", func(m map[string]any) {
		for _, k := range []string{"files", "credentials", "services", "provides", "data", "agents", "checks"} {
			delete(m, k)
		}
		m["packages"] = map[string]any{}
		npmPin(func(p map[string]any) { p["to"] = "/opt/abox/runner/" })(m)
	}, nil)
	if !strings.Contains(strings.Join(tree, "\n"), `packages.npm[0].to: /opt/abox/runner is abox's own folder`) {
		t.Errorf("a folder of abox's tree: %q", tree)
	}
	twice := func(m map[string]any) {
		npmPin(nil)(m)
		pk := section(m, "packages")
		pk["npm"] = append(pk["npm"].([]any), pk["npm"].([]any)[0])
	}
	if p := mutated(t, twice, nil); !strings.Contains(strings.Join(p, "\n"), "packages.npm[1].to /opt/abox/ext-test/ is packages.npm[0]'s too") {
		t.Errorf("two pins in one folder: %q", p)
	}
	none := func(m map[string]any) { m["packages"] = map[string]any{} }
	if p := mutated(t, none, nil); !strings.Contains(strings.Join(p, "\n"), "packages: give apt or npm") {
		t.Errorf("empty packages: %q", p)
	}
}

// Installed: the version a folder's marker names, and whether it is one of the pin's own builds.
func TestThePinAFolderHolds(t *testing.T) {
	n := NpmPackage{Name: "@scope/tool-{target}", Version: "1.2.3", Integrity: map[string]string{"linux-x64": testSRI}, To: "/opt/abox/x/"}
	at := func(text string) func(string) ([]byte, error) {
		return func(path string) ([]byte, error) {
			if path != "/d/"+NpmMarker || text == "" {
				return nil, errors.New("no file")
			}
			return []byte(text), nil
		}
	}
	for _, c := range []struct {
		marker, version string
		pinned          bool
	}{
		{"@scope/tool-linux-x64 1.2.3 " + testSRI + "\nbin/tool\n", "1.2.3", true},
		{"@scope/tool-linux-x64 1.2.4 " + testSRI + "\n", "1.2.4", false},
		{"@scope/tool-linux-x64 1.2.3 sha512-other\n", "1.2.3", false},
		{"broken\n", "", false},
		{"", "", false},
	} {
		if v, ok := n.Installed(at(c.marker), "/d"); v != c.version || ok != c.pinned {
			t.Errorf("%q: %q %v, want %q %v", c.marker, v, ok, c.version, c.pinned)
		}
	}
}
