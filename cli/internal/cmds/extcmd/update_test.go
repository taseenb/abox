package extcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// A new tree is staged, shown as a diff (default no), and swapped in only as staged.

// fixtureV2: outside-hello-v2 (2.0.0: drops 1.0.0's unit, adds a file, changes the up hook).
func fixtureV2(t *testing.T) string {
	t.Helper()
	from, err := filepath.Abs(filepath.Join("..", "..", "..", "testdata", "outside", "outside-hello-v2"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "outside-hello-v2")
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (w *world) installed() {
	w.t.Helper()
	dir := fixture(w.t)
	if code, out, errOut := w.run(nil, "ext", "add", "--from", dir, "--yes", "--digest", fixtureDigest(w.t, dir)); code != 0 {
		w.t.Fatalf("add: %d %s %s", code, out, errOut)
	}
	w.applies, w.seen = nil, nil
}

// recorded: 1.0.0's record and unit as its (fake) apply would have written them.
func (w *world) recorded() {
	w.t.Helper()
	resolved, _ := ext.Resolve(nil, nil, "outside-hello")
	w.state = `{"outside-hello": {"v": 3, "origin": "outside", "version": "1.0.0", "options_hash": "` + ext.Hash(resolved) +
		`", "status": "installed", "digest": "` + w.installedDigest() + `",` +
		` "journal": [{"n": 1, "kind": "unit", "key": "abox-outside-hello.service", "undo": "remove", "gen": 1}]}}`
	w.write(filepath.Join(w.root, "etc", "systemd", "system", "abox-outside-hello.service"),
		"# Written by abox from extension outside-hello's manifest (services.outside-hello): edit the manifest.\n")
}

func (w *world) installedDigest() string {
	w.t.Helper()
	return ext.DigestFiles(readFiles(w.t, filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree)))
}

func TestUpdateFromAFolderShowsTheDiffAndDeclinesByDefault(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	w.recorded()
	v1 := w.installedDigest()
	dir := fixtureV2(t)
	v2 := fixtureDigest(t, dir)
	code, out, errOut := w.run(answers(""), "ext", "update", "outside-hello", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	clitest.Golden(t, "update-from-declined.txt", strings.ReplaceAll(strings.ReplaceAll(out, v2, "<V2>"), v1, "<V1>"))
	if q := w.h.Prompt.Questions; !slices.Equal(q, []string{"Update outside-hello? [y/N] "}) {
		t.Errorf("questions %q", q)
	}
	if w.installedDigest() != v1 || len(w.applies) != 0 {
		t.Errorf("declined, yet the tree is %s and %d applies ran", w.installedDigest(), len(w.applies))
	}
	if got := w.stagedDirs(); !slices.Equal(got, []string{strings.TrimPrefix(v2, "sha256:")}) {
		t.Errorf("staged %q", got)
	}
}

func TestUpdateOnYesSwapsTheTreesAndApplies(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	dir := fixtureV2(t)
	v2 := fixtureDigest(t, dir)
	code, out, errOut := w.run(answers("y"), "ext", "update", "outside-hello", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.HasSuffix(out, "\n✓ Updated outside-hello 1.0.0 -> 2.0.0 · nothing to restart\nupdated outside-hello\n"+
		"Run sudo abox ext status outside-hello to see its health\n") {
		t.Errorf("out:\n%s", out)
	}
	if !slices.Equal(w.applies, []bool{false}) || w.installedDigest() != v2 {
		t.Fatalf("applies %v, tree %s", w.applies, w.installedDigest())
	}
	src, err := ext.ParseSource([]byte(w.read(filepath.Join(w.catalog(), "outside-hello", ext.SourceFile))))
	if err != nil || src.Digest != v2 || src.Location != "outside-hello-v2" {
		t.Fatalf("source %+v %v", src, err)
	}
	if got := w.stagedDirs(); len(got) != 0 {
		t.Errorf("staged %q", got)
	}
	if lines := w.trail(); lines[len(lines)-1].Op != "ext.update" || !equalArgs(lines[len(lines)-1].Args, map[string]any{"id": "outside-hello", "step": "apply"}) {
		t.Errorf("the trail %+v", lines)
	}
	w.applies = nil
	code, out, _ = w.run(nil, "ext", "update", "outside-hello", "--from", dir)
	if code != 0 || out != "nothing to update: outside-hello 2.0.0 is already at "+v2+"\n" || len(w.applies) != 0 || len(w.stagedDirs()) != 0 {
		t.Errorf("again: %d %q %v %q", code, out, w.applies, w.stagedDirs())
	}
}

func TestAnUpdateWhoseApplyDoesNotStartPutsBothTreesBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	v1 := w.installedDigest()
	w.started = false
	dir := fixtureV2(t)
	v2 := fixtureDigest(t, dir)
	before := w.extensions()
	code, _, _ := w.run(nil, "ext", "update", "outside-hello", "--from", dir, "--yes", "--digest", v2)
	if code != 1 || len(w.applies) != 1 {
		t.Fatalf("exit %d, applies %v", code, w.applies)
	}
	if w.installedDigest() != v1 || w.extensions() != before {
		t.Errorf("tree %s, config %s", w.installedDigest(), w.extensions())
	}
	if got := w.stagedDirs(); !slices.Equal(got, []string{strings.TrimPrefix(v2, "sha256:")}) {
		t.Errorf("staged %q", got)
	}
}

func TestUpdateJSONShowsTheDiffAndUpdatesOnlyWithItsDigest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	w.recorded()
	dir := fixtureV2(t)
	v2 := fixtureDigest(t, dir)
	code, out, errOut := w.run(nil, "ext", "update", "outside-hello", "--json", "--from", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var u UpdatedFrom
	if err := json.Unmarshal([]byte(out), &u); err != nil || !u.OK || u.Updated != nil || u.Diff == nil || len(w.applies) != 0 {
		t.Fatalf("%v: %s", err, out)
	}
	d := u.Diff
	changes := map[string]string{}
	for _, x := range d.Texts {
		changes[x.Path] = x.Kind + " " + x.Change
	}
	files := map[string]string{}
	for _, f := range d.Files {
		files[f.Path] = f.Change
	}
	if d.FromVersion != "1.0.0" || len(d.Manifest) == 0 || changes["README.md"] != "file changed" || len(changes) != 1 ||
		files["files/greeting.conf"] != "added" || len(files) != 1 {
		t.Errorf("diff %+v", d)
	}
	if !slices.Contains(d.Drops, "- unit abox-outside-hello.service") {
		t.Errorf("drops %q", d.Drops)
	}
	code, out, _ = w.run(nil, "ext", "update", "outside-hello", "--json", "--from", dir, "--yes", "--digest", v2)
	u = UpdatedFrom{}
	if err := json.Unmarshal([]byte(out), &u); code != 0 || err != nil || u.Updated == nil || !u.Updated.Applied || w.installedDigest() != v2 {
		t.Fatalf("exit %d %v: %s", code, err, out)
	}
}

func TestUpdateRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args []string
		edit func(w *world)
		code int
		want string
	}{
		{"abox's own", []string{"docker"}, nil, 2, "docker is one of abox's own extensions. Run abox update to update it with abox"},
		{"no such", []string{"nope"}, nil, 2, "ext update: there is no extension nope"},
		{"a folder's source again", []string{"outside-hello"}, nil, 1,
			"outside-hello came from a folder on the admin's machine (outside-hello). Run abox ext update outside-hello --from SOURCE"},
		{"a ref for a folder's", []string{"outside-hello", "--ref", "v2"}, nil, 2, "--ref works only for an extension from a git repository"},
		{"a ref and a source", []string{"outside-hello", "--ref", "v2", "--from", "x"}, nil, 2, "--ref or --from, not both"},
		{"yes alone", []string{"outside-hello", "--from", "x", "--yes"}, nil, 2, "needs --digest with --yes"},
		{"staged without yes", []string{"outside-hello", "--staged", strings.Repeat("a", 64)}, nil, 2, "--staged needs --yes"},
		{"another digest", []string{"outside-hello", "--from", "<V2>", "--yes", "--digest", "sha256:" + strings.Repeat("0", 64)}, nil, 1,
			"not sha256:" + strings.Repeat("0", 64) + ", so nothing was updated"},
		{"not in the configuration", []string{"outside-hello", "--from", "<V2>"}, func(w *world) { w.config(`{}`) }, 1,
			"outside-hello is not in the configuration, but its tree is kept. Run sudo abox ext add outside-hello to add it again"},
		// a folder of its namespace its record does not own (a package made it after the add)
		{"a folder it did not make", []string{"outside-hello", "--from", "<V2>"}, func(w *world) {
			w.recorded()
			for _, d := range []string{"lib", "cache"} {
				if err := os.MkdirAll(filepath.Join(w.root, "var", d, "outside-hello"), 0o755); err != nil {
					w.t.Fatal(err)
				}
			}
		}, 1, "/var/cache/outside-hello is not a folder outside-hello made"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.installed()
			v1 := w.installedDigest()
			if c.edit != nil {
				c.edit(w)
			}
			args := []string{"ext", "update"}
			for _, a := range c.args {
				args = append(args, strings.ReplaceAll(a, "<V2>", fixtureV2(t)))
			}
			code, out, errOut := w.run(nil, args...)
			if code != c.code || !strings.Contains(out+errOut, c.want) {
				t.Errorf("exit %d: %s %s", code, out, errOut)
			}
			if w.installedDigest() != v1 || len(w.applies) != 0 {
				t.Errorf("tree %s, applies %v", w.installedDigest(), w.applies)
			}
		})
	}
}

