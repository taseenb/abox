package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const repo, golden = "../../..", "../../testdata/site-reference"

// The generated reference is a reviewed golden (ABOX_GOLDEN_UPDATE=1 rewrites it; review the diff). The manifest's page is
// ext.ManifestReference's: TestTheManifestPageIsTheReference holds it.
func TestDocsGenerated(t *testing.T) {
	got, err := generate(repo)
	if err != nil {
		t.Fatal(err)
	}
	delete(got, "manifest.md")
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.RemoveAll(golden); err != nil {
			t.Fatal(err)
		}
		for name, text := range got {
			path := filepath.Join(golden, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := map[string]string{}
	err = filepath.WalkDir(golden, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(golden, path)
		want[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: in the golden, not generated (ABOX_GOLDEN_UPDATE=1)", name)
		}
	}
	for name, text := range got {
		if want[name] != text {
			t.Errorf("%s: generated differs from the golden (ABOX_GOLDEN_UPDATE=1 writes it; review the diff)", name)
		}
	}
}

// referenceWordsMax: the generated CLI reference's words at most, counted as wc -w counts them.
// Help that outgrows it is shortened (DEVELOPMENT.md section 9), not the cap raised.
const referenceWordsMax = 8000

// The CLI reference (site/src/content/docs/reference/cli/*.md) stays at referenceWordsMax words or fewer.
func TestTheCLIReferenceStaysShort(t *testing.T) {
	pages := cliPages(registry())
	total, counts := 0, []string{}
	for _, name := range sortedKeys(pages) {
		n := len(strings.Fields(pages[name]))
		total += n
		counts = append(counts, fmt.Sprintf("  %-20s %5d", name, n))
	}
	if total > referenceWordsMax {
		t.Errorf("the CLI reference has %d words, more than %d: shorten the help (DEVELOPMENT.md section 9, Style):\n%s",
			total, referenceWordsMax, strings.Join(counts, "\n"))
	}
}

func TestACommandAppearsOnItsGroupsPage(t *testing.T) {
	reg := cli.NewRegistry()
	run := func(context.Context, *cli.Env, []string) (cli.Result, error) { return nil, nil }
	reg.Add(
		cli.Simple(cli.Spec{Path: []string{"widget", "spin"}, Args: "<ID>", Summary: "spin a widget", Long: "Spins it | twice.", Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice], Needs: cli.NeedRoot}, run),
		cli.Simple(cli.Spec{Path: []string{"widget", "hush"}, Summary: "hidden", Where: cli.OnBox, Remote: cli.RemoteDecode, Decode: cli.DecodeAs[*cli.Notice], Hidden: true}, run),
		cli.Simple(cli.Spec{Path: []string{"ping"}, Summary: "answer pong", Where: cli.Anywhere}, run),
	)
	pages := cliPages(reg)
	page := pages["cli/widget.md"]
	if row := "| [`abox widget spin`](/docs/reference/cli/widget/#abox-widget-spin) | box | root |"; !strings.Contains(pages["cli/index.md"], row) {
		t.Errorf("the index lacks %q:\n%s", row, pages["cli/index.md"])
	}
	for _, want := range []string{
		// the help's line in sentence case, with a full stop
		"## abox widget spin", "Spin a widget.", "abox widget spin <ID>", "Spins it | twice.", "- `--json`\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("widget.md lacks %q:\n%s", want, page)
		}
	}
	// the common --json is listed bare on a page, and the index says once what it does
	if strings.Contains(page, "`--json`:") || !strings.Contains(pages["cli/index.md"], "`--json` prints JSON wherever a command lists it.") {
		t.Errorf("--json on the page or in the index:\n%s", page)
	}
	if strings.Contains(page, "hush") {
		t.Errorf("a hidden command is on the page")
	}
	if !strings.Contains(pages["cli/abox.md"], "## abox ping") {
		t.Errorf("a one-word command is not on the top-level page")
	}
	if !strings.Contains(pages["cli/index.md"], "(/docs/reference/cli/abox/#abox-ping)") {
		t.Errorf("the index does not link a one-word command to the top-level page")
	}
}

