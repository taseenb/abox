// Package layers is the architecture guard: it reads every package under cmd/ and internal/ and fails on an import or
// call the layering forbids.
//
//   - box, render and secret are pure: they import (at most) secret and never call an os function that reads or
//     changes a file, or os/exec;
//   - sys is the only package that touches the machine; every other layer reads and changes files and runs processes
//     through it (sys.FS, sys.Runner);
//   - a cmds/* package never imports another cmds/*: shared code goes to the lower layers or a flow package
//     (adminfiles, repoflow, extflow);
//   - a secret leaves its type only through Reveal (secret and sys only) and Reader, whose result may only become a
//     child's standard input (a textual rule: the reader is never read in this process);
//   - backup (the archive format) reads and writes its own files; clitest, contracttest and golden (test harnesses)
//     may read and write files and no layer may import them, nor systest (the doubles of sys); every package must be
//     classified here (the longest listed folder above a package names its layer).
package layers

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/taseenb/abox/cli"

// layers maps a package directory (from the module root) to its layer; a directory below a listed one shares it.
var layers = map[string]string{
	"cmd/abox":                   "main",
	"cmd/abox-docs":              "docs",
	"cmd/abox-golden":            "golden",
	"internal/commands":          "commands",
	"internal/adminfiles":        "adminfiles",
	"internal/apply":             "apply",
	"internal/ask":               "ask",
	"internal/backup":            "backup",
	"internal/box":               "box",
	"internal/buildinfo":         "buildinfo",
	"internal/cli":               "cli",
	"internal/clitest":           "clitest",
	"internal/cmds":              "cmds",
	"internal/contract":          "contract",
	"internal/creds":             "creds",
	"internal/diag":              "diag",
	"internal/engine":            "engine",
	"internal/ext":               "ext",
	"internal/extflow":           "extflow",
	"internal/extsetup":          "extsetup",
	"internal/extsetup/setupcli": "setupcli",
	"internal/flow":              "flow",
	"internal/golden":            "golden",
	"internal/exttree":           "exttree",
	"internal/hostpkg":           "hostpkg",
	"internal/journal":           "journal",
	"internal/jsonx":             "jsonx",
	"internal/lane":              "lane",
	"internal/layers":            "layers",
	"internal/life":              "life",
	"internal/look":              "look",
	"internal/mask":              "mask",
	"internal/ops":               "ops",
	"internal/opverb":            "opverb",
	"internal/picker":            "picker",
	"internal/proxy":             "proxy",
	"internal/gateway":           "gateway",
	"internal/remote":            "remote",
	"internal/render":            "render",
	"internal/repoflow":          "repoflow",
	"internal/secret":            "secret",
	"internal/session":           "session",
	"internal/sys":               "sys",
	"internal/syncstate":         "syncstate",
	"internal/configsync":        "configsync",
	"internal/skills":            "skills",
	"internal/testhooks":         "testhooks",
	"internal/testkey":           "testkey",
	"internal/ui":                "ui",

	// a test harness below the package it fakes for: the longer folder names its layer
	"internal/contract/contracttest": "contracttest",
	"internal/sys/systest":           "systest",
}