func gitFake(from, commit string) func(h *clitest.Harness) {
	return func(h *clitest.Harness) {
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "clone") }).Responds(func(c sys.Cmd) sys.Result {
			if err := os.CopyFS(c.Args[len(c.Args)-1], os.DirFS(from)); err != nil {
				return sys.Result{ExitCode: 128, Stderr: []byte("fatal: " + err.Error())}
			}
			return sys.Result{}
		})
		h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "git" && slices.Contains(c.Args, "rev-parse") }).Prints(commit + "\n")
	}
}

func (w *world) installedFromGit(ref string) {
	w.t.Helper()
	dir := fixture(w.t)
	sent := `{"kind":"git","location":"https://example.com/acme/outside-hello","ref":"` + ref + `","commit":"` + strings.Repeat("ab", 20) +
		`","digest":"` + fixtureDigest(w.t, dir) + `"}`
	code, out, errOut := w.run(func(h *clitest.Harness) { h.Env.In = strings.NewReader(string(packed(w.t, dir))) },
		"ext", "stage", "--json", "--from", "-", "--source-json", sent)
	if code != 0 {
		w.t.Fatalf("stage: %d %s %s", code, out, errOut)
	}
	if code, out, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", strings.TrimPrefix(fixtureDigest(w.t, dir), "sha256:"), "--yes"); code != 0 {
		w.t.Fatalf("add: %d %s %s", code, out, errOut)
	}
	w.applies, w.seen = nil, nil
}

