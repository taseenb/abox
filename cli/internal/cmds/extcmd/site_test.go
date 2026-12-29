package extcmd

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// The site's hand-written pages (site/src/content/docs, minus reference/) hold three kinds of marked fenced block
// (an extension.json, an ext init file, an example's file):
const sitePages = "../../../../site/src/content/docs"

var (
	manifestFence = regexp.MustCompile("^```json\\b.*\\btitle=\"(?:[^\"]*/)?extension\\.json\"")
	initMarker    = regexp.MustCompile(`^<!-- (ext-init: init-[a-z0-9-]+/[^ ]+) -->$`)
	// an example's file (examples/NAME/PATH): the tutorial's final files are examples/hello-world's
	exampleMarker = regexp.MustCompile(`^<!-- (example: [a-z0-9-]+/[^ ]+) -->$`)
	examplesDir   = "../../../../examples"
)

type fence struct {
	line         int
	manifest     bool
	golden, body string
}

func fences(page string) ([]fence, []string) {
	var out []fence
	var problems []string
	lines := strings.Split(page, "\n")
	golden := ""
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := initMarker.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			golden = m[1]
			continue
		}
		if m := exampleMarker.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			golden = m[1]
			continue
		}
		trimmed := strings.TrimSpace(l)
		if !strings.HasPrefix(trimmed, "```") {
			if trimmed != "" && golden != "" {
				problems = append(problems, fmt.Sprintf("%d: <!-- %s --> is not followed by a fenced block", i+1, golden))
				golden = ""
			}
			continue
		}
		f := fence{line: i + 1, manifest: manifestFence.MatchString(trimmed), golden: golden}
		golden = ""
		var body []string
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != "```"; i++ {
			body = append(body, lines[i])
		}
		if f.manifest || f.golden != "" {
			f.body = strings.Join(body, "\n") + "\n"
			out = append(out, f)
		}
	}
	if golden != "" {
		problems = append(problems, fmt.Sprintf("<!-- %s --> ends the page", golden))
	}
	return out, problems
}

// impliedFolder: a fragment's implied files: main.ts, and page.ts when web is declared.
func impliedFolder(m *ext.Manifest) {
	if m.Entry == "" {
		m.Entry = ext.EntryFiles[0]
	}
	if m.Web != nil && len(m.Page) == 0 {
		m.PageScript, m.Page = ext.PageScripts[0], []string{ext.PageIndex, ext.PageScriptJS}
	}
}

// checkPage: every problem of the page's marked blocks (FILE:LINE: WHAT), and the count of each kind.
func checkPage(file string) (problems []string, manifests, inits, examples int) {
	data, err := os.ReadFile(file)
	if err != nil {
		return []string{err.Error()}, 0, 0, 0
	}
	blocks, structural := fences(string(data))
	for _, p := range structural {
		problems = append(problems, file+":"+p)
	}
	for _, f := range blocks {
		at := fmt.Sprintf("%s:%d", file, f.line)
		if f.manifest {
			manifests++
			m, err := ext.Parse([]byte(f.body), "fragment")
			if err != nil {
				problems = append(problems, at+": "+err.Error())
			} else {
				impliedFolder(m)
				for _, p := range m.Check(m.ID, func(string) bool { return true }) {
					problems = append(problems, at+": "+p)
				}
			}
		}
		kind, rel, _ := strings.Cut(f.golden, ": ")
		want, err := []byte(nil), error(nil)
		switch kind {
		case "ext-init":
			inits++
			want, err = os.ReadFile(filepath.Join("testdata", "golden", filepath.FromSlash(rel)))
		case "example":
			examples++
			want, err = os.ReadFile(filepath.Join(examplesDir, filepath.FromSlash(rel)))
		default:
			continue
		}
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %s %s: %v", at, kind, rel, err))
		case !bytes.Equal(bytes.TrimRight(want, "\n"), bytes.TrimRight([]byte(f.body), "\n")):
			problems = append(problems, fmt.Sprintf("%s: the block is not %s's %s:\n%s", at, kind, rel, want))
		}
	}
	return problems, manifests, inits, examples
}

// Every manifest on the site validates and every ext init file shown is its golden.
func TestTheSitesManifestsValidateAndItsInitFilesAreTheGoldens(t *testing.T) {
	t.Parallel()
	tutorialInits, tutorialExamples := 0, 0
	err := filepath.WalkDir(sitePages, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "reference" && filepath.Dir(path) == filepath.Clean(sitePages) {
			return filepath.SkipDir
		}
		if d.IsDir() || !(strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".mdx")) {
			return nil
		}
		problems, _, inits, examples := checkPage(path)
		for _, p := range problems {
			t.Error(p)
		}
		if strings.Contains(filepath.ToSlash(path), "/tutorial/") {
			tutorialInits += inits
			tutorialExamples += examples
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if tutorialInits == 0 {
		t.Error("the tutorial shows none of ext init's files (<!-- ext-init: init-VARIANT/PATH --> before a fenced block)")
	}
	// the tutorial's end state is examples/hello-world: its two final files, each marked
	if tutorialExamples != 2 {
		t.Errorf("the tutorial shows %d of examples/hello-world's files, want its extension.json and main.ts "+
			"(<!-- example: hello-world/PATH --> before each final block)", tutorialExamples)
	}
}

func TestTheSiteCheckerRefusesItsBadFixtures(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		file             string
		ok               bool
		manifests, inits int
	}{
		{"testdata/site/good.md", true, 1, 1},
		{"testdata/site/bad-manifest.md", false, 1, 0},
		{"testdata/site/bad-init.md", false, 0, 1},
	} {
		problems, manifests, inits, _ := checkPage(c.file)
		if (len(problems) == 0) != c.ok || manifests != c.manifests || inits != c.inits {
			t.Errorf("%s: problems %q, %d manifests, %d init files; want ok %v, %d, %d", c.file, problems, manifests, inits, c.ok, c.manifests, c.inits)
		}
	}
}