// mayImport: per layer, the layers it may import (buildinfo and testhooks are importable everywhere).
var mayImport = map[string][]string{
	"main":     {"cli", "cmds", "commands", "remote"},
	"commands": {"cli", "cmds", "remote"},
	// docs: the reference generator (go run, never in a release binary)
	"docs": {"cli", "commands", "remote", "ext", "ops", "sys"},
	"cmds": {"cli", "flow", "apply", "box", "sys", "remote", "render", "secret", "diag", "life", "engine", "hostpkg", "adminfiles", "ext", "proxy", "gateway", "ops", "creds", "repoflow", "extflow", "journal", "exttree", "jsonx", "syncstate", "skills", "configsync", "mask", "picker", "ui", "lane", "session", "opverb", "extsetup", "setupcli"},
	"ops":  {"flow", "apply", "ask", "engine", "backup", "box", "sys", "render", "secret", "diag", "ext", "adminfiles", "creds", "repoflow", "extflow", "journal", "mask", "jsonx", "exttree", "syncstate", "skills", "configsync", "session"},
	// opverb: a verb planned and applied through an operation (the extension, project and repository verbs)
	"opverb":     {"cli", "flow", "apply", "ops", "remote", "render", "sys"},
	"ask":        {"apply", "box", "ext", "mask", "skills", "sys"},
	"creds":      {"flow", "apply", "box", "sys", "render", "secret", "engine", "picker"},
	"adminfiles": {"flow", "apply", "box", "sys", "render", "engine"},
	"repoflow":   {"flow", "apply", "box", "sys", "render", "secret", "engine", "ext", "adminfiles", "remote"},
	"extflow":    {"apply", "box", "sys", "render", "engine", "hostpkg", "ext", "exttree"},
	// extsetup: an extension's declared setup walked over a driver, setupcli's: its ops run on a box from here or on it
	"extsetup": {"flow", "render", "ext", "ui"},
	"setupcli": {"cli", "flow", "sys", "render", "ext", "remote", "ui", "extsetup"},
	"exttree":  {"sys", "ext"},
	"apply":    {"box", "sys", "render", "secret", "ext", "skills"},
	"diag":     {"apply", "box", "sys", "render", "ext", "backup", "configsync", "skills", "ui", "look", "lane"},
	"life":     {"apply", "box", "sys", "render", "secret", "ext", "backup", "engine", "hostpkg", "skills"},
	"engine":   {"apply", "backup", "box", "ext", "hostpkg", "secret", "session", "sys"},
	"hostpkg":  {"apply", "box", "sys"},
	"ext":      {"box", "sys", "jsonx", "contract", "mask"},
	"cli":      {"flow", "box", "sys", "render", "ui", "mask"},
	"remote":   {"box", "sys", "secret"},
	"proxy":    {"box", "sys", "secret"},
	"gateway":  {"box", "sys", "secret"},
	// session: the person's harness sessions; `abox session open` runs them
	"session":    {"box", "sys", "secret"},
	"sys":        {"box", "secret"},
	"syncstate":  {"sys"},
	"configsync": {"box", "sys", "syncstate", "skills"},
	"skills":     {"box", "sys", "syncstate"},
	"box":        {"secret", "jsonx"},
	"render":     {},
	"picker":     {"box", "ui"},
	// ui: the terminal kit, themed from look's tokens
	"ui": {"look", "render"},
	// lane: a run as a row of text, for abox status and abox tasks
	"lane":      {"box", "look", "render", "ui"},
	"flow":      {"box", "sys"},
	"look":      {},
	"mask":      {},
	"jsonx":     {},
	"contract":  {"jsonx"},
	"journal":   {"sys", "render"},
	"secret":    {},
	"backup":    {},
	"layers":    {},
	"buildinfo": {},
	"testhooks": {},
	"testkey":   {},
	"clitest":   {"cli", "golden", "sys", "systest"},
	"golden":    {},

	"contracttest": {"contract"},
	"systest":      {"sys", "secret"},
}

var (
	mayExec  = []string{"sys", "remote"}
	mayTouch = []string{"sys", "backup", "clitest", "contracttest", "golden"}
	// mayReveal: a secret leaves its type only in secret and in sys (a 0600 file, a child's environment).
	mayReveal = []string{"secret", "sys", "clitest"}
)

// touching: os functions that read or change a file.
var touching = map[string]bool{
	"Stat": true, "Lstat": true, "ReadFile": true, "ReadDir": true, "Open": true, "Readlink": true,
	"WriteFile": true, "Create": true, "CreateTemp": true, "OpenFile": true, "Remove": true, "RemoveAll": true,
	"Rename": true, "Mkdir": true, "MkdirAll": true, "MkdirTemp": true, "Chmod": true, "Chown": true, "Lchown": true,
	"Chtimes": true, "Symlink": true, "Link": true, "Truncate": true,
}