func TestAGitSourceIsFetchedAgainAtItsRefOrAnother(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installedFromGit("main")
	v2dir := fixtureV2(t)
	commit := strings.Repeat("cd", 20)
	code, out, errOut := w.run(func(h *clitest.Harness) { gitFake(v2dir, commit)(h); h.Prompt.Answers = []string{"y"} }, "ext", "update", "outside-hello")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	clone := w.h.Runner.Recorded()
	var args string
	for _, c := range clone {
		if c.Cmd.Name == "git" && slices.Contains(c.Cmd.Args, "clone") {
			args = strings.Join(c.Cmd.Args, " ")
		}
	}
	if !strings.Contains(args, "--branch main -- https://example.com/acme/outside-hello ") {
		t.Errorf("the clone: %q", args)
	}
	if !strings.Contains(out, "Source   git https://example.com/acme/outside-hello @ main (commit "+commit+")\n") || w.installedDigest() != fixtureDigest(t, v2dir) {
		t.Errorf("out:\n%s", out)
	}
	src, err := ext.ParseSource([]byte(w.read(filepath.Join(w.catalog(), "outside-hello", ext.SourceFile))))
	if err != nil || src.Ref != "main" || src.Commit != commit || src.Kind != "git" {
		t.Errorf("source %+v %v", src, err)
	}
	w.run(gitFake(v2dir, commit), "ext", "update", "outside-hello", "--ref", "v3.0.0", "--json")
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "git" && slices.Contains(c.Cmd.Args, "clone") {
			args = strings.Join(c.Cmd.Args, " ")
		}
	}
	if !strings.Contains(args, "--branch v3.0.0 -- https://example.com/acme/outside-hello ") {
		t.Errorf("the clone at --ref: %q", args)
	}
}

