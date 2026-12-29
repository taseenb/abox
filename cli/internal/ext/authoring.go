package ext

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/contract"
)

// `abox ext init`'s templates, embedded. Text and paths hold the tokens __ID__, __ENV__ (initEnv), __NAME__ and
// __VERSION__; `all:` keeps _ paths, dot-paths are left out. The base (authoring/init) is a one-file extension:
// extension.json and main.ts exporting ops.hello. Each flag adds a part folder: tree/ (files added, rendered) and
// marks/: a mark named after a manifest key (initKeys) holds its entries, one a line; one in capitals (initMarks) the
// lines for the mark __NAME__ in any template. Parts in order: service, compose, page, sample-skill, then for
// --provides K tests, contract and provides/K (rendering __CONTRACT__ and __SLUG__), readme, and ts (--typecheck,
// --provides). authoring/contracts holds a copy of every registry contract's contract.json (held equal by a test): the
// contracts a client knows (BinaryContracts). A contract with a template, authoring/provides/NAME@MAJOR, also has
// copies of its types.ts, fake.ts and check.ts there, copied into the extension with lib/listen.ts, lib/serve.ts and
// lib/host-error.ts (and the types.ts its types.ts imports: InitTypes). memory@1 and agent-harness@1 have none:
// memory's provider is a oneshot, the harness's a release extension.
//
//go:embed all:authoring
var authoring embed.FS

type AuthoringFile struct {
	Path string
	Data []byte
	Exec bool
}

// InitExample: the developer skill's example (references/example/): every flag but --provides and --page.
var InitExample = Init{Service: true, Compose: true, Skill: true, Typecheck: true}

const SchemaFile = "extension.schema.json"

// PageTestKit: the files --page writes into test/kit/ for the page's test, byte copies of the kit's (authoring/kit,
// written by scripts/dev/kit.mjs): the stub (web/kit/stub.js, stub.d.ts) and the kit's abox.js, which it runs.
var PageTestKit = []string{"abox.js", "stub.d.ts", "stub.js"}

// Init is ext init's variant. Provides is "" or one of InitContracts, and implies Service and Typecheck.
type Init struct {
	Service, Compose, Page, Skill, Typecheck bool
	Provides                                 string
}

const (
	initContracts = "authoring/contracts"
	initProvides  = "authoring/provides"
	// InitListen: the providers' listener, contracts/lib/listen.ts
	InitListen = "contracts/lib/listen.ts"
	// InitServe: the providers' HTTP envelope, contracts/lib/serve.ts (the fake answers with it)
	InitServe = "contracts/lib/serve.ts"
	// InitHostError: the contracts' failure, contracts/lib/host-error.ts (each types.ts re-exports it)
	InitHostError = "contracts/lib/host-error.ts"
	// InitCheck: what the contracts' checks share, contracts/lib/check.ts
	InitCheck = "contracts/lib/check.ts"
)

// InitContracts: the contracts --provides takes (those with a provider's template), sorted.
func InitContracts() []string {
	entries, err := authoring.ReadDir(initProvides)
	if err != nil {
		panic(fmt.Sprintf("ext: the embedded templates under %s: %v", initProvides, err))
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && strings.Contains(e.Name(), "@") { // lib/ is the listener's
			out = append(out, e.Name())
		}
	}
	return out
}

// Check: why ext init cannot write the variant (nil when it can).
func (o Init) Check() error {
	if o.Provides == "" {
		return nil
	}
	switch _, err := contract.ParseName(o.Provides); {
	case err != nil:
		return fmt.Errorf("--provides: %w", err)
	case !slices.Contains(InitContracts(), o.Provides):
		return fmt.Errorf("--provides %s has no template. --provides takes %s", o.Provides, orList(InitContracts()))
	case o.Compose:
		// the provider's state folder is /var/lib/ID (its own account's), where the Compose data folder's owner cannot be
		return fmt.Errorf("--provides %s cannot be used with --compose. A template's provider is a Node service with the state "+
			"folder /var/lib/ID, and a Compose project's data folder cannot be there. Add the Compose project by hand", o.Provides)
	}
	return nil
}