// walking: path/filepath functions that read the disk (sys.FS.Walk and Resolve are their doors).
var walking = map[string]bool{"WalkDir": true, "Walk": true, "EvalSymlinks": true}

func layerOf(rel string) string {
	best, layer := "", ""
	for dir, l := range layers {
		if (rel == dir || strings.HasPrefix(rel, dir+"/")) && len(dir) > len(best) {
			best, layer = dir, l
		}
	}
	return layer
}

func group(rel string) string {
	rest, ok := strings.CutPrefix(rel, "internal/cmds/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// imported: the allowed (layer, layer) imports seen, so an allowance no code uses is reported.
var imported = map[[2]string]bool{}

func check(rel, name string, src []byte) []string {
	layer := layerOf(rel)
	if layer == "" {
		return []string{fmt.Sprintf("%s: the package %s is not classified in layers_test.go", name, rel)}
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return []string{fmt.Sprintf("%s: does not parse: %v", name, err)}
	}
	var bad []string
	report := func(pos token.Pos, format string, args ...any) {
		bad = append(bad, fmt.Sprintf("%s: %s", fset.Position(pos), fmt.Sprintf(format, args...)))
	}
	var osNames, filepathNames []string
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			report(spec.Pos(), "unreadable import %s", spec.Path.Value)
			continue
		}
		switch {
		case p == "os":
			local := "os"
			if spec.Name != nil {
				local = spec.Name.Name
			}
			osNames = append(osNames, local)
		case p == "path/filepath":
			local := "filepath"
			if spec.Name != nil {
				local = spec.Name.Name
			}
			filepathNames = append(filepathNames, local)
		case p == "os/exec":
			if !slices.Contains(mayExec, layer) {
				report(spec.Pos(), "the %s layer must not import os/exec (run tools through sys.Runner)", layer)
			}
		case strings.HasPrefix(p, module+"/"):
			target := strings.TrimPrefix(p, module+"/")
			tl := layerOf(target)
			switch {
			case tl == "":
				report(spec.Pos(), "imports %s, which is not classified in layers_test.go", target)
			case tl == "buildinfo", tl == "testhooks":
			case tl == layer:
				if layer == "cmds" && group(rel) != group(target) {
					report(spec.Pos(), "command group %s must not import command group %s (share through box, sys or render)", group(rel), group(target))
				}
			case !slices.Contains(mayImport[layer], tl):
				report(spec.Pos(), "the %s layer must not import the %s layer (%s)", layer, tl, target)
			default:
				imported[[2]string{layer, tl}] = true
			}
		}
	}
	checkOS := !slices.Contains(mayTouch, layer) && len(osNames)+len(filepathNames) > 0
	checkReveal := !slices.Contains(mayReveal, layer)
	if checkOS || checkReveal {
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if checkReveal && sel.Sel.Name == "Reveal" {
				report(sel.Pos(), "the %s layer must not call Reveal (a secret leaves its type only in secret and sys)", layer)
			}
			if id, isIdent := sel.X.(*ast.Ident); checkOS && isIdent && slices.Contains(osNames, id.Name) && touching[sel.Sel.Name] {
				report(sel.Pos(), "the %s layer must not call os.%s (read and change files through sys.FS)", layer, sel.Sel.Name)
			}
			if id, isIdent := sel.X.(*ast.Ident); checkOS && isIdent && slices.Contains(filepathNames, id.Name) && walking[sel.Sel.Name] {
				report(sel.Pos(), "the %s layer must not call filepath.%s (walk and resolve through sys.FS: Walk, Resolve)", layer, sel.Sel.Name)
			}
			return true
		})
	}
	if checkReveal {
		checkReaders(file, func(pos token.Pos) {
			report(pos, "the %s layer may use a secret's Reader only as a child's standard input (a Stdin field, or a stdin variable, through io.MultiReader at most)", layer)
		})
	}
	sort.Strings(bad)
	return bad
}

