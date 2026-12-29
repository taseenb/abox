package ext

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// The import walk: a tree an author can copy imports nothing outside its folder. Each shipped script (.ts, .mts, .cts,
// .js, .mjs, .cjs; the author's tooling never ships, so it is not read) is read for its static imports:
//
//	import ... from "X"   import "X"   export ... from "X"   import("X")   require("X")
//
// (import() and require() only with a string literal: a computed one, as a pinned package loaded by its absolute
// path, is the author's to get right). A specifier is
//
//   - relative (./ or ../): it must stay inside the tree;
//   - absolute (/opt/abox/ID/...): a package the extension pins in packages.npm, allowed;
//   - node:NAME: Node's own, allowed;
//   - abox:ext: the entry's types, allowed only type-only (import type ... or export type ... from "abox:ext");
//   - anything else is a bare package, which nothing on a box resolves for an extension: a problem.
//
// The scanner is a small lexer, not a parser: it skips comments, strings, template literals (reading the code in
// their ${...}) and regular expressions (told from a division by the token before them), and matches the forms above
// on the tokens that remain. It is good enough for real code (TestTheOfficialExtensionsPassTheImportWalk reads every
// official tree); a rare construct it misreads (a / it takes for a division) can hide an import on that line or show
// a false one, which the author sees with its file and line.

// scriptExts: the files the walk reads.
var scriptExts = []string{".ts", ".mts", ".cts", ".js", ".mjs", ".cjs"}

// importScript: whether a shipped file name (/ separated, from the tree's root) is read by the walk.
func importScript(name string) bool {
	for _, ext := range scriptExts {
		if strings.HasSuffix(name, ext) {
			return !AuthorTooling(name)
		}
	}
	return false
}

// importSpec: one import a script makes.
type importSpec struct {
	spec     string
	line     int
	typeOnly bool
}

// importProblems: the problems of the imports of file (its tree path) holding src, each naming the file and the line.
func importProblems(file, src string) []string {
	var out []string
	for _, im := range scanImports(src) {
		if why := importRefused(file, im); why != "" {
			out = append(out, fmt.Sprintf("%s:%d: imports %q, %s", file, im.line, im.spec, why))
		}
	}
	return out
}

// importRefused: why im, made by file, is refused; "" when it is allowed.
func importRefused(file string, im importSpec) string {
	s := im.spec
	switch {
	case s == "." || s == ".." || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../"):
		if to := path.Join(path.Dir(file), s); to == ".." || strings.HasPrefix(to, "../") {
			return "which leaves the extension's folder. Copy what it needs into the folder (a contract's kit goes " +
				"in contracts/NAME@MAJOR/), so the tree works wherever it is copied"
		}
	case strings.HasPrefix(s, "/"), strings.HasPrefix(s, "node:"):
	case s == "abox:ext" && im.typeOnly:
	case s == "abox:ext":
		return "which has types only and nothing to load. Write import type ... from \"abox:ext\""
	default:
		return "a package nothing on the box resolves for an extension. Pin it in packages.npm and load it by its " +
			"absolute path (/opt/abox/ID/...), or copy it into the extension's folder"
	}
	return ""
}

// token: a word, a punctuation character, a string literal (str: text is its value), or another value literal (a
// template or a regular expression: value, never a specifier).
type token struct {
	text       string
	str, value bool
	line       int
}