func TestAGitSourcePinnedToACommitHasNothingToUpdate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pin := strings.Repeat("ef", 20)
	w.installedFromGit(pin)
	code, out, errOut := w.run(nil, "ext", "update", "outside-hello")
	if code != 0 || out != "nothing to update: outside-hello is pinned to the commit "+pin+". Use --ref REF to fetch another\n" {
		t.Errorf("exit %d: %q %s", code, out, errOut)
	}
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "git" {
			t.Errorf("git ran: %v", c.Cmd.Args)
		}
	}
}

func TestAnUpdateFromAClientStagesForTheExtensionAndUpdatesWhatWasStaged(t *testing.T) {
	t.Parallel()
	dir := fixtureV2(t)
	digest := fixtureDigest(t, dir)
	hex := strings.TrimPrefix(digest, "sha256:")
	h, reg := clientWorld(t, func(c sys.Cmd) sys.Result {
		answer, _ := json.Marshal(map[string]any{"ok": true, "id": "outside-hello", "version": "2.0.0", "name": "Outside hello",
			"digest": digest, "staged": hex, "files": 5, "source": map[string]any{"kind": "dir", "location": "outside-hello-v2"},
			"as_root": map[string]any{"hooks": []string{"backup", "restore"}}, "agents": map[string]any{},
			"diff": map[string]any{"from_version": "1.0.0", "texts": []map[string]any{{"path": "hooks/backup", "kind": "data hook",
				"change": "changed", "diff": []string{"--- a/hooks/backup", "+++ b/hooks/backup", "@@ -1 +1 @@", "-echo 1", "+echo 2"}}}}})
		return sys.Result{Stdout: answer}
	})
	h.Env.Prompt = &systest.FakePrompter{Answers: []string{"y"}}
	if code := h.Run(reg, "-b", "prod", "ext", "update", "outside-hello", "--from", dir); code != 0 {
		t.Fatalf("exit %d: %s %s", code, h.Out.String(), h.Err.String())
	}
	stage := sshCalls(h, "ext stage")
	if len(stage) != 1 || !strings.Contains(stage[0].Cmd.Describe(), "--for outside-hello") {
		t.Fatalf("the stage: %+v", stage)
	}
	if !strings.Contains(h.Out.String(), "Outside extension outside-hello 1.0.0 -> 2.0.0: Outside hello\n") || !strings.Contains(h.Out.String(), "+echo 2\n") {
		t.Errorf("the diff here:\n%s", h.Out.String())
	}
	update := sshCalls(h, "ext update")
	if len(update) != 1 || !strings.Contains(update[0].Cmd.Describe(), "ext update outside-hello --staged "+hex+" --yes") {
		t.Fatalf("the update: %+v", update)
	}
}

