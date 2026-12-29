package apply

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func layerFixture(t *testing.T, dir string, extra map[string]string) {
	t.Helper()
	files := map[string]string{
		"agents/docs-writer.md": "---\ndescription: writes the docs\nmode: subagent\n---\nYou write docs.\n",
		"commands/deploy.md":    "---\ndescription: deploy the preview\n---\nDeploy $ARGUMENTS\n",
		"plugins/notify.js":     "export default { id: \"notify\", setup: async () => ({}) }\n",
		"opencode.jsonc": `{
  "mcp": {"servers": {"files": {"type": "local", "command": ["npx", "files-mcp"]}}},
  "instructions": ["agents/docs-writer.md", "https://example.com/style.md"],
}
`,
	}
	for k, v := range extra {
		if v == "" {
			delete(files, k)
		} else {
			files[k] = v
		}
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func listing(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, _ := d.Info()
		if d.IsDir() {
			lines = append(lines, rel+"/")
		} else {
			lines = append(lines, rel+" "+info.Mode().Perm().String())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

func TestTheMergedTreeAndConfigAreTheRecordedOnes(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "provider_deepseek")
	w.env["PATH"] = os.Getenv("PATH")
	if err := os.MkdirAll(w.b.Agents().Home, 0o750); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
	layerFixture(t, src, nil)
	w.b.AdminSource = src
	la, err := w.b.sourceAdmin(w.b.P.ConfigDeployed)
	if err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	if err := w.b.EnsureRootDir(filepath.Join(w.root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.b.DeployAdmin(la); err != nil {
		t.Fatal(err)
	}
	dir := ocDir(w.b)
	// a hand-placed agent, a stray plugin, a file under a recorded plugin's name and a singular directory OpenCode reads
	instance := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"hindsight":{"v":3,"origin":"abox","version":"2.0.0",` +
		`"status":"installed","journal":[{"n":1,"kind":"plugin","key":"hindsight-opencode2","data":{"sha256":"` + strings.Repeat("a", 64) +
		`","dir":"~/.hindsight/coding-agents"},"undo":"remove","gen":1}]}}}` + "\n"
	if err := os.WriteFile(w.b.P.Instance, []byte(instance), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"agents/by-hand.md": "x", "plugins/stray.js": "x",
		"plugins/hindsight-opencode2.js": "export { default } from \"x\"\n", "command/old.md": "x"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	withMemory := withExtension(t, string(deployed), "hindsight", "{}")
	if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(withMemory), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	rendered, _ := os.ReadFile(filepath.Join(dir, "opencode.jsonc"))
	doc, err := box.ParseDoc(box.StripJSONC(rendered))
	if err != nil {
		t.Fatal(err)
	}
	merged := box.NewObject()
	for _, k := range []string{"instructions", "skills", "plugins", "mcp"} {
		merged.Set(k, box.FieldOf(doc, k))
	}
	var tree []string
	for _, l := range strings.Split(strings.TrimSuffix(listing(t, dir), "\n"), "\n") {
		parts := strings.Split(strings.Fields(l)[0], "/")
		if strings.HasPrefix(l, "opencode.jsonc") || strings.HasPrefix(l, "provider-env") ||
			(parts[0] == "skills" && len(parts) > 2 && parts[1] != "review-checklist" && !(len(parts) == 3 && parts[2] == "")) {
			continue
		}
		tree = append(tree, l)
	}
	got := "## /etc/abox/opencode-admin\n" + listing(t, w.b.AdminDeployed()) + "## /etc/abox/opencode\n" + strings.Join(tree, "\n") +
		"\n## opencode.jsonc (instructions, skills, plugins, mcp)\n" + w.norm(string(box.Format(merged)))
	path := filepath.Join(repo(t), "cli", "testdata", "golden", "layer-a", "merged.txt")
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := clitest.ReadGolden(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("the merged tree and config differ from %s:\n%s", path, lineDiff(string(want), got))
	}
	if err := os.WriteFile(w.b.P.ConfigDeployed, deployed, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	if _, err := os.Lstat(filepath.Join(dir, "skills")); !os.IsNotExist(err) {
		t.Errorf("the managed tree has skills/: %v", err)
	}
}

func TestThePlanNamesThePiecesThatChange(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "provider_deepseek")
	src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
	layerFixture(t, src, nil)
	w.b.AdminSource = src
	la, err := w.b.sourceAdmin(w.b.P.ConfigDeployed)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.b.EnsureRootDir(filepath.Join(w.root, "etc", "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.b.DeployAdmin(la); err != nil {
		t.Fatal(err)
	}
	w.env["PATH"] = os.Getenv("PATH")
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	layerFixture(t, src, map[string]string{"agents/docs-writer.md": "---\ndescription: writes better docs\n---\nYou write docs.\n",
		"commands/deploy.md": "", "agents/triage-helper.md": "---\ndescription: helps triage\nmode: subagent\n---\nYou help.\n"})
	if err := os.Remove(filepath.Join(src, "commands", "deploy.md")); err != nil {
		t.Fatal(err)
	}
	la, err = w.b.sourceAdmin(w.b.P.ConfigDeployed)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(w.b.P.ConfigDeployed)
	writeFile(t, filepath.Join(w.b.P.Systemd, serverUnit), "unit\n")
	w.out.Reset()
	w.b.diffSummary(w.b.P.ConfigDeployed, data, la)
	got := w.norm(w.out.String())
	for _, want := range []string{"   your admin files (<ROOT>/home/tester/.abox/opencode):\n" +
		"    ~ agent docs-writer\n    + agent triage-helper\n    - command deploy\n",
		"   abox-opencode.service: restart (commands)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("plan:\n%s\nwant %q", got, want)
		}
	}
	if AdminChanges(w.b.deployedAdmin(), w.b.deployedAdmin(), w.b.harnessAdmin()) != nil {
		t.Error("the same layer has changes")
	}
}

func TestDeployingTheLayer(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
	layerFixture(t, src, nil)
	w.b.AdminSource = src
	la, err := w.b.sourceAdmin(w.b.P.ConfigDeployed)
	if err != nil {
		t.Fatal(err)
	}
	before := serverInputs(t, w)
	if err := w.b.DeployAdmin(la); err != nil {
		t.Fatal(err)
	}
	dest := w.b.AdminDeployed()
	if info, err := os.Stat(filepath.Join(dest, "agents", "docs-writer.md")); err != nil || info.Mode().Perm() != 0o444 {
		t.Errorf("deployed file %v %v", info, err)
	}
	for _, gone := range []string{dest + ".new", dest + ".old"} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s left behind", gone)
		}
	}
	if after := serverInputs(t, w); !maps.Equal(after, before) {
		t.Errorf("the deployed copy changed the server's inputs: %v", after)
	}
	w.out.Reset()
	if err := w.b.DeployAdmin(la); err != nil || !strings.Contains(w.out.String(), "are up to date") {
		t.Errorf("again: %v %q", err, w.out.String())
	}
	// a swap that fails halfway leaves the tree that was deployed
	writeFile(t, filepath.Join(src, "agents", "docs-writer.md"), "---\ndescription: Another.\nmode: subagent\n---\nOther words.\n")
	if la, err = w.b.sourceAdmin(w.b.P.ConfigDeployed); err != nil {
		t.Fatal(err)
	}
	files := w.b.S.FS
	w.b.S.FS = &secondRenameFails{FS: files}
	if err := w.b.DeployAdmin(la); err == nil {
		t.Error("the swap did not fail")
	}
	w.b.S.FS = files
	if data, err := os.ReadFile(filepath.Join(dest, "agents", "docs-writer.md")); err != nil || strings.Contains(string(data), "Other words") {
		t.Errorf("after a failed swap: %q %v", data, err)
	}
	if err := w.b.DeployAdmin(&AdminSet{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest); err == nil {
		t.Errorf("an empty layer left %s", dest)
	}
}

// An extension's skills/NAME/SKILL.md is copied once the configuration asks for the extension.
func TestAnExtensionsSkillIsItsConfiguredFolders(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	w.b.Src = t.TempDir()
	if err := os.MkdirAll(filepath.Join(w.b.Src, "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cp", "-R", filepath.Join("..", "ext", "testdata", "ext-test"), filepath.Join(w.b.Src, "extensions")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := w.b.extensionSkills(); len(got) != 0 {
		t.Errorf("not configured: %v", got)
	}
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(withExtension(t, string(deployed), "ext-test", "{}")), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []extSkill{{"ext-test", filepath.Join(w.b.Src, "extensions", "ext-test", "skills", "ext-test"), "ext-test"}}
	if got := w.b.extensionSkills(); !reflect.DeepEqual(got, want) {
		t.Errorf("configured: %v, want %v", got, want)
	}
}

// An invalid admin file refuses the apply before any deploy; an unparseable plugin is refused by node --check.
func TestAnInvalidLayerRefusesTheApply(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
	layerFixture(t, src, map[string]string{"agents/lead.md": "---\ndescription: x\n---\n"})
	w.b.AdminSource = src
	deployed, _ := os.ReadFile(w.b.P.ConfigDeployed)
	source := filepath.Join(w.root, "admin.json")
	if err := os.WriteFile(source, []byte(strings.Replace(string(deployed), `"prefix": "/abox"`, `"prefix": "/box"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	err := w.b.Apply(source, false)
	if err != ErrAdminInvalid || !strings.Contains(w.norm(w.err.String()), "<ROOT>/home/tester/.abox/opencode/agents/lead.md: the agent name lead is reserved by abox or OpenCode") {
		t.Errorf("%v %s", err, w.err.String())
	}
	if now, _ := os.ReadFile(w.b.P.ConfigDeployed); string(now) != string(deployed) {
		t.Error("the config was deployed")
	}

	f := &systest.FakeRunner{}
	f.On("env").Exits(1).Complains("notify.js:1\nexport default {\nSyntaxError: Unexpected end of input\n")
	w.b.S.Runner = f
	w.err.Reset()
	if err := w.b.CheckScripts(mustLayer(t, w, src, map[string]string{"agents/lead.md": ""}).Files()); err != ErrAdminInvalid ||
		!strings.Contains(w.norm(w.err.String()), "<ROOT>/home/tester/.abox/opencode/plugins/notify.js: node --check failed:") {
		t.Errorf("%v %s", err, w.err.String())
	}
	if calls := f.Calls(); len(calls) != 1 || !strings.Contains(calls[0], "node --check") {
		t.Errorf("calls %q", calls)
	}
}

func mustLayer(t *testing.T, w *world, src string, extra map[string]string) *AdminSet {
	t.Helper()
	if extra != nil {
		for k, v := range extra {
			if v == "" {
				_ = os.Remove(filepath.Join(src, filepath.FromSlash(k)))
			}
		}
	}
	la, problems, err := w.b.ReadAdmin(src)
	if err != nil || problems != nil {
		t.Fatalf("%v %q", err, problems)
	}
	return la
}

// An editor's droppings beside the admin's files are not part of the layer.
func TestEditorDroppingsAreNotPartOfTheLayer(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"))
	src := filepath.Join(w.root, "home", "tester", ".abox", "opencode")
	layerFixture(t, src, map[string]string{
		"agents/docs-writer.md~": "old", "agents/#docs-writer.md#": "autosave", "agents/.docs-writer.md.swp": "swap",
		"commands/.deploy.md.swo": "swap", "plugins/notify.js~": "old", ".DS_Store": "x",
	})
	if err := os.Symlink("tester@box.12345", filepath.Join(src, "commands", ".#deploy.md")); err != nil {
		t.Fatal(err)
	}
	la, problems, err := w.b.ReadAdmin(src)
	if err != nil || problems != nil {
		t.Fatalf("%v %q", err, problems)
	}
	var got []string
	for _, f := range la.Files() {
		got = append(got, f.Path)
	}
	want := "agents/docs-writer.md commands/deploy.md opencode.jsonc plugins/notify.js"
	if strings.Join(got, " ") != want {
		t.Errorf("files %q", got)
	}
}