// checkReaders reports every X.Reader() call whose value goes anywhere but a child's standard input.
func checkReaders(file *ast.File, report func(token.Pos)) {
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 0 {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Reader" && !feedsStdin(call, stack) {
				report(call.Pos())
			}
		}
		stack = append(stack, n)
		return true
	})
}

func feedsStdin(expr ast.Expr, stack []ast.Node) bool {
	isStdin := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name == "stdin" || x.Name == "Stdin"
		case *ast.SelectorExpr:
			return x.Sel.Name == "Stdin"
		}
		return false
	}
	for i := len(stack) - 1; i >= 0; i-- {
		switch p := stack[i].(type) {
		case *ast.CallExpr:
			if sel, ok := p.Fun.(*ast.SelectorExpr); ok {
				if x, isIdent := sel.X.(*ast.Ident); isIdent && x.Name == "io" && sel.Sel.Name == "MultiReader" {
					expr = p
					continue
				}
			}
			return false
		case *ast.KeyValueExpr:
			return p.Value == expr && isStdin(p.Key)
		case *ast.AssignStmt:
			for j, rhs := range p.Rhs {
				if rhs == expr && j < len(p.Lhs) {
					return isStdin(p.Lhs[j])
				}
			}
			return false
		case *ast.ValueSpec:
			for j, v := range p.Values {
				if v == expr && j < len(p.Names) {
					return isStdin(p.Names[j])
				}
			}
			return false
		case *ast.ParenExpr:
			expr = p
			continue
		default:
			return false
		}
	}
	return false
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's directory")
		}
		dir = parent
	}
}

func TestRepositoryObeysTheLayers(t *testing.T) {
	root := moduleRoot(t)
	checked := 0
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			checked++
			for _, msg := range check(filepath.ToSlash(rel), path, src) {
				t.Error(msg)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("no source files were checked: the guard is not looking where the code is")
	}
	for layer, allowed := range mayImport {
		for _, tl := range allowed {
			if !imported[[2]string{layer, tl}] {
				t.Errorf("mayImport lets the %s layer import the %s layer, which it no longer does: narrow it", layer, tl)
			}
		}
	}
}