func TestAnUpdateFromAClientWithoutASourceIsTheBoxsOwnWithTheTerminal(t *testing.T) {
	t.Parallel()
	h, reg := clientWorld(t, func(sys.Cmd) sys.Result { return sys.Result{} })
	h.Env.InTTY = true
	if code := h.Run(reg, "-b", "prod", "ext", "update", "outside-hello", "--ref", "v2.0.0"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	update := sshCalls(h, "ext update")
	if len(update) != 1 || !strings.Contains(update[0].Cmd.Describe(), "ext update outside-hello --ref v2.0.0") || !slices.Contains(update[0].Cmd.Args, "-t") {
		t.Fatalf("the update: %q", h.Runner.Calls())
	}
}

// A tree changed since approval is out of the catalog: an update puts an approved one back.
func TestAnUpdateRepairsATreeChangedSinceItWasApproved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	w.recorded()
	v1 := w.installedDigest()
	w.write(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, "README.md"), "changed\n")
	changed := w.installedDigest()
	code, out, errOut := w.run(nil, "ext", "add", "--from", fixture(t))
	if code != 1 || !strings.Contains(out+errOut, "Run sudo abox ext update outside-hello --from SOURCE to replace it with an approved tree, or sudo abox ext remove outside-hello to delete it") {
		t.Errorf("add: %d %s %s", code, out, errOut)
	}
	code, out, errOut = w.run(answers("y"), "ext", "update", "outside-hello", "--from", fixture(t))
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	for _, want := range []string{"Outside extension outside-hello 1.0.0 -> 1.0.0: Outside hello\n", ", was " + changed + "\n",
		"✓ Updated outside-hello 1.0.0 -> 1.0.0 · nothing to restart\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if w.installedDigest() != v1 || !slices.Equal(w.applies, []bool{false}) || len(w.stagedDirs()) != 0 {
		t.Fatalf("tree %s, applies %v, staged %q", w.installedDigest(), w.applies, w.stagedDirs())
	}
	if code, out, _ := w.run(nil, "ext", "list"); code != 0 || strings.Contains(out, "broken") {
		t.Errorf("list: %d\n%s", code, out)
	}
	w.write(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, "README.md"), "changed\n")
	w.config(`{}`)
	w.applies = nil
	const dropped = "outside-hello does not load and is not in the configuration. Run sudo abox ext remove outside-hello to delete its tree"
	if code, out, errOut := w.run(nil, "ext", "update", "outside-hello", "--from", fixture(t)); code != 1 || !strings.Contains(out+errOut, dropped) {
		t.Errorf("dropped: %d %s %s", code, out, errOut)
	}
	if code, out, errOut := w.run(nil, "ext", "stage", "--for", "outside-hello", "--from", fixture(t), "--json"); code != 1 || !strings.Contains(out+errOut, dropped) {
		t.Errorf("dropped, staged: %d %s %s", code, out, errOut)
	}
	if w.installedDigest() != changed || len(w.applies) != 0 {
		t.Errorf("tree %s, applies %v", w.installedDigest(), w.applies)
	}
}