// initKeys: the manifest keys marks/KEY adds entries to, in manifest order; unused keys are left out. tall: one entry a
// line.
var initKeys = []struct {
	key        string
	list, tall bool
}{
	{"options", false, true}, {"capabilities", false, false}, {"services", false, true}, {"provides", false, false},
	{"checks", true, false}, {"data.dirs", true, false}, {"data.owners", false, false},
	{"agents", false, false}, {"web", false, false},
}

// initMarks: the marks marks/NAME fills in any template: each line after the separator, or (join) the lines between, or
// (block) the whole text plus a blank line.
var initMarks = []struct {
	name, each         string
	join, block, blank bool
}{
	{name: "INCLUDE", each: ", ", join: true},   // tsconfig.json: include
	{name: "SCRIPTS", each: ",\n    "},          // package.json: scripts
	{name: "FILES", each: "\n"},                 // README.md: rows of the file table
	{name: "ABOUT", block: true, blank: true},   // README.md: a paragraph before "Check it"
	{name: "CHECK", block: true},                // README.md: "Check it"'s commands before ext validate
	{name: "SECTION", block: true, blank: true}, // README.md: a section before "Add it to a box"
	{name: "SCHEMA", block: true},               // extension.json: "$schema" before the id
	{name: "TYPES", each: ", "},                 // main.ts: the types imported from "abox:ext", after Op
	{name: "IMPORTS", each: "\n"},               // main.ts: the import lines after that one
	{name: "EXPORTS", block: true},              // main.ts: the exports after ops
}

type initPart struct {
	dir string
	r   *strings.Replacer
}

func (o Init) parts(tokens []string) ([]initPart, error) {
	plain := strings.NewReplacer(tokens...)
	var parts []initPart
	for _, p := range []struct {
		on  bool
		dir string
	}{{o.Service || o.Provides != "", "authoring/service"}, {o.Compose, "authoring/compose"},
		{o.Page, "authoring/page"}, {o.Skill, "authoring/sample-skill"}} {
		if p.on {
			parts = append(parts, initPart{p.dir, plain})
		}
	}
	if k := o.Provides; k != "" {
		c, err := initContract(k)
		if err != nil {
			return nil, err
		}
		r := strings.NewReplacer(append(slices.Clone(tokens), "__CONTRACT__", k, "__SLUG__", c.Name.Slug())...)
		parts = append(parts, initPart{"authoring/tests", plain}, initPart{"authoring/contract", r},
			initPart{path.Join(initProvides, k), r}, initPart{"authoring/readme", plain})
	}
	if o.typed() {
		parts = append(parts, initPart{"authoring/ts", plain})
	}
	return parts, nil
}

func (o Init) typed() bool { return o.Typecheck || o.Provides != "" }

// pin: the manifest's "abox" range line, for a variant whose files use what an older box cannot read (the page kit, the
// revisions of repo-host@1 and trigger@1); "" for the others.
func (o Init) pin() string {
	if o.Page || o.Provides == RepoHostContract || o.Provides == "trigger@1" {
		return "  \"abox\": \">=0.44.0\",\n"
	}
	return ""
}

