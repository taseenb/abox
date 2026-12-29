package apply

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	replays "github.com/taseenb/abox/cli/internal/golden"
)

// The render pin: every OpenCode file that the opencode extension renders, byte for byte, over a matrix of inputs. Each case
// is a folder of cli/testdata/render: input.json and the files by config-folder path (etc/abox/opencode), home plugin
// configs under agents-home/, paths <ROOT>-relative. A case other than plain holds only the files that differ from
// plain's. ABOX_GOLDEN_UPDATE=1 on extensions/opencode/test/render.test.ts writes them.

type renderInput struct {
	// Config is the deployed configuration (config.json), as JSON.
	Config json.RawMessage `json:"config"`
	// Credentials are the sealed credential names present.
	Credentials []string `json:"credentials"`
	// LayerA is the admin's OpenCode layer by relative path.
	LayerA map[string]string `json:"layer_a"`
	// Prompts are the admin's deployed prompts by relative path.
	Prompts map[string]string `json:"prompts"`
	// Plugins are the extensions' recorded OpenCode plugins.
	Plugins []renderPlugin `json:"plugins"`
}

type renderPlugin struct {
	Ext  string `json:"ext"`
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

func renderCasesDir(t *testing.T) string { return filepath.Join(repo(t), "cli", "testdata", "render") }

func readRenderInput(t *testing.T, dir string) renderInput {
	t.Helper()
	data, err := clitest.ReadGolden(t, filepath.Join(dir, "input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in renderInput
	if err := json.Unmarshal(data, &in); err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	return in
}

// renderCase renders the case as the apply does and returns the files by golden path, <ROOT> for the world's root.
func renderCase(t *testing.T, in renderInput) (map[string]string, *world) {
	t.Helper()
	cfg := string(in.Config)
	w := newWorld(t, cfg, in.Credentials...)
	w.env["PATH"] = os.Getenv("PATH")
	if err := w.b.EnsureRootDir(filepath.Join(w.root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if len(in.LayerA) > 0 {
		src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
		writeFiles(t, src, in.LayerA, 0o700, 0o600)
		w.b.AdminSource = src
		la, err := w.b.sourceAdmin(w.b.P.ConfigDeployed)
		if err != nil {
			t.Fatalf("%v %s", err, w.err.String())
		}
		if err := w.b.DeployAdmin(la); err != nil {
			t.Fatalf("%v %s", err, w.err.String())
		}
	}
	if len(in.Prompts) > 0 {
		writeFiles(t, PromptsDeployed(w.b.P), in.Prompts, 0o755, 0o444)
	}
	if len(in.Plugins) > 0 {
		exts := map[string][]string{}
		var ids []string
		for _, p := range in.Plugins {
			if exts[p.Ext] == nil {
				ids = append(ids, p.Ext)
			}
			exts[p.Ext] = append(exts[p.Ext], fmt.Sprintf(`{"n":%d,"kind":"plugin","key":%q,"data":{"sha256":%q,"dir":%q},"undo":"remove","gen":1}`,
				len(exts[p.Ext])+1, p.Name, strings.Repeat("a", 64), p.Dir))
		}
		var recs []string
		for _, id := range ids {
			recs = append(recs, fmt.Sprintf(`%q:{"v":3,"origin":"abox","version":"0.0.0","status":"installed","journal":[%s]}`, id, strings.Join(exts[id], ",")))
		}
		instance := `{"schema":"abox/instance@1","schema_version":1,"extensions":{` + strings.Join(recs, ",") + "}}\n"
		if err := os.WriteFile(w.b.P.Instance, []byte(instance), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := w.b.Agents().Home
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("render: %v %s", err, w.err.String())
	}
	got := map[string]string{}
	// abox's own MCP server's folder (~/.abox/mcp/) is the tree's source, placed, not rendered (extmcp_test.go)
	placed := filepath.Join(home, ".abox", "mcp")
	collect := func(dir, prefix string) {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && p == placed {
				return filepath.SkipDir
			}
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			got[prefix+filepath.ToSlash(rel)] = w.norm(string(data))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	collect(ocDir(w.b), "")
	collect(home, "agents-home/")
	return got, w
}

func writeFiles(t *testing.T, dir string, files map[string]string, dirMode, mode os.FileMode) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), dirMode); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

func goldenFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if plain := filepath.Join(filepath.Dir(dir), "plain"); dir != plain {
		out = goldenFiles(t, plain)
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "input.json" {
			return nil
		}
		data, err := clitest.ReadGolden(t, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func renderCaseDirs(t *testing.T) []string {
	t.Helper()
	inputs, err := filepath.Glob(filepath.Join(renderCasesDir(t), "*", "input.json"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no render cases: %v", err)
	}
	var dirs []string
	for _, in := range inputs {
		dirs = append(dirs, filepath.Dir(in))
	}
	sort.Strings(dirs)
	return dirs
}

func TestOpenCodeRenderIsThePinnedBytes(t *testing.T) {
	for _, dir := range renderCaseDirs(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			got, _ := renderCase(t, readRenderInput(t, dir))
			want := goldenFiles(t, dir)
			var names []string
			for rel := range got {
				names = append(names, rel)
			}
			for rel := range want {
				if _, ok := got[rel]; !ok {
					names = append(names, rel)
				}
			}
			sort.Strings(names)
			for _, rel := range names {
				g, gok := got[rel]
				w, wok := want[rel]
				switch {
				case !gok:
					t.Errorf("%s: recorded, not rendered", rel)
				case !wok:
					t.Errorf("%s: rendered, not recorded", rel)
				case g != w:
					t.Errorf("%s differs:\n%s", rel, lineDiff(w, g))
				}
			}
		})
	}
}

// The goldens hold no host detail: no absolute path but <ROOT>'s, no architecture, no time of the recording.
func TestThePinnedBytesHoldNoHostDetail(t *testing.T) {
	for _, dir := range renderCaseDirs(t) {
		for rel, content := range goldenFiles(t, dir) {
			for _, bad := range []string{"/Users/", "/tmp/", "/var/folders/", "amd64", "arm64", "x86_64", "aarch64", repo(t)} {
				if strings.Contains(content, bad) {
					t.Errorf("%s/%s holds %q", filepath.Base(dir), rel, bad)
				}
			}
		}
	}
}

// The opencode.jsonc of more configurations (models, variants, roles, providers, unicode): golden/box/opencode holds each
// as its change from model-only's. ABOX_GOLDEN_UPDATE=1 writes them. The one that the check refuses is cmds/config's.
func TestTheRecordedOpenCodeBodiesAreTheRendersOnes(t *testing.T) {
	const base = "opencode/model-only"
	dir := clitest.BoxGoldenDir(t)
	render := func(t *testing.T, name string) string {
		config, err := clitest.ReadGolden(t, filepath.Join(dir, "fixtures", "config", "render-"+name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		w := newWorld(t, string(config))
		w.env["PATH"] = os.Getenv("PATH")
		if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
			t.Fatalf("%v %s", err, w.err.String())
		}
		got, _ := os.ReadFile(filepath.Join(ocDir(w.b), "opencode.jsonc"))
		return "# fixture: render-" + name + ".json\n# exit: 0\n--- stdout\n" + w.norm(string(got)) + "--- stderr\n"
	}
	for _, name := range []string{"model-only", "empty-models", "no-model", "providers", "roles", "roles-no-default", "seeded", "small-only",
		"unicode", "variant", "variant-small"} {
		t.Run(name, func(t *testing.T) {
			got := render(t, name)
			file := filepath.Join(dir, "opencode", name+".txt")
			if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
				bases := map[string]string{}
				if "opencode/"+name != base {
					bases[base] = render(t, "model-only")
				}
				if err := os.WriteFile(file, []byte(replays.Pack(got, bases)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			clitest.Seen(t, file)
			want, err := replays.Read(dir, "opencode/"+name)
			if err != nil {
				t.Fatal(err)
			}
			if diff := replays.Differences(want, got); diff != "" {
				t.Errorf("%s:\n%s", name, diff)
			}
		})
	}
}
