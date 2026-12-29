package ext

import (
	"path"
	"strings"
)

// ToolingTestDir: the author's tests' folder at the tree's root, left out of the shipped tree with its files.
const ToolingTestDir = "test"

// toolingFiles: the files `abox ext init` writes at the tree's root for the author's editor and type checker only.
// package.json and README.md are not among them: a Node service may need package.json's "type", and a README is
// for the reviewer.
var toolingFiles = map[string]bool{SchemaFile: true, EntryTypesFile: true, "tsconfig.json": true}

// AuthorTooling reports whether name (a tree path, / separated, relative to the tree's root) is the author's tooling,
// which never ships to the box: extension.schema.json, abox-ext.d.ts, tsconfig.json and test/ at the root, and a
// contract's fake.ts and check.ts (contracts/NAME@MAJOR/). It is the one rule: every way a tree comes in (a folder,
// a git ref, a zip, a client's tar) and ext validate --show leave these files out, so they count in no digest.
func AuthorTooling(name string) bool {
	if toolingFiles[name] || strings.HasPrefix(name, ToolingTestDir+"/") {
		return true
	}
	dir, file := path.Split(name)
	parent, contract := path.Split(strings.TrimSuffix(dir, "/"))
	return parent == "contracts/" && contract != "" && (file == "fake.ts" || file == "check.ts")
}

// missingWords: why a file the manifest names is not in the tree: the author's tooling never ships, any other file
// is missing.
func missingWords(rel string) string {
	if AuthorTooling(rel) {
		return "is the author's tooling, which never ships to the box (" + toolingList + "). Move the code the box runs to another file"
	}
	return "is missing"
}

const toolingList = "extension.schema.json, abox-ext.d.ts, tsconfig.json, test/, contracts/*/fake.ts and check.ts"
