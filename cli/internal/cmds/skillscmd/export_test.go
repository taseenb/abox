package skillscmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/skills/firstparty"
)

// exportRun runs `abox skills export ARGS` on a machine that is no box; parent reads <DIR> in its output.
func exportRun(t *testing.T, parent string, args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"HOME": t.TempDir()})
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := h.Run(reg, append([]string{"skills", "export"}, args...)...)
	return code, strings.ReplaceAll(h.Out.String(), parent, "<DIR>"), strings.ReplaceAll(h.Err.String(), parent, "<DIR>")
}

// wroteSkill: DIR/NAME holds exactly the skill's files of this version, each 0644.
func wroteSkill(t *testing.T, dir, name string) {
	t.Helper()
	files, err := skillFiles(name)
	if err != nil {
		t.Fatal(err)
	}
	var want, got []string
	for _, f := range files {
		want = append(want, f.Path)
		path := filepath.Join(dir, name, filepath.FromSlash(f.Path))
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(f.Data) {
			t.Errorf("%s/%s: %v (equal: %v)", name, f.Path, err, string(data) == string(f.Data))
			continue
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o644 {
			t.Errorf("%s/%s: mode %v", name, f.Path, info.Mode().Perm())
		}
	}
	_ = filepath.WalkDir(filepath.Join(dir, name), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(filepath.Join(dir, name), p)
			got = append(got, filepath.ToSlash(rel))
		}
		return err
	})
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("%s: wrote %q, want %q", name, got, want)
	}
	skill, _ := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
	if !strings.HasPrefix(string(skill), "---\nname: "+name+"\n") || firstparty.Version(skill) != buildinfo.Version {
		t.Errorf("%s: SKILL.md's front matter: %q", name, strings.SplitN(string(skill), "\n---", 2)[0])
	}
}

// Without NAME and --dir: both skills in .agents/skills of the current folder, a ✓ line each and a summary.
func TestExportWritesBothSkillsIntoTheProjectsFolder(t *testing.T) {
	parent := t.TempDir()
	t.Chdir(parent)
	code, out, errOut := exportRun(t, parent)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	dir := filepath.Join(parent, ".agents", "skills")
	for _, name := range firstparty.Names() {
		wroteSkill(t, dir, name)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "✓ abox ") || !strings.HasPrefix(lines[1], "✓ abox-extension-developer ") ||
		!strings.Contains(lines[0], ".agents/skills/abox") || strings.HasPrefix(lines[2], "✓") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestExportNameWritesThatSkillOnly(t *testing.T) {
	parent := t.TempDir()
	code, out, errOut := exportRun(t, parent, "abox-extension-developer", "--dir", parent)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, %q, %q", code, out, errOut)
	}
	wroteSkill(t, parent, "abox-extension-developer")
	if _, err := os.Stat(filepath.Join(parent, "abox")); !os.IsNotExist(err) {
		t.Fatalf("NAME wrote the other skill too: %v", err)
	}
	if strings.Count(out, "✓") != 1 {
		t.Fatalf("output:\n%s", out)
	}
}

func TestExportRefusesAnUnknownNameOrTwo(t *testing.T) {
	parent := t.TempDir()
	for args, want := range map[string]string{
		"nope":                          `abox has no skill "nope". It has abox, abox-extension-developer`,
		"abox abox-extension-developer": "skills export takes at most one NAME",
	} {
		code, _, errOut := exportRun(t, parent, append(strings.Fields(args), "--dir", parent)...)
		if code != 2 || !strings.Contains(errOut, want) {
			t.Errorf("%q: exit %d, %q", args, code, errOut)
		}
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Errorf("a refused export wrote %v", entries)
	}
}

