package extcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// An outside extension is staged, shown on the consent screen (default no), installed only as staged.

func fixture(t *testing.T) string {
	t.Helper()
	from, err := filepath.Abs(filepath.Join("..", "..", "..", "testdata", "outside", "outside-hello"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "outside-hello")
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fixtureDigest(t *testing.T, dir string) string {
	t.Helper()
	tree, err := exttree.FromDir(t.Context(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	return tree.Digest
}

func (w *world) catalog() string { return filepath.Join(w.root, "var", "lib", "abox", "extensions") }

func (w *world) stagedDirs() []string {
	w.t.Helper()
	entries, _ := os.ReadDir(filepath.Join(w.catalog(), ext.StagedDir))
	var out []string
	for _, e := range entries {
		if e.Name() != ext.PrevDir { // the previous trees an update kept are not staged
			out = append(out, e.Name())
		}
	}
	return out
}

func answers(a ...string) func(h *clitest.Harness) {
	return func(h *clitest.Harness) { h.Prompt.Answers = a }
}

func TestAddFromAFolderShowsTheConsentAndDeclinesByDefault(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	before := w.extensions()
	code, out, errOut := w.run(answers(""), "ext", "add", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	clitest.Golden(t, "add-from-declined.txt", strings.ReplaceAll(out, digest, "<DIGEST>"))
	if q := w.h.Prompt.Questions; !slices.Equal(q, []string{"Install outside-hello? [y/N] "}) {
		t.Errorf("questions %q", q)
	}
	if w.extensions() != before || len(w.applies) != 0 {
		t.Errorf("declined, yet the config is %s and %d applies ran", w.extensions(), len(w.applies))
	}
	hex := strings.TrimPrefix(digest, "sha256:")
	if got := w.stagedDirs(); !slices.Equal(got, []string{hex}) {
		t.Fatalf("staged %q", got)
	}
	src, err := ext.ParseSource([]byte(w.read(filepath.Join(w.catalog(), ext.StagedDir, hex, ext.SourceFile))))
	if err != nil || src.Kind != "dir" || src.Location != "outside-hello" || src.Digest != digest || src.Via != "cli" || src.Files != 3 {
		t.Fatalf("source %+v %v", src, err)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("the catalog has the declined extension: %v", err)
	}
}

func TestAddFromAFolderInstallsTheStagedTreeOnYes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	code, out, errOut := w.run(answers("y"), "ext", "add", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.HasSuffix(out, "\n✓ Installed outside-hello · nothing to restart\nadded outside-hello\n"+"Run sudo abox ext status outside-hello to see its health\n") {
		t.Errorf("out:\n%s", out)
	}
	if !slices.Equal(w.applies, []bool{false}) || !strings.Contains(w.extensions(), `"outside-hello":{}`) {
		t.Fatalf("applies %v, config %s", w.applies, w.extensions())
	}
	entry := filepath.Join(w.catalog(), "outside-hello")
	src, err := ext.ParseSource([]byte(w.read(filepath.Join(entry, ext.SourceFile))))
	if err != nil || src.Digest != digest || src.AddedAt != clitest.Now.Format(time.RFC3339) {
		t.Fatalf("source %+v %v", src, err)
	}
	if got := ext.DigestFiles(readFiles(t, filepath.Join(entry, ext.OutsideTree))); got != digest {
		t.Errorf("the catalog's tree is %s", got)
	}
	if len(w.stagedDirs()) != 0 {
		t.Errorf("staged %q", w.stagedDirs())
	}
	want := map[string]any{"id": "outside-hello", "tree": digest, "step": "apply"}
	if lines := w.trail(); len(lines) != 2 || lines[0].Op != "ext.stage" || lines[1].Op != "ext.stage" || !equalArgs(lines[1].Args, want) ||
		lines[1].Outcome != "ok" {
		t.Errorf("the trail %+v", lines)
	}
	if code, out, _ := w.run(nil, "ext", "list"); code != 0 || !strings.Contains(out, "outside-hello") {
		t.Errorf("list: %d %s", code, out)
	}
}

func equalArgs(a, b map[string]any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

func readFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)] = data
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestAScriptedAddFromOutsideNeedsTheDigestItReviewed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	before := w.extensions()
	if code, _, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes"); code != 2 ||
		!strings.Contains(errOut, "an outside extension needs --digest with --yes. Run abox ext validate to print it") {
		t.Errorf("--yes alone: %d %q", code, errOut)
	}
	other := "sha256:" + strings.Repeat("0", 64)
	code, _, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", other)
	if code != 1 || !strings.Contains(errOut, "the tree's digest is "+digest+", not "+other+", so nothing was added") {
		t.Errorf("another digest: %d %q", code, errOut)
	}
	if w.extensions() != before || len(w.applies) != 0 {
		t.Fatalf("refused, yet the config is %s", w.extensions())
	}
	code, out, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", digest)
	if code != 0 || len(w.h.Prompt.Questions) != 0 || !strings.Contains(w.extensions(), `"outside-hello":{}`) {
		t.Fatalf("its digest: %d %q %q %s", code, out, errOut, w.extensions())
	}
	if !strings.Contains(out, "Outside extension outside-hello 1.0.0") {
		t.Errorf("the consent is still shown:\n%s", out)
	}
}

func TestAddFromJSONShowsWhatWouldBeInstalledAndAddsOnlyWithItsDigest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	code, out, errOut := w.run(nil, "ext", "add", "--json", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var c AddedFrom
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !c.OK || c.ID != "outside-hello" || c.Digest != digest || c.Staged != strings.TrimPrefix(digest, "sha256:") || c.Added != nil ||
		c.Plan == nil || !c.Plan.Valid || len(w.applies) != 0 {
		t.Fatalf("%+v", c)
	}
	// the plan's digest covers the release's extensions too, so it moves with any change to them: the golden masks it, and
	// the plan is checked by its fields; the icon's path and size, never its data URL (the web's consent reads that from
	// the ops)
	if c.Icon == nil || c.Icon.Path != "icon.png" || c.Icon.Bytes == 0 || c.Icon.Data != "" {
		t.Errorf("the icon: %+v", c.Icon)
	}
	masked := strings.NewReplacer(digest, "<DIGEST>", c.Staged, "<HEX>", c.Plan.Digest, "<PLAN>").Replace(out)
	clitest.Golden(t, "add-from.json", masked)
	code, out, _ = w.run(nil, "ext", "add", "--json", "--from", dir, "--yes", "--digest", digest)
	c = AddedFrom{}
	if err := json.Unmarshal([]byte(out), &c); code != 0 || err != nil || c.Added == nil || !c.Added.Applied || c.Added.ID != "outside-hello" {
		t.Fatalf("exit %d %v: %s", code, err, out)
	}
}

func TestTheBoxRefusesASourceWithItsReasonInTheAnswer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		prepare func(t *testing.T, w *world, dir string)
		args    func(dir string) []string
		stdin   func(t *testing.T, dir string) []byte
		want    string
	}{
		{name: "a manifest that breaks a rule", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(dir, "extension.json"), strings.Replace(w.read(filepath.Join(dir, "extension.json")), `"/var/lib/outside-hello"`, `"/var/lib/other"`, 1))
		}, want: "/var/lib/other"},
		{name: "abox's own id", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(dir, "extension.json"), strings.ReplaceAll(w.read(filepath.Join(dir, "extension.json")), "outside-hello", "docker"))
		}, want: `id "docker" is abox's own extension's`},
		{name: "a system folder of its name", prepare: func(t *testing.T, w *world, dir string) {
			if err := os.MkdirAll(filepath.Join(w.root, "var", "lib", "outside-hello"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, want: "/var/lib/outside-hello exists and does not belong to this extension"},
		{name: "the folder of a package the box already has", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(dir, "extension.json"), strings.Replace(w.read(filepath.Join(dir, "extension.json")),
				`"/var/lib/outside-hello"`, `"/var/lib/tailscale"`, 1))
			w.write(filepath.Join(dir, "extension.json"), strings.Replace(w.read(filepath.Join(dir, "extension.json")),
				`"id":`, `"packages": {"apt": ["tailscale"]}, "id":`, 1))
			if err := os.MkdirAll(filepath.Join(w.root, "var", "lib", "tailscale"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, want: "data.dirs: /var/lib/tailscale exists, and outside-hello did not make it"},
		// its units' RuntimeDirectory=, CacheDirectory= and LogsDirectory= name the id
		{name: "the data an uninstall kept", prepare: func(t *testing.T, w *world, dir string) {
			data := filepath.Join(w.root, "var", "lib", "outside-hello")
			if err := os.MkdirAll(data, 0o755); err != nil {
				t.Fatal(err)
			}
			w.write(filepath.Join(w.root, "var", "lib", "abox", "retained.json"), `{"extension_data": ["`+data+`"]}`)
		}, want: "/var/lib/outside-hello holds data that an uninstall kept"},
		{name: "the data an uninstall kept, below its folder", prepare: func(t *testing.T, w *world, dir string) {
			data := filepath.Join(w.root, "var", "lib", "outside-hello", "data")
			if err := os.MkdirAll(data, 0o755); err != nil {
				t.Fatal(err)
			}
			w.write(filepath.Join(w.root, "var", "lib", "abox", "retained.json"), `{"extension_data": ["`+data+`"]}`)
		}, want: "/var/lib/outside-hello holds data that an uninstall kept"},
		{name: "a runtime folder of its name", prepare: func(t *testing.T, w *world, dir string) {
			if err := os.MkdirAll(filepath.Join(w.root, "run", "outside-hello"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, want: "/run/outside-hello exists and does not belong to this extension"},
		{name: "a log folder of its name", prepare: func(t *testing.T, w *world, dir string) {
			if err := os.MkdirAll(filepath.Join(w.root, "var", "log", "outside-hello"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, want: "/var/log/outside-hello exists and does not belong to this extension"},
		{name: "a cache folder of its name", prepare: func(t *testing.T, w *world, dir string) {
			if err := os.MkdirAll(filepath.Join(w.root, "var", "cache", "outside-hello"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, want: "/var/cache/outside-hello exists and does not belong to this extension"},
		// units run as its own accounts, so a person's or root's account of that name would become theirs
		{name: "a person's account of its name", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(w.root, "etc", "passwd"), "root:x:0:0:root:/root:/bin/bash\noutside-hello:x:1000:1000::/home/outside-hello:/bin/bash\n")
		}, want: "outside-hello is a person's account or root's on this box (uid 1000)"},
		{name: "a group of root's in its namespace", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(w.root, "etc", "group"), "root:x:0:\noutside-hello-adm:x:0:\n")
		}, want: "outside-hello-adm is a person's group or root's on this box (gid 0)"},
		// a system account or group of its name that it did not make is refused too
		{name: "a system account of its name it did not make", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(w.root, "etc", "passwd"), "root:x:0:0:root:/root:/bin/bash\noutside-hello:x:120:120::/var/lib/outside-hello:/usr/sbin/nologin\n")
		}, want: "outside-hello is an account of this box (uid 120) that outside-hello did not make"},
		{name: "a system group in its namespace it did not make", prepare: func(t *testing.T, w *world, dir string) {
			w.write(filepath.Join(w.root, "etc", "group"), "root:x:0:\noutside-hello-db:x:130:\n")
		}, want: "outside-hello-db is a group of this box (gid 130) that outside-hello did not make"},
		{name: "a digest the box does not read", args: func(string) []string {
			return []string{"--from", "-", "--source-json", `{"kind":"dir","location":"outside-hello","digest":"sha256:` + strings.Repeat("1", 64) + `"}`}
		}, stdin: packed, want: "the box read the tree sha256:"},
		{name: "a path for a location", args: func(string) []string {
			return []string{"--from", "-", "--source-json", `{"kind":"dir","location":"/home/me/outside-hello","digest":"sha256:` + strings.Repeat("1", 64) + `"}`}
		}, stdin: packed, want: "--source-json: location \"/home/me/outside-hello\": a folder's or zip's base name, not a path"},
		{name: "not an extension", prepare: func(t *testing.T, w *world, dir string) {
			if err := os.Remove(filepath.Join(dir, "extension.json")); err != nil {
				t.Fatal(err)
			}
		}, want: "has no extension.json in its top folder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			dir := fixture(t)
			if c.prepare != nil {
				c.prepare(t, w, dir)
			}
			args := []string{"--from", dir}
			if c.args != nil {
				args = c.args(dir)
			}
			code, out, errOut := w.run(func(h *clitest.Harness) {
				if c.stdin != nil {
					h.Env.In = bytes.NewReader(c.stdin(t, dir))
				}
			}, append([]string{"ext", "stage", "--json"}, args...)...)
			var answer extflow.Consent
			if err := json.Unmarshal([]byte(out), &answer); err != nil || code != 1 || answer.OK || answer.ID != "" {
				t.Fatalf("exit %d %v: %s %s", code, err, out, errOut)
			}
			if !strings.Contains(strings.Join(answer.Problems, "\n"), c.want) {
				t.Errorf("problems %q, want %q", answer.Problems, c.want)
			}
			if len(w.stagedDirs()) != 0 {
				t.Errorf("staged %q", w.stagedDirs())
			}
		})
	}
}

func packed(t *testing.T, dir string) []byte {
	t.Helper()
	tree, err := exttree.FromDir(t.Context(), sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	return exttree.Pack(tree)
}

func TestTheBoxStagesATreeAClientSentAndRecordsWhatTheClientSaid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	sent := `{"kind":"git","location":"https://example.com/acme/outside-hello","ref":"v1.0.0","commit":"` + strings.Repeat("ab", 20) + `","digest":"` + digest + `"}`
	code, out, errOut := w.run(func(h *clitest.Harness) { h.Env.In = bytes.NewReader(packed(t, dir)) },
		"ext", "stage", "--json", "--from", "-", "--source-json", sent)
	var c extflow.Consent
	if err := json.Unmarshal([]byte(out), &c); err != nil || code != 0 || !c.OK || c.Digest != digest {
		t.Fatalf("exit %d %v: %s %s", code, err, out, errOut)
	}
	if s := c.Source; s.Kind != "git" || s.Location != "https://example.com/acme/outside-hello" || s.Ref != "v1.0.0" || s.Commit != strings.Repeat("ab", 20) {
		t.Errorf("source %+v", s)
	}
	asAdmin := func(h *clitest.Harness) { // as sudo runs it: the admin is SUDO_USER
		base := h.Env.Getenv
		h.Env.Getenv = func(k string) string {
			if k == "SUDO_USER" {
				return "tester"
			}
			return base(k)
		}
	}
	if code, out, errOut := w.run(asAdmin, "ext", "add", "outside-hello", "--staged", c.Staged, "--yes"); code != 0 {
		t.Fatalf("add --staged: %d %s %s", code, out, errOut)
	}
	src, err := ext.ParseSource([]byte(w.read(filepath.Join(w.catalog(), "outside-hello", ext.SourceFile))))
	if err != nil || src.Kind != "git" || src.Ref != "v1.0.0" || src.Digest != digest || src.AddedBy != "tester" {
		t.Errorf("source %+v %v", src, err)
	}
	code, out, _ = w.run(nil, "ext", "stage", "--json", "--from", dir)
	if code != 1 || !strings.Contains(out, "outside-hello is already in the outside catalog. Run sudo abox ext update outside-hello --from SOURCE to replace its tree") {
		t.Errorf("again: %d %s", code, out)
	}
}

func TestAStagedTreeIsInstalledOnlyAsItWasStaged(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	code, out, _ := w.run(nil, "ext", "stage", "--json", "--from", dir)
	var c extflow.Consent
	if err := json.Unmarshal([]byte(out), &c); err != nil || code != 0 {
		t.Fatalf("exit %d %v", code, err)
	}
	if c.Icon == nil || c.Icon.Path != "icon.png" || c.Icon.Data != "" { // No data URL in --json
		t.Errorf("the icon: %+v", c.Icon)
	}
	before := w.extensions()
	w.write(filepath.Join(w.catalog(), ext.StagedDir, c.Staged, ext.OutsideTree, "README.md"), "changed after the consent\n")
	code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", c.Staged, "--yes")
	if code != 1 || !strings.Contains(errOut, "the staged tree "+c.Staged+" changed after it was staged") {
		t.Errorf("exit %d: %q", code, errOut)
	}
	if code, _, errOut := w.run(nil, "ext", "add", "docker", "--staged", c.Staged, "--yes"); code != 1 || !strings.Contains(errOut, "changed after it was staged") {
		t.Errorf("another id: exit %d: %q", code, errOut)
	}
	if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", strings.Repeat("e", 64), "--yes"); code != 1 || !strings.Contains(errOut, "no staged tree") {
		t.Errorf("none staged: exit %d: %q", code, errOut)
	}
	if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", c.Staged); code != 2 || !strings.Contains(errOut, "ext add --staged needs --yes") {
		t.Errorf("no --yes: exit %d: %q", code, errOut)
	}
	if w.extensions() != before || len(w.applies) != 0 {
		t.Errorf("config %s, applies %v", w.extensions(), w.applies)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("in the catalog: %v", err)
	}
}

func TestAnApplyThatDoesNotStartPutsTheTreeBackInStaged(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.started = false
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	before := w.extensions()
	code, _, _ := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", digest)
	if code != 1 || len(w.applies) != 1 {
		t.Fatalf("exit %d, applies %v", code, w.applies)
	}
	if w.extensions() != before {
		t.Errorf("the config is %s", w.extensions())
	}
	if !strings.Contains(w.seen[0], `"outside-hello": {}`) {
		t.Errorf("the apply did not see the extension: %s", w.seen[0])
	}
	if got := w.stagedDirs(); !slices.Equal(got, []string{strings.TrimPrefix(digest, "sha256:")}) {
		t.Errorf("staged %q", got)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("in the catalog: %v", err)
	}
}

func TestAnOutsideExtensionAddedAgainByIDIsShownAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	if code, out, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", digest); code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	w.config(`{}`)
	if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--yes"); code != 2 || !strings.Contains(errOut, "needs --digest with --yes") {
		t.Errorf("--yes alone: %d %q", code, errOut)
	}
	w.applies = nil
	code, out, _ := w.run(answers("n"), "ext", "add", "outside-hello")
	if code != 0 || !strings.Contains(out, "Outside extension outside-hello 1.0.0: Outside hello\n") || !strings.Contains(out, "nothing was added\n") ||
		w.extensions() != `{}` || len(w.applies) != 0 {
		t.Fatalf("declined: %d %s %s", code, out, w.extensions())
	}
	code, out, _ = w.run(answers("y", ""), "ext", "add", "outside-hello")
	if code != 0 || !strings.Contains(w.extensions(), `"outside-hello":{}`) || !slices.Equal(w.applies, []bool{true}) {
		t.Fatalf("yes: %d %s %s %v", code, out, w.extensions(), w.applies)
	}
	if lines := w.trail(); lines[len(lines)-1].Op != "ext.add" || lines[len(lines)-1].Args["step"] != "apply" {
		t.Errorf("the trail %+v", lines)
	}
	w.applies = nil
	if code, out, _ := w.run(nil, "ext", "add", "outside-hello", "--yes"); code != 0 || strings.Contains(out, "Outside extension") || !slices.Equal(w.applies, []bool{false}) {
		t.Errorf("again: %d %s %v", code, out, w.applies)
	}
	// a tree changed since approval does not load: said, not "there is no extension"
	w.write(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, "README.md"), "changed\n")
	if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--yes"); code != 1 || !strings.Contains(errOut, "outside-hello is in the outside catalog but does not load") ||
		!strings.Contains(errOut, "its tree changed since it was approved") {
		t.Errorf("changed: %d %q", code, errOut)
	}
}

