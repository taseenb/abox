package layers

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// No log line on the visible output: a line that starts with three spaces is a detail (a file written, a check, a
// restart), so a production print of one writes to the details (sys.DetailsOf, Env.Details, Env.Logged's Out), which
// -v shows, a failure prints under Details: and a log file keeps. The guard reads the production Go of cli/ (not the
// tests and their helper packages, nor internal/ui/, the terminal's drawing): a print (fmt.Print*, fmt.Fprint*,
// io.WriteString, a Write of []byte(…), os.Stdout's or os.Stderr's WriteString) whose writer is not the details fails
// when one of its strings is a literal (or a sum that starts with one) that starts a line with three spaces. A
// builder's WriteString is not a print. In cli/internal/cmds no literal starts a line with three spaces at all but a
// detail's: a command says a step (flow.Step), a detail or a plain line. An answer's row continued on a line of its
// own (a table's value under its column) is written with its width (`%*s`), not as a log line's literal.

// detailsPrintsPending: file:line of the visible three-space prints in files being converted now. It ends empty.
var detailsPrintsPending = map[string]bool{}

// threeSpaceLine: s starts a line with three spaces.
func threeSpaceLine(s string) bool {
	return strings.HasPrefix(s, "   ") || strings.Contains(s, "\n   ")
}

// leadingLiteral: e's string literal, or the one a sum of strings starts with.
func leadingLiteral(e ast.Expr) (string, bool) {
	for {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				return "", false
			}
			s, err := strconv.Unquote(x.Value)
			return s, err == nil
		case *ast.BinaryExpr:
			if x.Op != token.ADD {
				return "", false
			}
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return "", false
		}
	}
}

// detailsCall: e is sys.DetailsOf(…) or X.Details().
func detailsCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && (sel.Sel.Name == "DetailsOf" || sel.Sel.Name == "Details" && len(call.Args) == 0)
}

// detailsWriters: the names fn's body assigns a details writer to (`log := sys.DetailsOf(q.Out)`).
func detailsWriters(body *ast.BlockStmt) map[string]bool {
	names := map[string]bool{}
	if body == nil {
		return names
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			for i, rhs := range s.Rhs {
				if id, ok := s.Lhs[min(i, len(s.Lhs)-1)].(*ast.Ident); ok && detailsCall(rhs) {
					names[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			for i, v := range s.Values {
				if i < len(s.Names) && detailsCall(v) {
					names[s.Names[i].Name] = true
				}
			}
		}
		return true
	})
	return names
}

// toDetails: w is the details: a details call, Env.Logged()'s Out, a name its function assigns one to, or one named
// details.
func toDetails(w ast.Expr, named map[string]bool) bool {
	switch x := w.(type) {
	case *ast.Ident:
		return named[x.Name] || strings.EqualFold(x.Name, "details")
	case *ast.SelectorExpr:
		if call, ok := x.X.(*ast.CallExpr); ok && x.Sel.Name == "Out" {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Logged" && len(call.Args) == 0 {
				return true
			}
		}
		return strings.EqualFold(x.Sel.Name, "details")
	}
	return detailsCall(w)
}

// testSupport: a package that only tests import (its fixtures are written, not printed).
func testSupport(dir string) bool {
	return dir == "clitest" || dir == "systest" || dir == "contracttest"
}

// stdStream: e is os.Stdout or os.Stderr.
func stdStream(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "os" && (sel.Sel.Name == "Stdout" || sel.Sel.Name == "Stderr")
}

// bytesOf: the text of a conversion []byte(text), nil for anything else.
func bytesOf(e ast.Expr) ast.Expr {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil
	}
	arr, ok := call.Fun.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return nil
	}
	if elt, ok := arr.Elt.(*ast.Ident); ok && elt.Name == "byte" {
		return call.Args[0]
	}
	return nil
}