func TestListShowsWhereEachExtensionComesFromAndABrokenOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	digest := w.installedDigest()
	code, out, _ := w.run(nil, "ext", "list")
	if code != 0 || !strings.Contains(out, "docker         1.3.0    available  abox     root-equivalent  -                      Docker\n") ||
		!strings.Contains(out, "outside-hello  1.0.0    added      outside  low              -                      Outside hello\n") {
		t.Fatalf("list: %d\n%s", code, out)
	}
	code, out, _ = w.run(nil, "ext", "list", "--json")
	var l struct {
		Extensions []struct {
			ID, Origin, Status, Problem string
			Source                      *struct {
				Kind, Location, Digest string
				AddedAt                string `json:"added_at"`
			}
			Risk *ext.Risk
		}
	}
	if err := json.Unmarshal([]byte(out), &l); err != nil || code != 0 {
		t.Fatalf("%v: %s", err, out)
	}
	for _, x := range l.Extensions {
		switch x.ID {
		case "outside-hello":
			if x.Origin != "outside" || x.Source == nil || x.Source.Kind != "dir" || x.Source.Digest != digest || x.Source.AddedAt != "2026-11-10T12:00:00Z" ||
				x.Risk == nil || x.Risk.Level != ext.RiskLow {
				t.Errorf("outside-hello %+v %+v", x, x.Source)
			}
		case "docker":
			if x.Origin != "abox" || x.Source != nil || x.Risk == nil || x.Risk.Level != ext.RiskRoot {
				t.Errorf("docker %+v", x)
			}
		}
	}
	w.write(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, "README.md"), "changed\n")
	code, out, _ = w.run(nil, "ext", "list")
	if code != 0 || !strings.Contains(out, "  broken     outside  ") || !strings.Contains(out, "its tree changed since it was approved") ||
		!strings.Contains(out, "\nRun sudo abox ext remove ID to delete the tree of a broken one.\n") {
		t.Errorf("broken: %d\n%s", code, out)
	}
}

// Without root the outside catalog is unreadable but the record is not: the extension is listed from it.
func TestListWithoutTheOutsideCatalogShowsTheRecordedOutsideExtensions(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0700 folder")
	}
	w := newWorld(t)
	w.installed()
	w.recorded()
	manifest := w.read(filepath.Join(w.catalog(), "outside-hello", ext.OutsideTree, ext.ManifestFile))
	w.state = strings.Replace(w.state, `"status": "installed",`, `"status": "installed", "manifest": `+manifest+`,`, 1)
	if err := os.Chmod(w.catalog(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(w.catalog(), 0o700) })
	code, out, errOut := w.run(nil, "ext", "list")
	if code != 0 || !strings.Contains(out, "outside-hello  1.0.0    installed  outside  low              -                      Outside hello\n") ||
		!strings.Contains(out, "\nRun sudo abox ext list to see the source of an outside one.\n") {
		t.Fatalf("list: %d\n%s%s", code, out, errOut)
	}
	code, out, _ = w.run(nil, "ext", "list", "--json")
	var got List
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	var hello *Entry
	for i := range got.Extensions {
		if got.Extensions[i].ID == "outside-hello" {
			hello = &got.Extensions[i]
		}
	}
	if hello == nil || hello.Origin != ext.OriginOutside || hello.Installed != "1.0.0" || hello.State() != "installed" ||
		hello.Source != nil || hello.Name != "Outside hello" {
		t.Errorf("outside-hello: %+v", hello)
	}

	_ = os.Chmod(w.catalog(), 0o700)
	_, out, _ = w.run(nil, "ext", "list")
	if !strings.Contains(out, "outside-hello  1.0.0    installed  outside  low              -                      Outside hello\n") || strings.Contains(out, "sudo abox ext list") {
		t.Errorf("readable:\n%s", out)
	}
}

func TestRemoveDeletesAnOutsideExtensionsTreeOnceItsApplyRan(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	tree := filepath.Join(w.catalog(), "outside-hello")
	code, out, errOut := w.run(nil, "-v", "ext", "remove", "outside-hello", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "\nits tree <ROOT>/var/lib/abox/extensions/outside-hello, from its outside source, is deleted after the apply\n") ||
		!strings.HasSuffix(out, "\nremoved outside-hello: deleted <ROOT>/var/lib/abox/extensions/outside-hello\n") {
		t.Errorf("out:\n%s", out)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Errorf("the tree: %v", err)
	}
	// the operation's lines (after the add's): its plan, and its apply, which deleted the tree
	lines := w.trail()
	if n := len(lines); n < 2 || lines[n-1].Op != "ext.remove" || lines[n-1].Outcome != "ok" ||
		!reflect.DeepEqual(lines[n-1].Args, map[string]any{"id": "outside-hello", "step": "apply"}) || lines[n-2].Args["step"] != "plan" {
		t.Errorf("the trail: %+v", lines)
	}
}

