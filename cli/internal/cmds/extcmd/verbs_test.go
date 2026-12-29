package extcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// world: an installed box with the shipped catalog; the fake apply records whether "apply?" was asked first.
type world struct {
	t       *testing.T
	root    string
	src     string // the admin's config
	h       *clitest.Harness
	applies []bool
	started bool
	seen    []string
	state   string
	// apply: the world's fake apply, which the package's seam (applyStep) finds by the box's root
	apply func(ctx context.Context, b *apply.Box, source string) error
}

// worldApplies: each world's fake apply by its box's root; the tests run in parallel and applyStep is one seam, so
// the seam hands each apply to its own world (a box with no world applies for real)
var worldApplies sync.Map

func init() {
	applyStep = func(ctx context.Context, b *apply.Box, source string) error {
		if w, ok := worldApplies.Load(b.P.Root); ok {
			return w.(*world).apply(ctx, b, source)
		}
		return engine.ApplyLocked(ctx, b, source)
	}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldAt(t, t.TempDir())
}

func newWorldAt(t *testing.T, dir string) *world {
	t.Helper()
	root := clitest.MakeBox(t, dir)
	w := &world{t: t, root: root, started: true}
	w.src = filepath.Join(root, "home", "tester", ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.write(w.src, strings.ReplaceAll(string(data), "<ROOT>", root))
	// the box's tree holds the shipped catalog: the plans read it there
	shipped, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "extensions"))
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "opt", "abox", "extensions")
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(tree, os.DirFS(shipped)); err != nil {
		t.Fatal(err)
	}
	// the provider key is sealed: a plan giving Memory a model finds it
	w.write(filepath.Join(root, "etc", "credstore.encrypted", box.CredentialFile("provider_deepseek")), "sealed")
	worldApplies.Store(root, w)
	t.Cleanup(func() { worldApplies.Delete(root) })
	w.apply = func(context.Context, *apply.Box, string) error {
		q := w.h.Prompt.Questions
		w.applies = append(w.applies, len(q) > 0 && q[len(q)-1] == "Apply these changes? [Y/n] ")
		w.seen = append(w.seen, w.read(w.src))
		if !w.started {
			return errors.New("the apply did not start")
		}
		return nil
	}
	return w
}

func (w *world) write(path, text string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *world) config(extensions string) {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.read(w.src)))
	if err != nil {
		w.t.Fatal(err)
	}
	exts, err := box.ParseDoc([]byte(extensions))
	if err != nil {
		w.t.Fatal(err)
	}
	doc.(*box.Object).Set("extensions", exts)
	box.EditConfig(doc).SettleHarness() // the root harness follows, as the edits keep it
	w.write(w.src, string(box.Format(doc)))
}

func (w *world) extensions() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.read(w.src)))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions"))))
}

func (w *world) run(prepare func(h *clitest.Harness), args ...string) (int, string, string) {
	w.t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		w.t.Fatal(err)
	}
	w.write(filepath.Join(w.root, "etc", "abox", "instance.json"),
		`{"schema":"abox/instance@1","schema_version":1,"extensions":`+w.orEmpty()+"}\n")
	w.h = clitest.New(map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "ABOX_SRC": repo})
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + filepath.Join(w.root, "home", "tester") + ":/bin/bash\n")
	w.h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	w.h.Env.AuditWrite = ops.AuditWrite
	if prepare != nil {
		prepare(w.h)
	}
	reg := cli.NewRegistry()
	Register(reg, nil)
	code := w.h.Run(reg, args...)
	return code, strings.ReplaceAll(w.h.Out.String(), w.root, "<ROOT>"), strings.ReplaceAll(w.h.Err.String(), w.root, "<ROOT>")
}

