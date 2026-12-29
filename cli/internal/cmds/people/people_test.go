package people_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/people"
	"github.com/taseenb/abox/cli/internal/cmds/project"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	repos.Register(reg, nil)
	project.Register(reg)
	people.Register(reg)
	return reg
}

type world struct {
	t          *testing.T
	root, home string
	src        string
}

// newWorld: a box whose admin's file configures o/a, deployed as it is.
func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	w := &world{t: t, root: root, home: filepath.Join(root, "home", "tester")}
	w.src = filepath.Join(w.home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "<ROOT>", root)
	text = strings.Replace(text, `"repos": []`, `"repos": [{"slug": "o/a", "base": "main"}]`, 1)
	w.write(w.src, text)
	w.write(w.deployed(), text)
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
	contracttest.BindRepoHost(t, root, &contracttest.RepoHostFake{Accounts: map[string]string{"alice": "77"}})
	fakeApply(t, func(context.Context, *apply.Box, string) error {
		w.write(w.deployed(), w.read()) // the admin's file deployed, as config sync does
		return nil
	})
	return w
}

func (w *world) write(path, text string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) deployed() string { return filepath.Join(w.root, "etc", "abox", "config.json") }

func (w *world) read() string {
	w.t.Helper()
	data, err := os.ReadFile(w.src)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"})
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + w.home + ":/bin/bash\n")
	h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	code := h.Run(registry(), args...)
	return code, h.Out.String(), h.Err.String()
}

func (w *world) want(args []string, code int, out string) {
	w.t.Helper()
	got, stdout, stderr := w.run(args...)
	if got != code || stdout != out {
		w.t.Errorf("%v: exit %d\n%s\nwant exit %d\n%s\nstderr %s", args, got, stdout, code, out, stderr)
	}
}

// applied: the apply's step line before a change's summary
const applied = "✓ Applied · nothing to restart\n"

func TestAddListAndRemove(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"people", "list"}, 0, "The box's list\n  nobody. Run sudo abox people add NAME github:LOGIN to add someone\n")
	w.want([]string{"people", "add", "alice", "github:alice", "--yes"}, 0, applied+"added alice (github:alice) to the box's list\n")
	w.want([]string{"people", "add", "alice", "slack:U024BE7LH", "--yes"}, 0,
		applied+"added slack:U024BE7LH to alice on the box's list\n")
	w.want([]string{"project", "add", "shop", "o/a", "--yes"}, 0, applied+"added project shop (o/a)\n")
	w.want([]string{"people", "add", "bob", "github:bob", "--project", "shop", "--yes"}, 0, applied+
		"added bob (github:bob) to shop's list\nshop had no list of its own. Now only the people on it can act on shop's repositories.\n")
	w.want([]string{"people", "list"}, 0, "The box's list\n  alice: github:alice (no account number), slack:U024BE7LH (no account number)\nshop's list\n  bob: github:bob (no account number)\n")
	w.want([]string{"people", "list", "--json"}, 0, `{"lists":[{"people":[{"name":"alice","ids":["github:alice","slack:U024BE7LH"]}],`+
		`"deployed":true},{"project":"shop","people":[{"name":"bob","ids":["github:bob"]}],"deployed":true}]}`+"\n")
	w.want([]string{"people", "remove", "slack:U024BE7LH", "--yes"}, 0, applied+"removed slack:U024BE7LH from alice on the box's list\n")
	w.want([]string{"people", "remove", "github:bob", "--project", "shop", "--yes"}, 0,
		applied+"removed bob and github:bob, its last id, from shop's list\n")
	w.want([]string{"people", "remove", "alice", "--yes"}, 0, applied+"removed alice from the box's list\n")
}

// A person of the repo host's is stored with the account that the host gives; when it can't tell, nothing is written.
func TestAnAddAsksTheRepoHostForTheAccount(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"people", "add", "alice", "forge:alice", "--yes"}, 0, applied+"added alice (forge:alice#77) to the box's list\n")
	w.want([]string{"people", "list"}, 0, "The box's list\n  alice: forge:alice (account 77)\n")
	before := w.read()
	refused := func(why string, words ...string) {
		t.Helper()
		code, _, stderr := w.run(append([]string{"people", "add"}, append(words, "--yes")...)...)
		if code != 1 || !strings.Contains(stderr, why) || w.read() != before {
			t.Errorf("%v: exit %d, stderr %q, want %q and nothing written", words, code, stderr, why)
		}
	}
	refused("nobody was added, because abox can't check the account of forge:nobody: the fake has no account nobody", "bob", "slack:U1", "forge:nobody")
	refused("forge:alice is account 77, not 78.", "bob", "forge:alice#78")
	contracttest.DeadRepoHost(t, w.root)
	refused("nobody was added, because abox can't check the account of forge:bob", "bob", "forge:bob")
	if err := os.RemoveAll(filepath.Join(w.root, "run", "abox-svc", "repo-host-1")); err != nil {
		t.Fatal(err)
	}
	refused("nobody was added, because abox can't check the account: ", "bob", "forge:bob")
}