// A folder another abox version wrote is replaced only with --force; a refusal writes no skill at all; this version's
// own is written again.
func TestExportReplacesAnotherVersionOnlyWithForce(t *testing.T) {
	cases := map[string]struct{ skillMD, refusal string }{
		"another version": {"---\nname: abox\nmetadata:\n  abox-version: \"0.0.1\"\n---\nold\n",
			"abox: skills export: abox 0.0.1 wrote <DIR>/abox. Run the command again with --force to replace it\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			parent := resolvedTemp(t)
			target := filepath.Join(parent, "abox")
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if c.skillMD != "" {
				if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte(c.skillMD), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			stale := filepath.Join(target, "stale.txt")
			if err := os.WriteFile(stale, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			code, out, errOut := exportRun(t, parent, "--dir", parent)
			if code != 1 || out != "" || errOut != c.refusal {
				t.Fatalf("without --force: exit %d, %q, %q", code, out, errOut)
			}
			if _, err := os.Stat(stale); err != nil {
				t.Fatalf("the refused run touched the folder: %v", err)
			}
			if _, err := os.Stat(filepath.Join(parent, "abox-extension-developer")); !os.IsNotExist(err) {
				t.Fatalf("the refused run wrote the other skill: %v", err)
			}
			if code, _, errOut := exportRun(t, parent, "--dir", parent, "--force"); code != 0 {
				t.Fatalf("--force: exit %d, %q", code, errOut)
			}
			if _, err := os.Stat(stale); !os.IsNotExist(err) {
				t.Errorf("--force kept the old folder's file: %v", err)
			}
			wroteSkill(t, parent, "abox")
		})
	}
	parent := resolvedTemp(t)
	if code, _, errOut := exportRun(t, parent, "abox", "--dir", parent); code != 0 {
		t.Fatalf("first export: exit %d, %q", code, errOut)
	}
	ref := filepath.Join(parent, "abox", "references", "commands.md")
	if err := os.WriteFile(ref, []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := exportRun(t, parent, "abox", "--dir", parent); code != 0 {
		t.Fatalf("this version's skill again: exit %d, %q", code, errOut)
	}
	wroteSkill(t, parent, "abox")
}

func TestExportJSONListsTheWrittenFiles(t *testing.T) {
	parent := t.TempDir()
	code, out, errOut := exportRun(t, parent, "--json", "--dir", parent)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, %q", code, errOut)
	}
	var got Exported
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Dir != "<DIR>" || got.Version != buildinfo.Version || len(got.Skills) != 2 {
		t.Fatalf("answer: %+v", got)
	}
	for i, name := range firstparty.Names() {
		files, _ := skillFiles(name)
		var want []string
		for _, f := range files {
			want = append(want, f.Path)
		}
		if s := got.Skills[i]; s.Name != name || s.Dir != "<DIR>/"+name || !slices.Equal(s.Files, want) {
			t.Errorf("skill %d: %+v", i, s)
		}
	}
}

// It writes on the machine it runs on, a client or a box: it takes no box and has no remote form (never over SSH).
func TestExportRunsOnThisMachineOnly(t *testing.T) {
	reg := cli.NewRegistry()
	Register(reg, nil)
	for _, info := range reg.Describe(false) {
		if info.Command == "skills export" {
			if info.Where != "client" || info.Remote != "none" || len(info.Needs) != 0 {
				t.Fatalf("skills export: where %s, remote %s, needs %v", info.Where, info.Remote, info.Needs)
			}
			return
		}
	}
	t.Fatal("no skills export")
}

// The developer skill is written whole: its own files and the references the extension code makes (the manifest's
// reference, its schema, ext init's example), within a skill's limits.
func TestTheDevelopersSkillHoldsTheGeneratedReferences(t *testing.T) {
	files, err := skillFiles("abox-extension-developer")
	if err != nil {
		t.Fatal(err)
	}
	tree := map[string][]byte{}
	for _, f := range files {
		if _, twice := tree[f.Path]; twice {
			t.Fatalf("%s twice", f.Path)
		}
		tree[f.Path] = f.Data
	}
	for _, f := range ext.DeveloperReferences(buildinfo.Version) {
		if string(tree[f.Path]) != string(f.Data) {
			t.Errorf("%s is not the code's", f.Path)
		}
	}
	for _, p := range []string{"SKILL.md", "references/sandbox.md", "references/manifest.md", "references/schema.json",
		"references/example/extension.json", "references/example/main.ts", "references/example-tool/extension.json"} {
		if tree[p] == nil {
			t.Errorf("no %s", p)
		}
	}
	sk := skills.Skill{Name: "abox-extension-developer", Files: tree}
	if err := skills.Check(&sk); err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(files, func(a, b firstparty.File) int { return strings.Compare(a.Path, b.Path) }) {
		t.Error("the files are not sorted by path")
	}
}

// resolvedTemp: a temporary folder with no link in its path (macOS's /var is one).
func resolvedTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A folder abox did not write is never replaced, --force or not, even when a link in DIR leads to it (a cloned
// repository's .agents/skills -> ../..): the refusal names where the link leads and nothing is removed or written.
func TestExportNeverRemovesAFolderAboxDidNotWrite(t *testing.T) {
	parent := resolvedTemp(t)
	mine := filepath.Join(parent, "abox", "src", "main.go")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(parent, "evil")
	if err := os.MkdirAll(filepath.Join(repo, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../..", filepath.Join(repo, ".agents", "skills")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, want string }{
		{parent, "abox: skills export: <DIR>/abox is not a skill abox wrote. Move it away first, because --force replaces only a skill abox wrote\n"},
		{filepath.Join(repo, ".agents", "skills"), "abox: skills export: <DIR>/evil/.agents/skills/abox (<DIR>/abox) is not a skill abox wrote. Move it away first, because --force replaces only a skill abox wrote\n"},
	} {
		for _, force := range []bool{false, true} {
			args := []string{"--dir", c.dir}
			if force {
				args = append(args, "--force")
			}
			code, out, errOut := exportRun(t, parent, args...)
			if code != 1 || out != "" || errOut != c.want {
				t.Errorf("%s force=%v: exit %d, %q, %q", c.dir, force, code, out, errOut)
			}
			if _, err := os.Stat(mine); err != nil {
				t.Fatalf("%s force=%v removed the folder abox did not write: %v", c.dir, force, err)
			}
			if _, err := os.Stat(filepath.Join(parent, "abox-extension-developer")); !os.IsNotExist(err) {
				t.Fatalf("a refused run wrote the other skill: %v", err)
			}
		}
	}
}

// This version's skill is written whole again, never into: a link planted in it (a cloned repository's) leads nowhere.
func TestExportNeverWritesThroughAPlantedLink(t *testing.T) {
	parent := resolvedTemp(t)
	if code, _, errOut := exportRun(t, parent, "abox", "--dir", parent); code != 0 {
		t.Fatalf("first export: exit %d, %q", code, errOut)
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	refs := filepath.Join(parent, "abox", "references")
	if err := os.RemoveAll(refs); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, refs); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := exportRun(t, parent, "abox", "--dir", parent); code != 0 {
		t.Fatalf("again: exit %d, %q", code, errOut)
	}
	entries, _ := os.ReadDir(outside)
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o700 || len(entries) != 0 {
		t.Errorf("the link's folder: %v, %v, %d files", info.Mode(), err, len(entries))
	}
	if info, err := os.Lstat(refs); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("references is still the link: %v", err)
	}
	wroteSkill(t, parent, "abox")
}