func (w *world) trail() []clitest.AuditLine {
	w.t.Helper()
	p, err := box.PathsFromEnv(w.h.Env.Getenv, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return clitest.AuditLines(w.t, ops.AuditPath(p))
}

func (w *world) orEmpty() string {
	if w.state == "" {
		return "{}"
	}
	return w.state
}

const (
	dockerInstalled = `"docker": {"version": "1.0.0", "options_hash": "sha256:x", "status": "installed",
		"v": 3, "origin": "abox", "journal": [{"n": 1, "kind": "user-unit", "key": "docker.service", "undo": "remove", "gen": 1},
			{"n": 2, "kind": "agents", "key": "agents", "data": {"env": {"DOCKER_HOST": "unix:///run/user/999/docker.sock"}}, "undo": "remove", "gen": 1}]}`
	memoryInstalled = `"hindsight": {"version": "1.0.0", "options_hash": "sha256:y", "status": "installed",
		"v": 3, "origin": "abox", "journal": [{"n": 3, "kind": "unit", "key": "abox-hindsight.service", "undo": "remove", "gen": 1}]}`
)

func TestListShowsEachExtensionsStateAndWhatToDoNext(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config(`{"docker": {}, "mise": {}}`)
	w.state = `{` + dockerInstalled + `, "hindsight": {"version": "0.9.0", "options_hash": "sha256:y", "status": "failed", "v": 3, "origin": "abox"}}`
	code, out, errOut := w.run(nil, "ext", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	clitest.Golden(t, "list.txt", out)

	code, out, _ = w.run(nil, "ext", "list", "--json")
	var got List
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	states := map[string]string{}
	for _, x := range got.Extensions {
		states[x.ID] = x.State()
	}
	if want := map[string]string{"claude-code": "available", "docker": "installed", "github": "available", "hindsight": "failed", "mise": "added", "opencode": "available"}; !mapsEqual(states, want) {
		t.Errorf("states %v", states)
	}

	w.config(`{}`)
	w.state = ""
	_, out, _ = w.run(nil, "ext", "list")
	clitest.Golden(t, "list-empty.txt", out)
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestStatusAsksTheUnitsAndTheHealthCheck(t *testing.T) {
	t.Parallel()
	// Memory's health is GET /health on provides.memory@1.url, its port the option's default
	w := newWorld(t)
	w.state = `{` + dockerInstalled + `, ` + memoryInstalled + `}`
	w.write(filepath.Join(w.root, "etc", "abox", "extensions.json"),
		`{"extensions": {"hindsight": {"version": "1.0.0", "options": {"ports": {"ui": 9999}}}, "docker": {"version": "1.0.0", "options": {}}}}`)
	healthy := func(h *clitest.Harness) {
		h.Runner.On("systemctl", "is-active", "abox-hindsight.service").Prints("active\n")
		h.Runner.On(sys.StubHTTPProgram, "GET", "http://127.0.0.1:8888/health").Prints("200\n")
	}
	code, out, errOut := w.run(healthy, "ext", "status")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	clitest.Golden(t, "status.txt", out)

	code, out, _ = w.run(healthy, "ext", "status", "hindsight", "--json")
	var got Status
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || !got.OK || len(got.Extensions) != 1 ||
		got.Extensions[0].Health == nil || got.Extensions[0].Health.Check != "GET http://127.0.0.1:8888/health" ||
		got.Extensions[0].Risk == nil || got.Extensions[0].Risk.Level != ext.RiskRoot || len(got.Extensions[0].Provides) != 1 ||
		got.Extensions[0].Provides[0] != (extflow.StatusProvide{Contract: "memory@1", URL: "http://127.0.0.1:8888"}) {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}

	// down: no answer on the URL
	code, out, _ = w.run(func(h *clitest.Harness) {
		h.Runner.On("systemctl", "is-active", "abox-hindsight.service").Prints("failed\n").Exits(3)
	}, "ext", "status", "hindsight")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	clitest.Golden(t, "status-down.txt", out)

	// one asked by its id: its level and the reasons
	if code, out, _ := w.run(nil, "ext", "status", "mise"); code != 1 ||
		!strings.HasPrefix(out, "mise: not installed. Run sudo abox ext add mise to add it\n  risk elevated\n    a download: /opt/abox/tools/mise/") {
		t.Errorf("exit %d: %q", code, out)
	}
	if code, _, errOut := w.run(nil, "ext", "status", "nope"); code != 2 || !strings.Contains(errOut, "there is no extension nope. The catalog has claude-code, docker, github, hindsight, mise, opencode") {
		t.Errorf("exit %d: %q", code, errOut)
	}
	w.state = ""
	if code, out, _ := w.run(nil, "ext", "status"); code != 0 || out != "no extension is installed. Run sudo abox ext list to see the catalog\n" {
		t.Errorf("exit %d: %q", code, out)
	}
}

// The journal's never entries stay on the box (except a folder a purge deletes as data); a removed extension's remnant
// is listed with what a purge deletes, and fails no status but one asked by its id.
func TestStatusSaysWhatARemovedOneKeepsAndWhatStaysOnTheBox(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.state = `{"docker": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "journal": [` +
		`{"n": 1, "kind": "data-dir", "key": "~/.local/share/docker", "undo": "purge", "gen": 1},` +
		`{"n": 2, "kind": "dir", "key": "~/.config/docker", "undo": "never", "gen": 1},` +
		`{"n": 3, "kind": "dir", "key": "~/.local/share/docker", "undo": "never", "gen": 1},` +
		`{"n": 4, "kind": "user-unit", "key": "docker.service", "undo": "remove", "gen": 1},` +
		`{"n": 5, "kind": "subids", "key": "abox-agent", "undo": "never", "gen": 1}]},` +
		`"hindsight": {"v": 3, "origin": "abox", "version": "1.0.0", "status": "removed", "journal": [` +
		`{"n": 10, "kind": "credential", "key": "hindsight_db", "data": {"keep_with_data": true}, "undo": "purge", "gen": 1},` +
		`{"n": 6, "kind": "data-dir", "key": "/var/lib/hindsight", "undo": "purge", "gen": 1},` +
		`{"n": 7, "kind": "folder", "key": "/var/lib/hindsight", "undo": "never", "gen": 1},` +
		`{"n": 8, "kind": "folder", "key": "/var/log/hindsight", "undo": "never", "gen": 1},` +
		`{"n": 9, "kind": "image", "key": "docker.io/pgvector/pgvector:pg18", "undo": "purge", "gen": 1}]}}`
	code, out, errOut := w.run(nil, "ext", "status")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	clitest.Golden(t, "status-kept.txt", out)

	code, out, _ = w.run(nil, "ext", "status", "hindsight", "--json")
	var got Status
	if err := json.Unmarshal([]byte(out), &got); code != 1 || err != nil || got.OK || len(got.Extensions) != 1 {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	x := got.Extensions[0]
	want := []extflow.Effect{{Kind: ext.KindDataDir, Key: "/var/lib/hindsight"}, {Kind: ext.KindImage, Key: "docker.io/pgvector/pgvector:pg18"},
		{Kind: ext.KindCredential, Key: "hindsight_db"}}
	if x.Installed || x.Status != ext.StatusRemoved || x.Version != "1.0.0" || !reflect.DeepEqual(x.Kept, want) ||
		!reflect.DeepEqual(x.Left, []extflow.Effect{{Kind: ext.KindFolder, Key: "/var/log/hindsight"}}) || x.Risk == nil {
		t.Errorf("the remnant: %+v", x)
	}
	if code, out, _ := w.run(nil, "ext", "status", "hindsight"); code != 1 ||
		!strings.HasPrefix(out, "hindsight 1.0.0: removed. Run sudo abox ext purge hindsight to delete what it keeps\n  risk root-equivalent\n") {
		t.Errorf("exit %d: %q", code, out)
	}
}

// A removed outside remnant (tree gone, data kept) is asked by its id; an id with no record is not one.
func TestTheStatusOfARemnantTheCatalogLostIsAskedByItsID(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.state = `{"ts-svc": {"v": 3, "origin": "outside", "version": "0.1.0", "status": "removed", "journal": [` +
		`{"n": 1, "kind": "data-dir", "key": "/var/lib/ts-svc", "undo": "purge", "gen": 1},` +
		`{"n": 2, "kind": "credential", "key": "ts_svc_token", "data": {"keep_with_data": true}, "undo": "purge", "gen": 1}]}}`
	code, out, errOut := w.run(nil, "ext", "status", "ts-svc")
	if code != 1 || errOut != "" || !strings.HasPrefix(out, "ts-svc 0.1.0: removed. Run sudo abox ext purge ts-svc to delete what it keeps\n") {
		t.Errorf("exit %d: %q %q", code, out, errOut)
	}
	if code, _, errOut := w.run(nil, "ext", "status", "ts-gone"); code != 2 || !strings.Contains(errOut, "there is no extension ts-gone") {
		t.Errorf("exit %d: %q", code, errOut)
	}
}

func TestAddEditsTheConfigWithWhatItRequiresThenAsksAndApplies(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, out, errOut := w.run(answers(""), "ext", "add", "hindsight", "--set", "llm.provider=deepseek", "--set", "llm.model=deepseek-flash",
		"--set", "ports.ui=8890")
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	// asked: the change and the plan to read first; then the apply's step and the summary
	if !strings.HasPrefix(out, "adding hindsight to <ROOT>/home/tester/.abox/config.json, with docker, which hindsight requires\n") ||
		!strings.Contains(out, "    + install hindsight ") ||
		!strings.HasSuffix(out, "\n✓ Applied · nothing to restart\nadded hindsight (with docker)\n"+"Run sudo abox ext status hindsight to see its health\n") {
		t.Errorf("out %q", out)
	}
	if got := w.extensions(); got != `{"opencode":{"models":{"default":"deepseek/deepseek-flash","small":"deepseek/deepseek-flash"}},"hindsight":{"llm":{"provider":"deepseek","model":"deepseek-flash"},"ports":{"ui":8890}},"docker":{}}` {
		t.Errorf("extensions %s", got)
	}
	if !slices.Equal(w.applies, []bool{true}) || !strings.Contains(w.seen[0], `"hindsight"`) {
		t.Errorf("applies %v", w.applies)
	}
	info, err := os.Stat(w.src)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the config's mode: %v %v", info, err)
	}

	// not asked: the step and the summary; the plan is the details (-v)
	code, out, _ = w.run(nil, "ext", "add", "hindsight", "--set", "ports.ui=8891", "--yes")
	if code != 0 || out != "✓ Applied · nothing to restart\nadded hindsight\n"+"Run sudo abox ext status hindsight to see its health\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	code, out, _ = w.run(nil, "-v", "ext", "add", "hindsight", "--set", "ports.ui=8891", "--yes")
	if code != 0 || !strings.HasPrefix(out, "hindsight is in <ROOT>/home/tester/.abox/config.json\n") || !strings.Contains(out, "    + install hindsight ") {
		t.Errorf("-v: exit %d: %q", code, out)
	}
	if got := w.extensions(); !strings.Contains(got, `"ports":{"ui":8891}`) || !strings.Contains(got, `"model":"deepseek-flash"`) {
		t.Errorf("extensions %s", got)
	}
	if !slices.Equal(w.applies, []bool{true, false, false}) {
		t.Errorf("applies %v", w.applies)
	}
}

func TestAnAddThatIsNotAppliedPutsTheConfigBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	before := w.read(w.src)
	w.started = false
	code, _, errOut := w.run(answers(""), "ext", "add", "mise")
	if code != 1 || !strings.Contains(errOut, "the apply did not start") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(w.seen[0], `"mise"`) {
		t.Errorf("the apply did not see the edit")
	}
	if w.read(w.src) != before {
		t.Errorf("the config was not put back")
	}
}

func TestAddBackupAndRestoreRefuseWhatTheCatalogAndTheOptionsDoNotHave(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	before := w.read(w.src)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"ext", "add", "nope"}, 2, "there is no extension nope. The catalog has claude-code, docker, github, hindsight, mise, opencode"},
		{[]string{"ext", "add", "hindsight", "--set", "colour=red"}, 2, "--set colour: hindsight has no option colour"},
		{[]string{"ext", "add", "hindsight", "--set", "ports.ui=many"}, 2, `--set ports.ui: "many" is not a number`},
		{[]string{"ext", "add", "hindsight", "--set", "ports.db=5432"}, 2, "--set ports.db: hindsight has no option ports.db"},
		{[]string{"ext", "add", "hindsight", "--set", "ports"}, 2, `--set takes KEY=VALUE, not "ports"`},
		{[]string{"ext", "add", "hindsight", "--set", "ports.ui=70000"}, 1, "the edited configuration is not valid, so nothing was changed"},
		{[]string{"ext", "add"}, 2, "ext add takes one extension's id"},
		{[]string{"ext", "backup"}, 2, "ext backup takes one extension's id"},
		{[]string{"ext", "backup", "docker", "--out", "/x"}, 1, "docker is not an installed extension with a data.backup hook"},
		{[]string{"ext", "restore"}, 2, "ext restore takes one extension's id and at most one archive or folder"},
		{[]string{"ext", "restore", "docker", "/x"}, 1, "docker is not an installed extension with a data.restore hook"},
	} {
		code, _, errOut := w.run(nil, c.args...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d: %q", c.args, code, errOut)
		}
	}
	if w.read(w.src) != before || len(w.applies) != 0 {
		t.Errorf("changed: %v", w.applies)
	}
}