func TestARemoveWhoseApplyDidNotRunKeepsTheTree(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	w.started = false
	if code, out, _ := w.run(nil, "ext", "remove", "outside-hello", "--yes"); code != 1 || strings.Contains(out, "deleted") {
		t.Errorf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); err != nil {
		t.Errorf("the tree: %v", err)
	}
}

// The removal's plan (no configuration change) is shown and applied, then the tree goes.
func TestRemoveDeletesAKeptOrBrokenTreeAfterAsking(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	tree := filepath.Join(w.catalog(), "outside-hello")
	w.config(`{}`)
	code, out, errOut := w.run(answers("n"), "ext", "remove", "outside-hello")
	if code != 0 || !strings.Contains(out, "outside-hello is not installed, but the outside catalog still holds its tree <ROOT>/var/lib/abox/extensions/outside-hello\n") || !strings.HasSuffix(out, "nothing was deleted\n") {
		t.Errorf("declined: %d\n%s\n%s", code, out, errOut)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("declined, and the tree is gone: %v", err)
	}
	w.write(filepath.Join(tree, ext.OutsideTree, "README.md"), "changed\n")
	code, out, _ = w.run(answers("y"), "ext", "remove", "outside-hello")
	if code != 0 || !strings.Contains(out, "removed outside-hello: deleted <ROOT>/var/lib/abox/extensions/outside-hello\n") || !slices.Equal(w.applies, []bool{false}) {
		t.Errorf("yes: %d %v\n%s", code, w.applies, out)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Errorf("the tree: %v", err)
	}
}

func TestThePurgeOfAKeeperOfNothingIsNothingToDo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	if code, out, errOut := w.run(nil, "ext", "remove", "outside-hello", "--yes"); code != 0 {
		t.Fatalf("remove: %d %s %s", code, out, errOut)
	}
	for range 2 {
		code, out, errOut := w.run(nil, "ext", "purge", "outside-hello")
		if code != 0 || out != "outside-hello keeps no data on this box, so there is nothing to purge\n" || errOut != "" {
			t.Errorf("exit %d: %q %q", code, out, errOut)
		}
	}
	code, out, _ := w.run(nil, "ext", "purge", "outside-hello", "--yes", "--json")
	if code != 0 || out != `{"id":"outside-hello","action":"purged","applied":true}`+"\n" {
		t.Errorf("--json: %d %q", code, out)
	}
	for _, id := range []string{"Not_An_Id", "x", "../docker"} {
		if code, _, errOut := w.run(nil, "ext", "purge", id); code != 2 || !strings.Contains(errOut, "there is no extension") {
			t.Errorf("%s: exit %d %q", id, code, errOut)
		}
	}
}

func TestPurgeDeletesAnOutsideExtensionsTreeWithItsData(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	code, out, errOut := w.run(nil, "ext", "purge", "outside-hello", "--yes")
	if code != 0 || !strings.Contains(out, "purged outside-hello: deleted ") || !strings.Contains(out, "<ROOT>/var/lib/abox/extensions/outside-hello") {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("the tree: %v", err)
	}
}

// A tree nothing holds goes with the purge.
func TestThePurgeOfAKeptTreeDeletesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.installed()
	w.config(`{}`)
	code, out, errOut := w.run(nil, "ext", "purge", "outside-hello", "--yes")
	if code != 0 || out != "purged outside-hello: deleted <ROOT>/var/lib/abox/extensions/outside-hello\n" || len(w.applies) != 0 {
		t.Fatalf("exit %d, applies %v: %q %s", code, w.applies, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("the tree: %v", err)
	}
}
