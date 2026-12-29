package ext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const sitePages = "../../../site/src/content/docs"

type guideBlock struct{ lang, text, section string }

func guideBlocks(doc string) []guideBlock {
	var blocks []guideBlock
	var cur *guideBlock
	section := ""
	for _, line := range strings.SplitAfter(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case cur == nil && strings.HasPrefix(line, "## "):
			section = trimmed
		case cur == nil && strings.HasPrefix(trimmed, "```"):
			// the site's blocks carry a title after the language: ```json title="hello/extension.json"
			lang, _, _ := strings.Cut(strings.TrimPrefix(trimmed, "```"), " ")
			cur = &guideBlock{lang: lang, section: section}
		case cur != nil && trimmed == "```":
			blocks = append(blocks, *cur)
			cur = nil
		case cur != nil:
			cur.text += line
		}
	}
	return blocks
}

// A whole manifest names an identity (an event source's item has an id, no version).
var wholeManifest = regexp.MustCompile(`(?s)^\s*\{.*"id"\s*:.*"version"\s*:`)

// guideManifests: each whole manifest in its own folder with the icon it names (abox's placeholder), its section's yaml
// as compose.yaml, a web/index.html when it has `web`.
func guideManifests(t *testing.T, doc, dir string) []string {
	t.Helper()
	blocks := guideBlocks(doc)
	var dirs []string
	for i, b := range blocks {
		if b.lang != "json" || !wholeManifest.MatchString(b.text) {
			continue
		}
		d := filepath.Join(dir, fmt.Sprintf("block-%d", i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, ManifestFile), []byte(b.text), 0o644); err != nil {
			t.Fatal(err)
		}
		var keys map[string]json.RawMessage
		var icon string
		if json.Unmarshal([]byte(b.text), &keys) == nil && json.Unmarshal(keys["icon"], &icon) == nil && cleanRelative(icon) {
			if err := os.WriteFile(filepath.Join(d, filepath.FromSlash(icon)), PlaceholderIcon(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if keys["web"] != nil {
			if err := os.MkdirAll(filepath.Join(d, "web"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, "web", "index.html"), []byte("<!doctype html>\n<title>page</title>\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, y := range blocks {
			if y.lang == "yaml" && y.section == b.section {
				if err := os.WriteFile(filepath.Join(d, ComposeFile), []byte(y.text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		dirs = append(dirs, d)
	}
	return dirs
}

var payloadFile = regexp.MustCompile(`"(?:\{\{ext\.dir\}\}/)?([a-z-]+(?:/[a-z-]+)*\.ts)"`)

// givePageFiles: the files a page shows in blocks of their own: the entry, and the TypeScript files the manifest
// names (hooks and commands).
func givePageFiles(t *testing.T, dir string) {
	t.Helper()
	manifest, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	files := []string{"main.ts"}
	for _, m := range payloadFile.FindAllStringSubmatch(string(manifest), -1) {
		files = append(files, m[1])
	}
	for _, rel := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("export {};\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Every whole manifest of the site's guide and tutorial pages is valid too: a reader copies it as it is.
func TestTheSitesManifestsAreValid(t *testing.T) {
	var pages []string
	for _, folder := range []string{"guide", "tutorial"} {
		found, err := filepath.Glob(filepath.Join(sitePages, folder, "*.md"))
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, found...)
	}
	seen := 0
	for _, page := range pages {
		doc, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range guideManifests(t, string(doc), t.TempDir()) {
			seen++
			givePageFiles(t, d)
			if v := ValidateOutside(osReader(), d, nil); !v.OK {
				t.Errorf("%s, %s (the page's fenced blocks counted from 0): %q", page, filepath.Base(d), v.Problems)
			}
		}
	}
	if seen < 5 {
		t.Fatalf("%d whole manifests in %d pages, want 5 at least", seen, len(pages))
	}
}

// The test finds a broken manifest, and takes only whole ones: not a fragment, not an event source's item.
func TestTheGuidesManifestsTestCatchesABrokenOne(t *testing.T) {
	doc := "## A\n\n```json\n{\n  \"id\": \"bad-one\",\n  \"version\": \"0.1.0\",\n  \"name\": \"B\",\n  \"description\": \"B.\",\n  \"servises\": {}\n}\n```\n\n" +
		"## B\n\n```json\n\"files\": []\n```\n\n```json\n{\"id\": \"0001\", \"repo\": \"OWNER/REPO\", \"body\": \"x\"}\n```\n"
	dirs := guideManifests(t, doc, t.TempDir())
	if len(dirs) != 1 {
		t.Fatalf("%d manifests, want 1: %q", len(dirs), dirs)
	}
	if v := ValidateOutside(osReader(), dirs[0], nil); v.OK || !strings.Contains(strings.Join(v.Problems, "\n"), "servises: unknown key") {
		t.Errorf("a broken manifest passed: %q", v.Problems)
	}
}

// A whole manifest with a page's key is given its page: the guide can show a page extension's whole manifest.
func TestTheGuidesPageManifestIsGivenItsPage(t *testing.T) {
	doc := "## C\n\n```json\n{\n  \"id\": \"hello-page\",\n  \"version\": \"0.1.0\",\n  \"name\": \"Hello page\",\n  \"description\": \"A page.\",\n  \"icon\": \"icon.png\",\n  \"web\": { \"ops\": [\"ext.status\"] }\n}\n```\n"
	dirs := guideManifests(t, doc, t.TempDir())
	if len(dirs) != 1 {
		t.Fatalf("%d manifests, want 1: %q", len(dirs), dirs)
	}
	if v := ValidateOutside(osReader(), dirs[0], nil); !v.OK {
		t.Errorf("a page's whole manifest did not validate: %q", v.Problems)
	}
}