func TestRemoveRefusesARequiredExtensionAndRemovesAnother(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config(`{"docker": {}, "hindsight": {}}`)
	w.state = `{` + dockerInstalled + `, ` + memoryInstalled + `}`
	before := w.read(w.src)
	code, _, errOut := w.run(nil, "ext", "remove", "docker")
	if code != 1 || !strings.Contains(errOut, "docker is required by hindsight. Remove that extension first\n") {
		t.Fatalf("exit %d: %q", code, errOut)
	}
	if w.read(w.src) != before || len(w.applies) != 0 {
		t.Errorf("changed")
	}
	code, out, _ := w.run(nil, "-v", "ext", "remove", "hindsight", "--yes")
	if code != 0 || !strings.HasPrefix(out, "removing hindsight from <ROOT>/home/tester/.abox/config.json\n") ||
		!strings.Contains(out, "    - remove hindsight ") ||
		!strings.HasSuffix(out, "\nremoved hindsight\nIts data is kept on the box. Run sudo abox ext purge hindsight to delete it\n") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if got := w.extensions(); got != `{"docker":{}}` || !slices.Equal(w.applies, []bool{false}) {
		t.Errorf("extensions %s, applies %v", got, w.applies)
	}
	w.config(`{"docker": {}}`)
	if code, out, _ := w.run(answers(""), "ext", "remove", "hindsight"); code != 0 || !strings.HasPrefix(out, "hindsight is not in ") {
		t.Errorf("exit %d: %q", code, out)
	}
	w.state = `{` + dockerInstalled + `}`
	if code, _, errOut := w.run(nil, "ext", "remove", "mise"); code != 1 || !strings.Contains(errOut, "mise is not installed") {
		t.Errorf("exit %d: %q", code, errOut)
	}
}