func TestTheManifestPageIsTheReference(t *testing.T) {
	_, refBody, _ := strings.Cut(string(ext.ManifestReference("")), "# extension.json, key by key\n\n")
	_, pageBody, _ := strings.Cut(manifestPage(), generated+"\n")
	if refBody == "" || pageBody != refBody {
		t.Fatalf("the manifest page is not the reference below its title")
	}
}

func TestEveryOfficialExtensionHasACard(t *testing.T) {
	pages, err := extensionPages(repo)
	if err != nil {
		t.Fatal(err)
	}
	manifests, _ := filepath.Glob(filepath.Join(repo, "extensions", "*", ext.ManifestFile))
	if len(manifests) == 0 || len(pages) != len(manifests)+1 {
		t.Fatalf("%d pages for %d manifests", len(pages), len(manifests))
	}
	for _, path := range manifests {
		id := filepath.Base(filepath.Dir(path))
		if !strings.Contains(pages["extensions/"+id+".md"], "| Id | `"+id+"` |") {
			t.Errorf("no card for %s", id)
		}
		hand, err := os.ReadFile(filepath.Join(repo, HandWritten, id+".md"))
		if err != nil || !strings.Contains(pages["extensions/"+id+".md"], strings.TrimSpace(string(hand))) {
			t.Errorf("the page of %s does not carry its hand-written half (%v)", id, err)
		}
		if !strings.Contains(pages["extensions/index.md"], "(/docs/reference/extensions/"+id+"/)") {
			t.Errorf("the index does not link %s", id)
		}
	}
}

func TestACardNamesASecretAndShowsNoValue(t *testing.T) {
	m, err := ext.Parse([]byte(`{"id": "fixture", "version": "1.0.0", "name": "Fixture", "description": "A fixture.",
		"credentials": {"fixture_key": {"generate": "hex32"}},
		"services": {"main": {"run": ["/bin/true"], "env": {"TOKEN": "literal-value-0123", "KEY": "{{credentials.fixture_key}}"}, "credentials": ["fixture_key"]}}}`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page := card(m, m.Risk(nil), "")
	if !strings.Contains(page, "| `fixture_key` | generated by abox |") {
		t.Errorf("the secret is not named:\n%s", page)
	}
	for _, leak := range []string{"literal-value-0123", "credentials.fixture_key", "TOKEN"} {
		if strings.Contains(page, leak) {
			t.Errorf("the card shows %q", leak)
		}
	}
}

func TestAnExtensionWithoutAHandWrittenPageFails(t *testing.T) {
	fake := t.TempDir()
	if err := os.CopyFS(filepath.Join(fake, "extensions"), os.DirFS(filepath.Join(repo, "extensions"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(fake, "contracts"), os.DirFS(filepath.Join(repo, "contracts"))); err != nil {
		t.Fatal(err)
	}
	if _, err := extensionPages(fake); err == nil || !strings.Contains(err.Error(), "no hand-written page") {
		t.Fatalf("an official extension without its page did not fail: %v", err)
	}
}

func TestWriteReplacesTheFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ref")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{"a/b.md": "b", "c.md": "c"}
	if err := write(fsysForTest(), dir, pages); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			data, _ := os.ReadFile(path)
			rel, _ := filepath.Rel(dir, path)
			got[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	if !reflect.DeepEqual(got, pages) {
		t.Fatalf("got %v", got)
	}
}

func fsysForTest() sys.OSFS { return sys.OSFS{NoSync: true} }

// The entry (true) is shown first, a hooks/ path second.
func TestAKeysFirstExampleIsTheEntry(t *testing.T) {
	for _, line := range strings.Split(manifestPage(), "\n") {
		cells := strings.Split(line, " | ")
		if !strings.HasPrefix(line, "| `") || len(cells) < 4 {
			continue
		}
		desc := cells[len(cells)-1]
		if strings.Contains(desc, "hooks/") && strings.Contains(desc, "true") && !strings.HasPrefix(desc, "true") {
			t.Errorf("%s: its description does not lead with true: %.80s", cells[0], desc)
		}
	}
}