func TestRulesCatchViolations(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		src  string
		want string
	}{
		{"box imports sys", "internal/box", `package box; import _ "github.com/taseenb/abox/cli/internal/sys"`, "must not import the sys layer"},
		{"box imports secret", "internal/box", `package box; import _ "github.com/taseenb/abox/cli/internal/secret"`, ""},
		{"box writes a file", "internal/box", `package box; import "os"; func f() { _ = os.WriteFile("x", nil, 0o600) }`, "must not call os.WriteFile"},
		{"box writes through an alias", "internal/box", `package box; import o "os"; func f() { _ = o.Remove("x") }`, "must not call os.Remove"},
		{"box reads a file", "internal/box", `package box; import "os"; func f() { _, _ = os.ReadFile("x") }`, "must not call os.ReadFile"},
		{"the lifecycle stats a file", "internal/life", `package life; import "os"; func f() { _, _ = os.Lstat("x") }`, "must not call os.Lstat"},
		{"the engine lists a folder", "internal/engine", `package engine; import "os"; func f() { _, _ = os.ReadDir("x") }`, "must not call os.ReadDir"},
		{"the lifecycle walks a tree", "internal/life", `package life; import "path/filepath"; func f() { _ = filepath.WalkDir("x", nil) }`, "must not call filepath.WalkDir"},
		{"a command resolves a link", "internal/cmds/web", `package web; import fp "path/filepath"; func f() { _, _ = fp.EvalSymlinks("x") }`, "must not call filepath.EvalSymlinks"},
		{"the lifecycle joins a path", "internal/life", `package life; import "path/filepath"; var _ = filepath.Join("a", "b")`, ""},
		{"the archive format walks its tree", "internal/backup", `package backup; import "path/filepath"; func f() { _ = filepath.WalkDir("x", nil) }`, ""},
		{"the lifecycle asks who it runs as", "internal/life", `package life; import "os"; var _ = os.Geteuid()`, ""},
		{"the archive format reads its files", "internal/backup", `package backup; import "os"; func f() { _, _ = os.Open("x") }`, ""},
		{"box runs a tool", "internal/box", `package box; import "os/exec"; var _ = exec.Command`, "must not import os/exec"},
		{"render imports box", "internal/render", `package render; import _ "github.com/taseenb/abox/cli/internal/box"`, "must not import the box layer"},
		{"sys imports a command group", "internal/sys", `package sys; import _ "github.com/taseenb/abox/cli/internal/cmds/web"`, "must not import the cmds layer"},
		{"sys runs tools and writes files", "internal/sys", `package sys; import ("os"; "os/exec"); var _ = exec.Command; func f() { _ = os.Mkdir("x", 0o700) }`, ""},
		{"a command imports the sys doubles", "internal/cmds/web", `package web; import _ "github.com/taseenb/abox/cli/internal/sys/systest"`, "must not import the systest layer"},
		{"cmds runs a tool", "internal/cmds/web", `package web; import "os/exec"; var _ = exec.Command`, "must not import os/exec"},
		{"cmds uses sys and box and cli", "internal/cmds/web", `package web; import ("github.com/taseenb/abox/cli/internal/box"; "github.com/taseenb/abox/cli/internal/cli"; "github.com/taseenb/abox/cli/internal/sys"); var _ = box.X; var _ = cli.X; var _ = sys.X`, ""},
		{"a command group imports another", "internal/cmds/web", `package web; import _ "github.com/taseenb/abox/cli/internal/cmds/status"`, "must not import command group status"},
		{"cmds may read the version", "internal/cmds/web", `package web; import _ "github.com/taseenb/abox/cli/internal/buildinfo"`, ""},
		{"remote runs ssh", "internal/remote", `package remote; import "os/exec"; var _ = exec.Command`, ""},
		{"remote writes a file itself", "internal/remote", `package remote; import "os"; func f() { _ = os.WriteFile("x", nil, 0o600) }`, "must not call os.WriteFile"},
		{"an unclassified package", "internal/mystery", `package mystery`, "not classified"},
		{"an import of an unclassified package", "internal/cli", `package cli; import _ "github.com/taseenb/abox/cli/internal/mystery"`, "not classified"},
		{"production code imports the test harness", "internal/cmds/web", `package web; import _ "github.com/taseenb/abox/cli/internal/clitest"`, "must not import the clitest layer"},
		{"the harness writes golden files", "internal/clitest", `package clitest; import "os"; func f() { _ = os.WriteFile("x", nil, 0o600) }`, ""},
		{"production code imports the fake provider", "internal/ext", `package ext; import _ "github.com/taseenb/abox/cli/internal/contract/contracttest"`, "must not import the contracttest layer"},
		{"the fake provider makes its sockets' folder", "internal/contract/contracttest", `package contracttest; import "os"; func f() { _, _ = os.MkdirTemp("", "x") }`, ""},
		{"contracts are pure", "internal/contract", `package contract; import "os"; func f() { _, _ = os.MkdirTemp("", "x") }`, "must not call os.MkdirTemp"},
		{"a command calls Reveal", "internal/cmds/web", `package web; func f(s interface{ Reveal() []byte }) { _ = s.Reveal() }`, "must not call Reveal"},
		{"cli calls Reveal", "internal/cli", `package cli; func f(s interface{ Reveal() []byte }) { _ = s.Reveal() }`, "must not call Reveal"},
		{"sys reveals a secret", "internal/sys", `package sys; func f(s interface{ Reveal() []byte }) { _ = s.Reveal() }`, ""},
		{"a command reads a secret's reader", "internal/cmds/web", `package web; import "io"; func f(s interface{ Reader() io.Reader }) { _, _ = io.ReadAll(s.Reader()) }`, "Reader only as a child's standard input"},
		{"a command keeps a secret's reader", "internal/cmds/web", `package web; import "io"; func f(s interface{ Reader() io.Reader }) io.Reader { r := s.Reader(); return r }`, "Reader only as a child's standard input"},
		{"a command returns a secret's reader", "internal/cmds/web", `package web; import "io"; func f(s interface{ Reader() io.Reader }) io.Reader { return s.Reader() }`, "Reader only as a child's standard input"},
		{"a command feeds a child", "internal/cmds/web", `package web; import ("io"; "github.com/taseenb/abox/cli/internal/sys"); func f(s interface{ Reader() io.Reader }) sys.Cmd { return sys.Cmd{Name: "x", Stdin: s.Reader()} }`, ""},
		{"a command feeds a child a line", "internal/cmds/web", `package web; import ("io"; "strings"); func f(s interface{ Reader() io.Reader }) { var stdin io.Reader; stdin = io.MultiReader(s.Reader(), strings.NewReader("\n")); _ = stdin }`, ""},
		{"a command sets a child's stdin", "internal/cmds/web", `package web; import ("io"; "github.com/taseenb/abox/cli/internal/sys"); func f(s interface{ Reader() io.Reader }, c *sys.Cmd) { c.Stdin = s.Reader() }`, ""},
		{"sys reads a secret's reader", "internal/sys", `package sys; import "io"; func f(s interface{ Reader() io.Reader }) { _, _ = io.ReadAll(s.Reader()) }`, ""},
		{"secret reveals itself", "internal/secret", `package secret; func f(s interface{ Reveal() []byte }) { _ = s.Reveal() }`, ""},
		{"hostpkg installs through apply, box and sys", "internal/hostpkg", `package hostpkg; import ("github.com/taseenb/abox/cli/internal/apply"; "github.com/taseenb/abox/cli/internal/box"; "github.com/taseenb/abox/cli/internal/sys"); var _ = apply.X; var _ = box.X; var _ = sys.X`, ""},
		{"hostpkg imports the lifecycle", "internal/hostpkg", `package hostpkg; import _ "github.com/taseenb/abox/cli/internal/life"`, "must not import the life layer"},
		{"the lifecycle installs host packages", "internal/life", `package life; import _ "github.com/taseenb/abox/cli/internal/hostpkg"`, ""},
		{"the engine imports the lifecycle", "internal/engine", `package engine; import _ "github.com/taseenb/abox/cli/internal/life"`, "must not import the life layer"},
		{"the lifecycle runs the engine", "internal/life", `package life; import _ "github.com/taseenb/abox/cli/internal/engine"`, ""},
		{"creds imports the lifecycle", "internal/creds", `package creds; import _ "github.com/taseenb/abox/cli/internal/life"`, "must not import the life layer"},
		{"an operation imports the lifecycle", "internal/ops", `package ops; import _ "github.com/taseenb/abox/cli/internal/life"`, "must not import the life layer"},
		{"hostpkg imports the engine", "internal/hostpkg", `package hostpkg; import _ "github.com/taseenb/abox/cli/internal/engine"`, "must not import the engine layer"},
		{"a flow's words import the framework", "internal/flow", `package flow; import _ "github.com/taseenb/abox/cli/internal/cli"`, "must not import the cli layer"},
		{"the framework speaks a flow's words", "internal/cli", `package cli; import _ "github.com/taseenb/abox/cli/internal/flow"`, ""},
		{"a flow's words name the machine", "internal/flow", `package flow; import _ "github.com/taseenb/abox/cli/internal/sys"`, ""},
		{"main imports the lifecycle", "cmd/abox", `package main; import _ "github.com/taseenb/abox/cli/internal/life"`, "must not import the life layer"},
		{"the engine renders", "internal/engine", `package engine; import _ "github.com/taseenb/abox/cli/internal/render"`, "must not import the render layer"},
		{"main wires everything", "cmd/abox", `package main; import ("github.com/taseenb/abox/cli/internal/cmds/web"; "github.com/taseenb/abox/cli/internal/cli")`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := check(c.rel, "x.go", []byte(c.src))
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("expected no violation, got %v", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], c.want) {
				t.Fatalf("expected one violation containing %q, got %v", c.want, got)
			}
		})
	}
}