func TestPurgeRemovesThenDeletesTheDataItNamesAfterAsking(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config(`{"docker": {}, "hindsight": {}}`)
	w.state = `{` + dockerInstalled + `, ` + memoryInstalled + `}`
	data := filepath.Join(w.root, "var", "lib", "hindsight")
	backups := filepath.Join(w.root, "var", "backups", "abox", "hindsight", "final-20260102T030405Z")
	w.write(filepath.Join(data, "pg", "PG_VERSION"), "16\n")
	w.write(filepath.Join(backups, "hindsight.dump"), "dump\n")
	w.apply = func(context.Context, *apply.Box, string) error {
		w.applies = append(w.applies, true)
		// the removal leaves Memory's remnant: its journal's purge entries
		w.state = `{` + dockerInstalled + `, "hindsight": {"v": 3, "origin": "abox", "version": "1.0.0", "status": "removed", "journal": [` +
			`{"n": 1, "kind": "data-dir", "key": "/var/lib/hindsight", "undo": "purge", "gen": 1},` +
			`{"n": 2, "kind": "data-dir", "key": "/var/backups/hindsight", "undo": "purge", "gen": 1}]}}`
		w.write(filepath.Join(w.root, "etc", "abox", "instance.json"), `{"schema":"abox/instance@1","schema_version":1,"extensions":`+w.state+"}\n")
		return nil
	}
	code, out, _ := w.run(answers("", "n"), "ext", "purge", "hindsight")
	if code != 0 || !strings.Contains(out, "this deletes the data of hindsight and cannot be undone:\n  <ROOT>/var/lib/hindsight\n  <ROOT>/var/backups/abox/hindsight\n") ||
		!strings.HasSuffix(out, "nothing was deleted\n") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if _, err := os.Stat(data); err != nil || w.extensions() != `{"docker":{}}` {
		t.Fatalf("the data or the config: %v %s", err, w.extensions())
	}
	code, out, errOut := w.run(func(h *clitest.Harness) { h.Prompt.Answers = []string{"y"} }, "ext", "purge", "hindsight")
	if code != 0 || !strings.HasSuffix(out, "\n✓ Deleted hindsight's data\npurged hindsight: deleted <ROOT>/var/lib/hindsight, <ROOT>/var/backups/abox/hindsight\n") {
		t.Fatalf("exit %d: %q %s", code, out, errOut)
	}
	for _, gone := range []string{data, filepath.Dir(backups)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s: %v", gone, err)
		}
	}
	if len(w.applies) != 1 {
		t.Errorf("applies %v", w.applies)
	}
	if got := w.read(filepath.Join(w.root, "etc", "abox", "instance.json")); strings.Contains(got, `"hindsight"`) {
		t.Errorf("the purge left the remnant: %s", got)
	}
	w.state = `{` + dockerInstalled + `}`
	if code, out, _ := w.run(nil, "ext", "purge", "hindsight", "--yes"); code != 0 || out != "hindsight keeps no data on this box, so there is nothing to purge\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	// the operations' lines: the removal planned and applied, the purge asked what it deletes, then confirmed
	var trail []string
	for _, l := range w.trail() {
		trail = append(trail, fmt.Sprintf("%s %v %s %s", l.Op, l.Args, l.Outcome, l.Via))
	}
	if want := []string{"ext.remove map[id:hindsight step:plan] ok cli", "ext.remove map[id:hindsight step:apply] ok cli",
		"ext.purge map[confirmed:false id:hindsight] ok cli", "ext.purge map[confirmed:false id:hindsight] ok cli",
		"ext.purge map[confirmed:true id:hindsight] ok cli",
		// nothing kept: asked and confirmed with nothing to delete
		"ext.purge map[confirmed:false id:hindsight] ok cli", "ext.purge map[confirmed:true id:hindsight] ok cli"}; !slices.Equal(trail, want) {
		t.Errorf("the trail: %q", trail)
	}

	// a remnant whose data are gone already: nothing to delete or ask, but the remnant goes, audited
	w.state = `{` + dockerInstalled + `, "hindsight": {"v": 3, "origin": "abox", "version": "1.0.0", "status": "removed", "journal": [` +
		`{"n": 1, "kind": "data-dir", "key": "/var/lib/hindsight", "undo": "purge", "gen": 1}]}}`
	if code, out, errOut := w.run(nil, "ext", "purge", "hindsight"); code != 0 || out != "hindsight keeps no data on this box, so there is nothing to purge\n" {
		t.Errorf("exit %d: %q %s", code, out, errOut)
	}
	if got := w.read(filepath.Join(w.root, "etc", "abox", "instance.json")); strings.Contains(got, `"hindsight"`) {
		t.Errorf("the purge left the remnant: %s", got)
	}
	if lines := w.trail(); len(lines) != 9 || lines[8].Op != "ext.purge" || lines[8].Args["confirmed"] != true || lines[8].Outcome != "ok" {
		t.Errorf("the trail: %+v", lines)
	}
}

func TestTheVerbsHoldTheAdminsFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	before := w.read(w.src)
	lockPath := adminfiles.LockPath(filepath.Join(w.root, "home", "tester"), "config")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	other, held, err := sys.TryLock(lockPath)
	if err != nil || !held {
		t.Fatal(err)
	}
	_ = other.Record([]byte(`{"user":"tester","via":"web","since":"2026-11-10 11:00:00 UTC"}`))
	code, _, errOut := w.run(nil, "ext", "add", "mise", "--yes")
	if code == 0 || !strings.Contains(errOut, "being edited in the web UI by tester since 2026-11-10 11:00:00 UTC") {
		t.Errorf("under the web's lock: %d %q", code, errOut)
	}
	if w.read(w.src) != before || len(w.applies) != 0 {
		t.Errorf("the refusal wrote or applied")
	}
	other.Release()
	if code, _, errOut := w.run(nil, "ext", "add", "mise", "--yes"); code != 0 {
		t.Errorf("after the release: %d %s", code, errOut)
	}
	again, held, err := sys.TryLock(lockPath)
	if err != nil || !held {
		t.Fatalf("the verb kept the lock: %v", err)
	}
	again.Release()
}

func TestTheVerbsPrintTheirResultAsJSON(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, _, errOut := w.run(nil, "ext", "add", "mise", "--json")
	if code != 2 || !strings.Contains(errOut, "ext add --json needs --yes, because --json asks no questions") {
		t.Errorf("--json without --yes: %d %q", code, errOut)
	}
	code, out, errOut := w.run(nil, "ext", "add", "mise", "--json", "--yes")
	var got Changed
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got.ID != "mise" || got.Action != "added" || !got.Applied ||
		strings.Contains(errOut, "adding mise") {
		t.Errorf("ext add --json: %d %q %q", code, out, errOut)
	}
	// -v: the details on standard error, the answer alone on standard output
	code, out, errOut = w.run(nil, "-v", "ext", "add", "mise", "--json", "--yes")
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || !strings.Contains(errOut, "mise is in <ROOT>/home/tester/.abox/config.json") {
		t.Errorf("ext add -v --json: %d %q %q", code, out, errOut)
	}
	code, out, _ = w.run(nil, "ext", "remove", "mise", "--json", "--yes")
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got.Action != "removed" || !got.Applied {
		t.Errorf("ext remove --json: %d %q", code, out)
	}
}

// An added extension that is not connected yet names its connect command instead of ext status.
func TestAnAddSaysHowToConnect(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	(&Changed{ID: "forge", Action: "added", Applied: true, NotConnected: "sudo abox forge setup"}).Human(&b, nil)
	if b.String() != "added forge\nIt is not connected yet. Run sudo abox forge setup to connect it\n" {
		t.Errorf("%q", b.String())
	}
}