func mark(parts []initPart, name string, block bool) ([]string, error) {
	var out []string
	for _, p := range parts {
		data, err := authoring.ReadFile(p.dir + "/marks/" + name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		text := p.r.Replace(string(data))
		if block {
			out = append(out, text)
		} else {
			out = append(out, strings.Split(strings.TrimSuffix(text, "\n"), "\n")...)
		}
	}
	return out, nil
}

func initTop(parts []initPart) (string, error) {
	var b strings.Builder
	var data []string
	for _, k := range initKeys {
		entries, err := mark(parts, k.key, false)
		if err != nil {
			return "", err
		}
		if len(entries) > 0 {
			value := initValue(entries, k.list, k.tall)
			if sub, ok := strings.CutPrefix(k.key, "data."); ok {
				data = append(data, fmt.Sprintf("%q: %s", sub, value))
			} else {
				fmt.Fprintf(&b, ",\n  %q: %s", k.key, value)
			}
		}
		if k.key == "data.owners" && len(data) > 0 {
			fmt.Fprintf(&b, ",\n  \"data\": %s", initValue(data, false, false))
		}
	}
	return b.String(), nil
}

func initValue(entries []string, list, tall bool) string {
	switch {
	case tall:
		return "{\n    " + strings.Join(entries, ",\n    ") + "\n  }"
	case list:
		return "[" + strings.Join(entries, ", ") + "]"
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}

// Files: the variant's files sorted by path, with the manifest's schema.
func (o Init) Files(id, version string) ([]AuthoringFile, error) {
	if err := o.Check(); err != nil {
		return nil, err
	}
	tokens := []string{"__ID__", id, "__ENV__", initEnv(id), "__NAME__", idWords(id), "__VERSION__", version}
	parts, err := o.parts(tokens)
	if err != nil {
		return nil, err
	}
	top, err := initTop(parts)
	if err != nil {
		return nil, err
	}
	marks := []string{"__TOP__", top, "__ABOX__", o.pin()}
	for _, m := range initMarks {
		lines, err := mark(parts, m.name, m.block)
		if err != nil {
			return nil, err
		}
		var text string
		switch {
		case m.block:
			for _, l := range lines {
				text += l
				if m.blank {
					text += "\n"
				}
			}
		case m.join:
			text = strings.Join(lines, m.each)
		default:
			for _, l := range lines {
				text += m.each + l
			}
		}
		marks = append(marks, "__"+m.name+"__", text)
	}
	files := renderTemplates("authoring/init", strings.NewReplacer(tokens...))
	for _, p := range parts {
		if _, err := fs.Stat(authoring, p.dir+"/tree"); err == nil {
			files = append(files, renderTemplates(p.dir+"/tree", p.r)...)
		}
	}
	fill := strings.NewReplacer(marks...)
	for i := range files {
		files[i].Data = []byte(fill.Replace(string(files[i].Data)))
	}
	files = append(files, AuthoringFile{Path: InitIcon, Data: PlaceholderIcon()}) // a PNG: no token in it
	if k := o.Provides; k != "" {
		copies := map[string]string{InitListen: path.Join("authoring", InitListen), InitServe: path.Join("authoring", InitServe),
			InitHostError: path.Join("authoring", InitHostError), InitCheck: path.Join("authoring", InitCheck)}
		for _, name := range []string{contract.File, "fake.ts", "check.ts"} {
			copies[path.Join("contracts", k, name)] = path.Join(initContracts, k, name)
		}
		for _, rel := range InitTypes(k) {
			copies[rel] = path.Join("authoring", rel)
		}
		for to, from := range copies {
			data, err := authoring.ReadFile(from)
			if err != nil {
				return nil, err
			}
			files = append(files, AuthoringFile{Path: to, Data: data})
		}
	}
	if o.Page {
		for _, name := range PageTestKit {
			data, err := authoring.ReadFile("authoring/kit/" + name)
			if err != nil {
				return nil, err
			}
			files = append(files, AuthoringFile{Path: "test/kit/" + name, Data: data})
		}
	}
	if o.typed() {
		types, err := o.types(id, files)
		if err != nil {
			return nil, err
		}
		files = append(files, AuthoringFile{Path: SchemaFile, Data: Schema(version)}, AuthoringFile{Path: EntryTypesFile, Data: types})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for i := 1; i < len(files); i++ {
		if files[i].Path == files[i-1].Path {
			return nil, fmt.Errorf("ext init: two parts write %s", files[i].Path) // the templates' own fault
		}
	}
	return files, nil
}

// types: EntryTypesFor the variant's own extension.json (`abox ext types --for DIR` of the new folder).
func (o Init) types(id string, files []AuthoringFile) ([]byte, error) {
	i := slices.IndexFunc(files, func(f AuthoringFile) bool { return f.Path == ManifestFile })
	if i < 0 {
		return nil, fmt.Errorf("ext init: the templates write no %s", ManifestFile) // the templates' own fault
	}
	m, err := Parse(files[i].Data, ".")
	if err != nil {
		return nil, fmt.Errorf("ext init: the template's %s: %w", ManifestFile, err)
	}
	if o.Compose {
		delete(m.Services, id) // Compose's program (loading gives it its run), not the entry's
	}
	return EntryTypesFor(m)
}

// typesImport: a types.ts' import of another contract's types.ts ("../NAME@MAJOR/types.ts")
var typesImport = regexp.MustCompile(`from "\.\./([a-z0-9-]+@[0-9]+)/types\.ts"`)

// InitTypes: the types.ts files --provides k copies (contracts/K/types.ts, its handlers' types, and each contract's
// types.ts it imports: repo-host@1's handlers' types are trigger@1's), sorted. The tree ships them: its service imports
// the operation table and HostError when it runs.
func InitTypes(k string) []string {
	seen := map[string]bool{}
	for todo := []string{k}; len(todo) > 0; todo = todo[1:] {
		rel := path.Join("contracts", todo[0], "types.ts")
		if seen[rel] {
			continue
		}
		data, err := authoring.ReadFile(path.Join("authoring", rel))
		if err != nil {
			panic(fmt.Sprintf("ext: the embedded %s: %v", rel, err)) // a template without its types: the templates' fault
		}
		seen[rel] = true
		for _, m := range typesImport.FindAllStringSubmatch(string(data), -1) {
			todo = append(todo, m[1])
		}
	}
	out := make([]string, 0, len(seen))
	for rel := range seen {
		out = append(out, rel)
	}
	sort.Strings(out)
	return out
}

// BinaryContracts: the registry's contracts as this binary holds them (authoring/contracts), each read once.
func BinaryContracts() ContractLookup { return KnownContracts(authoring.ReadFile, initContracts) }

func initContract(k string) (*contract.Contract, error) {
	data, err := authoring.ReadFile(path.Join(initContracts, k, contract.File))
	if err != nil {
		return nil, err
	}
	return contract.Parse(data, path.Join(initContracts, k, contract.File))
}

// InitIcon: the icon ext init writes, abox's placeholder (brand/icons/extension.svg), for the author to replace.
const InitIcon = "icon.png"

// PlaceholderIcon: abox's own extension icon, 256 × 256 pixels (icon.go).
func PlaceholderIcon() []byte {
	data, err := authoring.ReadFile("authoring/" + InitIcon)
	if err != nil {
		panic(fmt.Sprintf("ext: the embedded %s: %v", InitIcon, err)) // the binary's own
	}
	return data
}

func renderTemplates(root string, r *strings.Replacer) []AuthoringFile {
	var out []AuthoringFile
	err := fs.WalkDir(authoring, root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := authoring.ReadFile(name)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(name, root+"/")
		// a script hook is executable; the box's Node runs a .ts or .js one as it is
		out = append(out, AuthoringFile{Path: r.Replace(rel), Data: []byte(r.Replace(string(data))),
			Exec: strings.HasPrefix(rel, "hooks/") && !NodeHook(rel)})
		return nil
	})
	if err != nil {
		panic(fmt.Sprintf("ext: the embedded templates under %s: %v", root, err)) // they are the binary's own
	}
	return out
}

// initEnv: the id in capitals, EXT_ first when it would make a name abox keeps (EXT_GIT_LFS_URL).
func initEnv(id string) string {
	stem := strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
	if envIsReserved(stem+"_PORT") || envIsReserved(stem+"_URL") {
		stem = "EXT_" + stem
	}
	return stem
}

func idWords(id string) string {
	s := strings.ReplaceAll(id, "-", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