// scanImports: the imports of src, in order.
func scanImports(src string) []importSpec {
	toks := lexScript(src)
	at := func(i int) token {
		if i < 0 || i >= len(toks) {
			return token{}
		}
		return toks[i]
	}
	word := func(i int, w string) bool { t := at(i); return !t.str && !t.value && t.text == w }
	var out []importSpec
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.str || t.value || word(i-1, ".") {
			continue
		}
		switch t.text {
		case "require":
			if word(i+1, "(") && at(i+2).str && word(i+3, ")") {
				out = append(out, importSpec{spec: at(i + 2).text, line: at(i + 2).line})
			}
		case "import":
			switch {
			case word(i+1, "("):
				// typeof import("X"): a type, read by the type checker only
				if at(i+2).str && !word(i-1, "typeof") {
					out = append(out, importSpec{spec: at(i + 2).text, line: at(i + 2).line})
				}
			case at(i + 1).str:
				out = append(out, importSpec{spec: at(i + 1).text, line: at(i + 1).line})
			case word(i+1, "."):
			default:
				// import type X from, import type { X } from (not import type from "X", a default named type)
				typeOnly := word(i+1, "type") && !word(i+2, "from") && !word(i+2, ",")
				if j, ok := fromSpec(toks, i+1); ok {
					out = append(out, importSpec{spec: toks[j].text, line: toks[j].line, typeOnly: typeOnly})
				}
			}
		case "export":
			typeOnly := word(i+1, "type")
			k := i + 1
			if typeOnly {
				k++
			}
			if word(k, "*") || word(k, "{") {
				if j, ok := fromSpec(toks, k); ok {
					out = append(out, importSpec{spec: toks[j].text, line: toks[j].line, typeOnly: typeOnly})
				}
			}
		}
	}
	return out
}

// fromSpec: the index of the string after the next "from" of the declaration starting at i, which ends at a ";", an
// "=", a string not after from, or another import or export.
func fromSpec(toks []token, i int) (int, bool) {
	for j := i; j < len(toks); j++ {
		t := toks[j]
		if t.str || t.value {
			return 0, false
		}
		switch t.text {
		case "from":
			if j+1 < len(toks) && toks[j+1].str {
				return j + 1, true
			}
		case ";", "=", "import", "export":
			return 0, false
		}
	}
	return 0, false
}

// regexBefore: the words after which a / starts a regular expression, not a division.
var regexBefore = map[string]bool{"return": true, "typeof": true, "instanceof": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true,
	"await": true}

// lexer: src read from pos, line the current line.
type lexer struct {
	src  string
	pos  int
	line int
	toks []token
}

func lexScript(src string) []token {
	l := &lexer{src: src, line: 1}
	l.code(false)
	return l.toks
}

func (l *lexer) emit(t token) { l.toks = append(l.toks, t) }

// regexAllowed: whether a / here starts a regular expression: after an operator or at the start, not after a value.
func (l *lexer) regexAllowed() bool {
	if len(l.toks) == 0 {
		return true
	}
	t := l.toks[len(l.toks)-1]
	if t.str || t.value {
		return false
	}
	c := t.text[0]
	if c == ')' || c == ']' || c == '}' || isWordByte(c) {
		return regexBefore[t.text]
	}
	return true
}

// code: tokens until the end, or (inTemplate) until the } closing a template literal's ${.
func (l *lexer) code(inTemplate bool) {
	depth := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r':
			l.pos++
		case strings.HasPrefix(l.src[l.pos:], "//"):
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
		case strings.HasPrefix(l.src[l.pos:], "/*"):
			end := strings.Index(l.src[l.pos+2:], "*/")
			if end < 0 {
				end = len(l.src) - l.pos - 2
			}
			l.line += strings.Count(l.src[l.pos:l.pos+2+end], "\n")
			l.pos += end + 4
		case c == '"' || c == '\'':
			l.quoted(c)
		case c == '`':
			l.template()
		case c == '/' && l.regexAllowed():
			l.regex()
		case isWordByte(c):
			start := l.pos
			for l.pos < len(l.src) && isWordByte(l.src[l.pos]) {
				l.pos++
			}
			l.emit(token{text: l.src[start:l.pos], line: l.line})
		default:
			if c == '{' {
				depth++
			} else if c == '}' {
				if inTemplate && depth == 0 {
					l.pos++
					return
				}
				depth--
			}
			l.emit(token{text: string(c), line: l.line})
			l.pos++
		}
	}
}