// printOf: call's writer (nil: standard output) and the arguments that are its text, when call prints.
func printOf(call *ast.CallExpr) (w ast.Expr, texts []ast.Expr, ok bool) {
	sel, isSel := call.Fun.(*ast.SelectorExpr)
	if !isSel {
		return nil, nil, false
	}
	if pkg, isIdent := sel.X.(*ast.Ident); isIdent && pkg.Name == "fmt" {
		switch sel.Sel.Name {
		case "Print", "Printf", "Println":
			return nil, call.Args, true
		case "Fprint", "Fprintf", "Fprintln":
			if len(call.Args) > 0 {
				return call.Args[0], call.Args[1:], true
			}
		}
		return nil, nil, false
	}
	if pkg, isIdent := sel.X.(*ast.Ident); isIdent && pkg.Name == "io" && sel.Sel.Name == "WriteString" && len(call.Args) == 2 {
		return call.Args[0], call.Args[1:], true
	}
	switch {
	case sel.Sel.Name == "Write" && len(call.Args) == 1 && bytesOf(call.Args[0]) != nil:
		return sel.X, []ast.Expr{bytesOf(call.Args[0])}, true
	case sel.Sel.Name == "WriteString" && len(call.Args) == 1 && stdStream(sel.X):
		return sel.X, call.Args, true
	}
	return nil, nil, false
}

// scan is what the guard reads of a file: the lines of its prints of a three-space line on a writer that is not the
// details, and the string literals its prints write to the details.
type scan struct {
	visible []int
	details map[*ast.BasicLit]bool
}

func scanFile(t *testing.T, fset *token.FileSet, path string, src []byte) (*ast.File, scan) {
	t.Helper()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	sc := scan{details: map[*ast.BasicLit]bool{}}
	check := func(body *ast.BlockStmt) {
		named := detailsWriters(body)
		ast.Inspect(body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			w, texts, ok := printOf(call)
			if !ok {
				return true
			}
			if w != nil && toDetails(w, named) {
				for _, a := range texts {
					ast.Inspect(a, func(n ast.Node) bool {
						if lit, ok := n.(*ast.BasicLit); ok {
							sc.details[lit] = true
						}
						return true
					})
				}
				return true
			}
			for _, a := range texts {
				if s, ok := leadingLiteral(a); ok && threeSpaceLine(s) {
					sc.visible = append(sc.visible, fset.Position(call.Pos()).Line)
					break
				}
			}
			return true
		})
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
			check(fn.Body)
		}
	}
	// a function literal outside any declared function (a package variable's) is checked on its own
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok {
			ast.Inspect(g, func(n ast.Node) bool {
				if fl, ok := n.(*ast.FuncLit); ok {
					check(fl.Body)
					return false
				}
				return true
			})
		}
	}
	return f, sc
}

// visiblePrints: the lines of src's prints of a three-space line on a writer that is not the details.
func visiblePrints(t *testing.T, path string, src []byte) []int {
	t.Helper()
	_, sc := scanFile(t, token.NewFileSet(), path, src)
	return sc.visible
}

// literalIndents: the lines of src's string literals that start a line with three spaces, but a detail's text.
func literalIndents(t *testing.T, path string, src []byte) []int {
	t.Helper()
	fset := token.NewFileSet()
	f, sc := scanFile(t, fset, path, src)
	var lines []int
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || sc.details[lit] {
			return true
		}
		if s, err := strconv.Unquote(lit.Value); err == nil && threeSpaceLine(s) {
			lines = append(lines, fset.Position(lit.Pos()).Line)
		}
		return true
	})
	return lines
}

// commandsDir: the commands, where no literal starts a line with three spaces but a detail's.
const commandsDir = "internal/cmds/"

