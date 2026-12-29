package ext

import (
	"strings"
	"testing"
)

// The one rule of what never ships: ext init's files for the author's tools, at the tree's root or a contract's folder
// only.
func TestTheAuthorsToolingIsAFixedSet(t *testing.T) {
	for name, want := range map[string]bool{
		"extension.schema.json": true, "abox-ext.d.ts": true, "tsconfig.json": true, "test/x.test.ts": true,
		"test/fixtures/a.json": true, "contracts/repo-host@1/fake.ts": true, "contracts/trigger@1/check.ts": true,
		"package.json": false, "README.md": false, "extension.json": false, "main.ts": false, "tests/x.ts": false,
		"services/test/x.ts": false, "services/tsconfig.json": false, "contracts/lib/listen.ts": false,
		"contracts/repo-host@1/contract.json": false, "contracts/fake.ts": false, "contracts/a/b/fake.ts": false,
		"x/contracts/a/fake.ts": false, "testing.ts": false, "test": false,
	} {
		if got := AuthorTooling(name); got != want {
			t.Errorf("AuthorTooling(%q) = %v, want %v", name, got, want)
		}
	}
}

// A manifest that names a file of the set is told the file never ships, whether the tree read left it out or the
// folder on disk still holds it.
func TestAManifestNamingTheAuthorsToolingIsAProblemThatSaysSo(t *testing.T) {
	never := "is the author's tooling, which never ships to the box"
	for extra, want := range map[string]string{
		`"services": {"a": {"run": ["{{ext.dir}}/test/serve"]}}`:                                        "services.a.run: test/serve " + never,
		`"ops": {"go": {"summary": "Go.", "run": ["{{ext.dir}}/abox-ext.d.ts"]}}`:                       "ops.go.run: abox-ext.d.ts " + never,
		`"files": [{"source": "contracts/repo-host@1/fake.ts", "target": "/etc/abox/ext/case/x.json"}]`: "contracts/repo-host@1/fake.ts " + never,
	} {
		data := `{"id": "case", "version": "1.0.0", "name": "Case", "description": "A case.", ` + extra + `}`
		// the folder holds every file: the catalog's read still says the tooling is not the tree's
		files := map[string][]byte{ManifestFile: []byte(data), "test/serve": []byte("x\n"), "abox-ext.d.ts": []byte("x\n"),
			"contracts/repo-host@1/fake.ts": []byte("x\n")}
		got := strings.Join(ValidateOutside(FilesReader("/src/case", files), "/src/case", nil).Problems, "\n")
		if !strings.Contains(got, want) || !strings.Contains(got, "Move the code the box runs to another file") {
			t.Errorf("%s: got %q, want %q", extra, got, want)
		}
	}
	if got := missingWords("bin/serve"); got != "is missing" {
		t.Errorf("another missing file: %q", got)
	}
}