// quoted: a '...' or "..." string, its value emitted (escapes kept as written: a specifier has none).
func (l *lexer) quoted(q byte) {
	line := l.line
	l.pos++
	start := l.pos
	for l.pos < len(l.src) && l.src[l.pos] != q && l.src[l.pos] != '\n' {
		if l.src[l.pos] == '\\' {
			l.pos++
		}
		l.pos++
	}
	l.emit(token{text: l.src[start:min(l.pos, len(l.src))], str: true, line: line})
	if l.pos < len(l.src) && l.src[l.pos] == q {
		l.pos++
	}
}

// template: a `...` literal, the code in each ${...} read as code; emitted as one string token (not a specifier).
func (l *lexer) template() {
	line := l.line
	l.pos++
	for l.pos < len(l.src) && l.src[l.pos] != '`' {
		switch {
		case l.src[l.pos] == '\\':
			l.pos += 2
		case strings.HasPrefix(l.src[l.pos:], "${"):
			l.pos += 2
			l.code(true)
		default:
			if l.src[l.pos] == '\n' {
				l.line++
			}
			l.pos++
		}
	}
	l.pos++
	l.emit(token{text: "`", value: true, line: line})
}

// regex: a /.../flags literal (a / in a [...] class does not end it), skipped; it ends at the line's end at the latest.
func (l *lexer) regex() {
	l.pos++
	class := false
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		c := l.src[l.pos]
		l.pos++
		switch {
		case c == '\\':
			l.pos++
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			for l.pos < len(l.src) && isWordByte(l.src[l.pos]) {
				l.pos++
			}
			l.emit(token{text: "/re/", value: true, line: l.line})
			return
		}
	}
	l.emit(token{text: "/re/", value: true, line: l.line})
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// checkImports: the walk's problems over m's shipped scripts (the author's tooling left out), each naming its file
// and line. A tree it cannot read is reviewTree's problem.
func (m *Manifest) checkImports(r Reader) []string {
	entries, err := r.ReadTree(m.Dir, digestLimits)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := filepath.ToSlash(e.Name)
		if !e.Mode.IsRegular() || !importScript(name) || !IsText(e.Data) {
			continue
		}
		for _, p := range importProblems(name, string(e.Data)) {
			out = append(out, fmt.Sprintf("extension %s: %s", m.ID, p))
		}
		for _, p := range m.mcpImportProblems(name, string(e.Data)) {
			out = append(out, fmt.Sprintf("extension %s: %s", m.ID, p))
		}
	}
	return out
}

// mcpImportProblems: an agents' MCP server is placed alone, its Run's folder (SourceDir) copied to ~/.ID/mcp/NAME, or
// its Run file alone at the tree's root; a relative import that stays in the tree but leaves that folder passes the
// walk above, then cannot load on the box.
func (m *Manifest) mcpImportProblems(file, src string) []string {
	if m.Agents == nil {
		return nil
	}
	var out []string
	for _, name := range sortedKeys(m.Agents.MCPServers) {
		s := m.Agents.MCPServers[name]
		dir := s.SourceDir()
		if dir == "" && file != s.Run || dir != "" && !strings.HasPrefix(file, dir+"/") {
			continue
		}
		for _, im := range scanImports(src) {
			if !strings.HasPrefix(im.spec, "./") && !strings.HasPrefix(im.spec, "../") && im.spec != "." && im.spec != ".." {
				continue
			}
			to := path.Join(path.Dir(file), im.spec)
			if to == ".." || strings.HasPrefix(to, "../") {
				continue // the walk above says it leaves the extension's folder
			}
			switch {
			case dir == "":
				out = append(out, fmt.Sprintf("%s:%d: imports %q, but the MCP server %s is its file alone on the box (its "+
					"run is at the tree's root). Put the server and what it imports in a folder of their own", file, im.line, im.spec, name))
			case to != dir && !strings.HasPrefix(to, dir+"/"):
				out = append(out, fmt.Sprintf("%s:%d: imports %q, which leaves %s/, the only folder placed for the MCP server %s. "+
					"Copy what it needs into %s/", file, im.line, im.spec, dir, name, dir))
			}
		}
	}
	return out
}