func TestNoLogLineIsPrintedOutsideTheDetails(t *testing.T) {
	root := moduleRoot(t)
	var found []string
	said := map[string]string{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "internal/ui" || d.Name() == "testdata" || testSupport(d.Name()) {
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
			for _, line := range visiblePrints(t, path, src) {
				site := fmt.Sprintf("%s:%d", rel, line)
				found = append(found, site)
				said[site] = "prints a three-space line on the visible output: write it to the details (sys.DetailsOf, Env.Details)"
			}
			if strings.HasPrefix(rel, commandsDir) {
				for _, line := range literalIndents(t, path, src) {
					site := fmt.Sprintf("%s:%d", rel, line)
					if _, ok := said[site]; !ok {
						found = append(found, site)
					}
					said[site] = "holds a literal three-space indent: a command says a step (flow.Step), a detail (Env.Details) or a plain line"
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(found)
	seen := map[string]bool{}
	for _, site := range found {
		seen[site] = true
		if !detailsPrintsPending[site] {
			t.Errorf("%s %s", site, said[site])
		}
	}
	for site := range detailsPrintsPending {
		if !seen[site] {
			t.Errorf("%s is in detailsPrintsPending but prints no three-space line there: take it out of the list", site)
		}
	}
}

// The guard catches a visible three-space print (stdout, a plain writer, a sum that starts with the indent, a later
// line; io.WriteString, a Write of []byte, os.Stdout's and os.Stderr's own writes) and passes one to the details (a
// details call, a name assigned one, a writer named details) and a builder's WriteString. The lines it should catch end
// with "// visible".
func TestTheGuardTellsAVisiblePrintFromADetail(t *testing.T) {
	src := `package x

import (
	"fmt"
	"io"
	"os"
	"strings"

	"example/sys"
)

func visible(w io.Writer, e env, format string) {
	fmt.Printf("   %s\n", "a") // visible
	fmt.Fprintln(w, "   a") // visible
	fmt.Fprintf(os.Stderr, "   "+format+"\n") // visible
	fmt.Fprint(w, "done\n   then this") // visible
	fmt.Fprintf(e.Out, "%s\n", "   an argument") // visible
	io.WriteString(w, "   a\n") // visible
	_, _ = w.Write([]byte("   a\n")) // visible
	os.Stdout.WriteString("   " + format) // visible
	os.Stderr.Write([]byte("a\n   b\n")) // visible
}

func details(w io.Writer, e env, format string, details io.Writer) {
	fmt.Fprintf(sys.DetailsOf(w), "   "+format+"\n")
	fmt.Fprintln(e.Details(), "   a")
	log := sys.DetailsOf(e.Out)
	fmt.Fprintf(log, "   %s\n", "a")
	fmt.Fprintln(details, "   a")
	fmt.Fprintf(e.Logged().Out, "   %s\n", "a")
	fmt.Fprintf(w, "%*s%s\n", 4, "", "a row continued")
	fmt.Fprintln(w, "  two spaces are a table's")
	fmt.Fprintln(w, "a line", "   ") // visible
	io.WriteString(e.Details(), "   a\n")
	_, _ = log.Write([]byte("   a\n"))
	var b strings.Builder
	b.WriteString("   a builder's")
}
`
	var want []int
	for i, line := range strings.Split(src, "\n") {
		if strings.HasSuffix(line, "// visible") {
			want = append(want, i+1)
		}
	}
	got := visiblePrints(t, "x.go", []byte(src))
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("lines %v, want %v", got, want)
	}
}

// In the commands a literal three-space indent is refused wherever it is (a constant, a value built, a help text's
// line), a detail's text aside. The lines it should refuse end with "// refused".
func TestTheGuardRefusesAnIndentInTheCommands(t *testing.T) {
	src := `package x

import (
	"fmt"
	"strings"
)

const help = "a line\n" +
	"   continued" // refused

var row = "   a row" // refused

func f(e env, s string) string {
	fmt.Fprintf(e.Details(), "   %s\n", s)
	log := sys.DetailsOf(e.Out)
	fmt.Fprintln(log, "   "+s)
	built := "   " + s // refused
	_ = strings.HasPrefix(s, "  two spaces")
	return built + ` + "`" + `
   a raw line` + "`" + ` // refused
}
`
	var want []int
	for i, line := range strings.Split(src, "\n") {
		if strings.HasSuffix(line, "// refused") {
			want = append(want, i+1)
		}
	}
	// a raw literal is refused on its first line, where it starts
	want[len(want)-1]--
	if got := literalIndents(t, "x.go", []byte(src)); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("lines %v, want %v", got, want)
	}
}