// `abox people list` shows agentd's recent refusals under the lists, from status.json as the web does; --json carries
// them; none, or a status that cannot be read: no block.
func TestTheListShowsTheRecentRefusals(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"people", "add", "alice", "github:alice", "--yes"}, 0, applied+"added alice (github:alice) to the box's list\n")
	status := filepath.Join(w.root, "home", "abox", ".local", "state", "abox", "status.json")
	w.write(status, `{"refusals":[{"at":"2026-12-19T08:00:00.000Z","person":"github:Mallory","name":"mallory","thread":"o/a#7","repo":"o/a"},`+
		`{"at":"2026-12-18T21:30:00Z","person":"github:ghost","name":"","thread":"o/a#3"}]}`)
	w.want([]string{"people", "list"}, 0, "The box's list\n  alice: github:alice (no account number)\nRecent refusals\n"+
		"  2026-12-19 08:00 UTC  github:Mallory (mallory) on o/a#7\n  2026-12-18 21:30 UTC  github:ghost on o/a#3\n")
	w.want([]string{"people", "list", "--json"}, 0, `{"lists":[{"people":[{"name":"alice","ids":["github:alice"]}],"deployed":true}],`+
		`"refusals":[{"at":"2026-12-19T08:00:00.000Z","person":"github:Mallory","name":"mallory","thread":"o/a#7","repo":"o/a"},`+
		`{"at":"2026-12-18T21:30:00Z","person":"github:ghost","name":"","thread":"o/a#3","repo":""}]}`+"\n")
	w.write(status, `{"refusals":[],"surprise":1}`)
	w.want([]string{"people", "list"}, 0, "The box's list\n  alice: github:alice (no account number)\n")
}

// listCommand: `abox people list` as registered.
func listCommand(t *testing.T) *cli.Command {
	t.Helper()
	for _, c := range registry().All() {
		if c.Name() == "people list" {
			return c
		}
	}
	t.Fatal("no people list")
	return nil
}

// The refusals are the service account's: the client runs the list with sudo on the box (asked once, as abox history)
// and prints the box's answer as the box does; a run without root lists the people and says how to see the refusals,
// never silently without them.
func TestTheListWithoutRootSaysTheRefusalsNeedIt(t *testing.T) {
	if c := listCommand(t); !c.SudoOnBox || c.Needs&cli.NeedRoot != 0 || c.Remote != cli.RemoteDecode || c.Decode == nil {
		t.Fatalf("people list: %+v", c.Spec)
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	w := newWorld(t)
	w.want([]string{"people", "add", "alice", "github:alice", "--yes"}, 0, applied+"added alice (github:alice) to the box's list\n")
	state := filepath.Join(w.root, "home", "abox", ".local", "state", "abox")
	w.write(filepath.Join(state, "status.json"), `{"refusals":[{"at":"2026-12-19T08:00:00Z","person":"github:mallory","name":"","thread":"o/a#7"}]}`)
	withRoot := "The box's list\n  alice: github:alice (no account number)\nRecent refusals\n  2026-12-19 08:00 UTC  github:mallory on o/a#7\n"
	w.want([]string{"people", "list"}, 0, withRoot)
	decoded := func(json string) string {
		t.Helper()
		res, err := listCommand(t).Decode([]byte(json))
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		res.Human(&b, nil)
		return b.String()
	}
	_, answer, _ := w.run("people", "list", "--json")
	if got := decoded(answer); got != withRoot {
		t.Errorf("the client prints the box's answer:\n%s\nwant\n%s", got, withRoot)
	}

	if err := os.Chmod(state, 0); err != nil { // the service account's folder, as an admin without root meets it
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(state, 0o700) })
	withoutRoot := "The box's list\n  alice: github:alice (no account number)\nThe recent refusals need root: sudo abox people list shows them.\n"
	w.want([]string{"people", "list"}, 0, withoutRoot)
	_, answer, _ = w.run("people", "list", "--json")
	if !strings.Contains(answer, `"refusals_need_root":true`) || strings.Contains(answer, `"refusals":`) {
		t.Errorf("--json without root: %s", answer)
	}
	if got := decoded(answer); got != withoutRoot {
		t.Errorf("the client prints the box's answer without root:\n%s\nwant\n%s", got, withoutRoot)
	}
}

// GitHub's ghost names a deleted account: never added, in any case.
func TestGhostIsNeverAdded(t *testing.T) {
	w := newWorld(t)
	before := w.read()
	for _, id := range []string{"github:ghost", "github:Ghost"} {
		code, _, errOut := w.run("people", "add", "nobody", "github:alice", id, "--yes")
		if code != 1 || !strings.Contains(errOut, "github:ghost names a deleted account and cannot be listed.") {
			t.Errorf("%s: exit %d %q", id, code, errOut)
		}
	}
	if w.read() != before {
		t.Error("a refusal changed the file")
	}
}

func TestTheRefusals(t *testing.T) {
	w := newWorld(t)
	w.want([]string{"people", "add", "alice", "github:alice", "--yes"}, 0, applied+"added alice (github:alice) to the box's list\n")
	before := w.read()
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"people", "add", "bob", "github:Alice", "--yes"}, 1, "github:Alice is already on the box's list. It belongs to alice."},
		{[]string{"people", "add", "bob", "bob", "--yes"}, 1,
			"bob is not a valid id. An id is SOURCE:HANDLE, as github:alice or slack:U024BE7LH."},
		{[]string{"people", "add", "bob", "github:bob", "--project", "nope", "--yes"}, 1, "no project named nope"},
		{[]string{"people", "add", "bob", "--yes"}, 2, "people add needs a name and one or more ids, NAME ID..."},
		{[]string{"people", "remove", "carol", "--yes"}, 1,
			"Nobody on the box's list is called carol. Run abox people list to see the lists."},
		{[]string{"people", "remove", "--yes"}, 2, "people remove needs one name or id, NAME|ID"},
		{[]string{"people", "add", "bob", "github:bob"}, 1, "Not applied, because there is no terminal to ask. Run "},
	} {
		code, _, errOut := w.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d %q (want %d %q)", c.args, code, errOut, c.code, c.err)
		}
	}
	if w.read() != before {
		t.Error("a refusal changed the file")
	}
}