func TestAStageRemovesTheStagedTreesOlderThanAnHour(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	staged := filepath.Join(w.catalog(), ext.StagedDir)
	old, fresh := filepath.Join(staged, strings.Repeat("a", 64)), filepath.Join(staged, strings.Repeat("b", 64))
	for _, d := range []string{old, fresh} {
		w.write(filepath.Join(d, ext.SourceFile), "{}")
	}
	for d, age := range map[string]time.Duration{old: 61 * time.Minute, fresh: 59 * time.Minute} {
		at := clitest.Now.Add(-age)
		if err := os.Chtimes(d, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, errOut := w.run(nil, "ext", "stage", "--json", "--from", fixture(t)); code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	got := w.stagedDirs()
	if slices.Contains(got, filepath.Base(old)) || !slices.Contains(got, filepath.Base(fresh)) || len(got) != 2 {
		t.Errorf("staged %q", got)
	}
}

func TestTheConsentCleansWhatTheSourceSays(t *testing.T) {
	t.Parallel()
	c := &extflow.Consent{OK: true, ID: "x", Version: "1.0.0", Name: "N\x1b[2J", Description: "two\nlines\u202e",
		Source: &extflow.ConsentSource{Kind: "dir", Location: "x"}, Digest: "sha256:" + strings.Repeat("0", 64),
		AsRoot: &extflow.AsRoot{}, Agents: &extflow.ConsentAgents{},
		Texts: []extflow.ConsentText{{Path: "hooks/backup", Kind: "data hook", Text: "echo \x1b]0;title\x07\n"}}}
	var buf bytes.Buffer
	extflow.DrawConsent(&buf, c)
	out := buf.String()
	for _, bad := range []string{"\x1b", "\x07", "\u202e", "two\nlines"} {
		if strings.Contains(out, bad) {
			t.Errorf("drawn with %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "         two lines?\n") || !strings.Contains(out, "As root  nothing\n") {
		t.Errorf("drawn:\n%s", out)
	}
}

func TestTheConsentSaysWhetherTheServicesHaveTheNetwork(t *testing.T) {
	t.Parallel()
	for _, network := range []bool{false, true} {
		c := &extflow.Consent{OK: true, ID: "x", Version: "1.0.0", Name: "N", Source: &extflow.ConsentSource{Kind: "dir", Location: "x"},
			Digest: "sha256:" + strings.Repeat("0", 64), Agents: &extflow.ConsentAgents{},
			AsRoot: &extflow.AsRoot{Units: []extflow.ConsentUnit{{Name: "abox-x.service", User: "", Network: network}}, UnitsNetwork: network,
				Hooks: []string{"up", "down"}}}
		var buf bytes.Buffer
		extflow.DrawConsent(&buf, c)
		word := map[bool]string{false: "no network", true: "with the network"}[network]
		for _, want := range []string{"services: abox-x.service (as root, " + word + ")  written by abox, sandboxed: no abox state,", "hooks: up, down  sandboxed, no network"} {
			if !strings.Contains(buf.String(), want) {
				t.Errorf("want %q in:\n%s", want, buf.String())
			}
		}
	}
}

func clientWorld(t *testing.T, stage func(c sys.Cmd) sys.Result) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	return clientWorldWith(t, stage, func(sys.Cmd) sys.Result { return sys.Result{} })
}

// clientWorldWith is clientWorld whose other ssh commands answer as box does.
func clientWorldWith(t *testing.T, stage, box func(c sys.Cmd) sys.Result) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	client.Install(h.Env, rc)
	reg := cli.NewRegistry()
	Register(reg, rc)
	h.Runner.OnCmd(func(c sys.Cmd) bool {
		return c.Name == "ssh" && strings.Contains(c.Describe(), "ext stage") && !isProbe(c)
	}).Responds(stage)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Responds(box)
	return h, reg
}

// isProbe: the sudo probe carries the words (`sudo -n -ll abox WORDS`) but runs nothing.
func isProbe(c sys.Cmd) bool { return strings.Contains(c.Describe(), "--abox-sudo-listing--") }

func sshCalls(h *clitest.Harness, words string) []systest.FakeCall {
	var out []systest.FakeCall
	for _, c := range h.Runner.Recorded() {
		if c.Cmd.Name == "ssh" && strings.Contains(c.Cmd.Describe(), words) && !isProbe(c.Cmd) {
			out = append(out, c)
		}
	}
	return out
}

func TestAnAddFromAClientSendsTheTreeDrawsTheConsentHereAndInstallsWhatWasStaged(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	digest := fixtureDigest(t, dir)
	hex := strings.TrimPrefix(digest, "sha256:")
	h, reg := clientWorld(t, func(c sys.Cmd) sys.Result {
		answer, _ := json.Marshal(extflow.Consent{OK: true, ID: "outside-hello", Version: "1.0.0", Name: "Outside hello", Digest: digest,
			Staged: hex, Files: 5, Source: &extflow.ConsentSource{Kind: "dir", Location: "outside-hello"},
			AsRoot: &extflow.AsRoot{Hooks: []string{"up", "down"}}, Agents: &extflow.ConsentAgents{},
			Texts: []extflow.ConsentText{{Path: "hooks/backup", Kind: "data hook", Text: "#!/bin/sh\necho up\n"}}})
		return sys.Result{Stdout: answer}
	})
	h.Env.Prompt = &systest.FakePrompter{Answers: []string{"y"}}
	if code := h.Run(reg, "-b", "prod", "ext", "add", "--from", dir, "--set", "x=1"); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	stage := sshCalls(h, "ext stage")
	if len(stage) != 1 || !strings.Contains(stage[0].Cmd.Describe(), "--from - --source-json") || !strings.Contains(stage[0].Cmd.Describe(), "--set x=1") ||
		!strings.Contains(stage[0].Cmd.Describe(), `"location":"outside-hello"`) || !strings.Contains(stage[0].Cmd.Describe(), "--json") {
		t.Fatalf("the stage: %+v", stage)
	}
	sent, err := exttree.FromTar(strings.NewReader(stage[0].Stdin.Text()))
	if err != nil || sent.Digest != digest {
		t.Fatalf("the tree sent: %v %s", err, sent.Digest)
	}
	if !strings.Contains(h.Out.String(), "Outside extension outside-hello 1.0.0: Outside hello\n") || !strings.Contains(h.Out.String(), "echo up\n") {
		t.Errorf("the consent here:\n%s", h.Out.String())
	}
	add := sshCalls(h, "ext add")
	if len(add) != 1 || !strings.Contains(add[0].Cmd.Describe(), "ext add outside-hello --staged "+hex+" --yes --set x=1") || strings.Contains(add[0].Cmd.Describe(), "-t") && strings.Contains(add[0].Cmd.Describe(), " -t ") {
		t.Fatalf("the add: %+v", add)
	}
}

func TestAnAddFromAClientStopsBeforeAnySSHOrAfterTheBoxsRefusal(t *testing.T) {
	t.Parallel()
	refusal := func(c sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(`{"ok":false,"problems":["/var/lib/outside-hello exists and is not this extension's"]}`), ExitCode: 1}
	}
	dir := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, "extension.json"), []byte(`{"id": "outside-hello"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h, reg := clientWorld(t, refusal)
	if code := h.Run(reg, "-b", "prod", "ext", "add", "--from", dir); code != 1 || len(sshCalls(h, "")) != 0 {
		t.Fatalf("exit %d, calls %q: %s %s", code, h.Runner.Calls(), h.Out.String(), h.Err.String())
	}
	if !strings.Contains(h.Out.String(), "version") {
		t.Errorf("the problems: %s", h.Out.String())
	}
	h, reg = clientWorld(t, refusal)
	h.Env.Prompt = &systest.FakePrompter{Answers: []string{"y"}}
	if code := h.Run(reg, "-b", "prod", "ext", "add", "--from", fixture(t)); code != 1 || len(sshCalls(h, "ext add")) != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	if !strings.Contains(h.Out.String(), "/var/lib/outside-hello exists and is not this extension's\n") {
		t.Errorf("the reason: %s", h.Out.String())
	}
	h, reg = clientWorld(t, func(c sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(`{"ok":true,"id":"outside-hello","version":"1.0.0","digest":"` + fixtureDigest(t, dir) + `","staged":"x"}`)}
	})
	h.Env.Prompt = &systest.FakePrompter{Answers: []string{""}}
	if code := h.Run(reg, "-b", "prod", "ext", "add", "--from", fixture(t)); code != 0 && code != 1 || len(sshCalls(h, "ext add")) != 0 {
		t.Fatalf("declined: exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
}

// An add by ID from a client is the box's own, over ssh -t on this terminal (the box told this machine's name for it,
// for its hints); without a terminal, or for JSON, without one (its hints relayed here, its JSON as it is and the whole
// answer).
func TestAnAddByIDFromAClientIsTheBoxsOwnWithTheTerminal(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		terminal bool
		json     string
		want     string
	}{
		{true, "", "-t"},
		{false, "", "-T"},
		{true, "--json", "-T"},
	} {
		h, reg := clientWorldWith(t, nil, func(c sys.Cmd) sys.Result {
			if isProbe(c) {
				return sys.Result{}
			}
			return sys.Result{Stdout: []byte("then: sudo abox ext status docker\n")}
		})
		h.Env.InTTY = c.terminal
		args := []string{"-b", "prod", "ext", "add", "docker", "--set", "a=b", "--yes"}
		if c.json != "" {
			args = append(args, c.json)
		}
		if code := h.Run(reg, args...); code != 0 {
			t.Fatalf("%+v: exit %d: %s", c, code, h.Err.String())
		}
		add := sshCalls(h, "ext add")
		if len(add) != 1 || !strings.Contains(add[0].Cmd.Describe(), strings.TrimSpace("ext add docker --set a=b --yes "+c.json)) ||
			!slices.Contains(add[0].Cmd.Args, c.want) || strings.Contains(add[0].Cmd.Describe(), "--client-box") == (c.want == "-T") {
			t.Fatalf("%+v: the add: %q", c, h.Runner.Calls())
		}
		want := "then: abox ext status docker\n" // relayed here, prod the default box
		switch {
		case c.want == "-t":
			want = "then: sudo abox ext status docker\n" // the box's terminal: the box writes this machine's form there
		case c.json != "":
			want = "then: sudo abox ext status docker\n" // JSON as the box wrote it
		}
		if h.Out.String() != want {
			t.Errorf("%+v: %q", c, h.Out.String())
		}
	}
}

// rootEquivalent makes dir's extension root-equivalent (Docker engine access) as 1.1.0.
func rootEquivalent(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, ext.ManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m["version"], m["requires"], m["capabilities"] = "1.1.0", []string{"docker"}, map[string]any{"docker": map[string]any{}}
	if data, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A root-equivalent tree needs its id typed, or --allow-root-equivalent with --yes (the box's --staged too).
func TestARootEquivalentTreeNeedsItsIDTypedOrTheFlag(t *testing.T) {
	t.Parallel()
	dir := rootEquivalent(t, fixture(t))
	digest := fixtureDigest(t, dir)
	for _, c := range []struct {
		name, answer string
		args         []string
		code         int
		says         string
	}{
		{"y", "y", nil, 0, "that is not the extension's id, so nothing was added"},
		{"its id", "outside-hello", nil, 0, "added outside-hello"},
		{"--yes alone", "", []string{"--yes", "--digest", digest}, 2, "--yes needs --allow-root-equivalent too"},
		{"--yes and the flag", "", []string{"--yes", "--digest", digest, "--allow-root-equivalent"}, 0, "added outside-hello"},
	} {
		w := newWorld(t)
		code, out, errOut := w.run(answers(c.answer), append([]string{"ext", "add", "--from", dir}, c.args...)...)
		added := strings.Contains(w.extensions(), `"outside-hello":{}`)
		if code != c.code || !strings.Contains(out+errOut, c.says) || added != (c.says == "added outside-hello") {
			t.Errorf("%s: exit %d, added %v: %s %s", c.name, code, added, out, errOut)
		}
		if q := w.h.Prompt.Questions; c.args == nil && (!slices.Equal(q, []string{"Type the extension's id (outside-hello) to add it: "}) ||
			!strings.Contains(out, "\nRisk     root-equivalent\n         Docker engine access: ")) {
			t.Errorf("%s: questions %q:\n%s", c.name, q, out)
		}
		if c.name != "--yes alone" {
			continue
		}
		hex := strings.TrimPrefix(digest, "sha256:")
		if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", hex, "--yes"); code != 2 ||
			!strings.Contains(errOut, "--allow-root-equivalent") || !slices.Equal(w.stagedDirs(), []string{hex}) {
			t.Errorf("--staged alone: exit %d %s, staged %q", code, errOut, w.stagedDirs())
		}
		if code, out, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", hex, "--yes", "--allow-root-equivalent"); code != 0 ||
			!strings.Contains(w.extensions(), `"outside-hello":{}`) {
			t.Errorf("--staged and the flag: exit %d %s %s", code, out, errOut)
		}
	}

	w := newWorld(t)
	w.installed()
	w.recorded()
	code, out, errOut := w.run(answers("y"), "ext", "update", "outside-hello", "--from", rootEquivalent(t, fixture(t)))
	if code != 0 || !strings.Contains(out, "\nRisk     low -> root-equivalent\n") || !strings.Contains(out, "that is not the extension's id, so nothing was updated") ||
		!slices.Equal(w.h.Prompt.Questions, []string{"Type the extension's id (outside-hello) to update it: "}) || len(w.applies) != 0 {
		t.Errorf("an update: exit %d, questions %q: %s %s", code, w.h.Prompt.Questions, out, errOut)
	}
	if code, out, _ := newWorld(t).run(nil, "ext", "add", "--from", dir, "--json"); code != 0 || !strings.Contains(out, `"risk":{"level":"root-equivalent","reasons":[{"level":"root-equivalent","text":"Docker engine access`) {
		t.Errorf("--json: exit %d %s", code, out)
	}
}
