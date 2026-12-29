package cli

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// helpWidth: no help line is wider (but a single word longer than a line).
const helpWidth = 100

// helpIndent: a table row's and an example's indent.
const helpIndent = "  "

// leftMax: a table's left column is at most this wide; a wider cell takes a line of its own, its text on the next.
const leftMax = 32

const (
	usageTop  = "usage: abox [-b BOX] <command> [options]"
	factsLine = "-v (--verbose) shows more detail. --json prints JSON. Exit codes: 0 done, 1 failed, 2 wrong usage."
)

// verboseRow: -v in a command's options (a forwarded verb's words go to the box untouched: it comes before them).
func verboseRow(c *Command) (string, string) {
	if c.RawArgs {
		return "-v, --verbose", "print more detail. Put it before the command's words"
	}
	return "-v, --verbose", "print more detail (files, checks, restarts)"
}

// shownArgs: Args without its option groups ([--x …] and [options]): help lists the options apart.
func shownArgs(args string) string {
	var kept []string
	for _, word := range argWords(args) {
		bare := strings.TrimSuffix(word, "...")
		if bare == "[options]" || strings.HasPrefix(bare, "[-") && strings.HasSuffix(bare, "]") {
			continue
		}
		kept = append(kept, word)
	}
	return strings.Join(kept, " ")
}

// argWords: args split at the spaces outside brackets.
func argWords(args string) []string {
	var words []string
	depth, start := 0, -1
	for i, r := range args {
		switch r {
		case '[':
			depth++
		case ']':
			depth = max(depth-1, 0)
		case ' ':
			if depth == 0 {
				if start >= 0 {
					words = append(words, args[start:i])
				}
				start = -1
				continue
			}
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		words = append(words, args[start:])
	}
	return words
}

// Synopsis is the command's name and its arguments as help shows them (no option groups).
func (c *Command) Synopsis() string {
	if a := shownArgs(c.Args); a != "" {
		return c.Name() + " " + a
	}
	return c.Name()
}

// LongText is the command's Long as help prints it, wrapped at its width.
func (c *Command) LongText() string {
	if c.Long == "" {
		return ""
	}
	return strings.Join(longLines(c.Long, helpWidth), "\n")
}

func usageLine(c *Command) string {
	line := "abox " + c.Name() + " [options]"
	if a := shownArgs(c.Args); a != "" {
		line += " " + a
	}
	return line
}

// section is a heading of the root help with the registry's visible words under it.
type section struct {
	name          string
	words, common []string
}

// sections: the layout's headings with this registry's visible top-level words, then "Other" with any it places
// nowhere (HelpGaps names them).
func (r *Registry) sections() []section {
	var visible []string
	for _, c := range append(slices.Clone(r.cmds), r.SessionVerbs()...) {
		if !c.Hidden && !slices.Contains(visible, c.Path[0]) {
			visible = append(visible, c.Path[0])
		}
	}
	placed := map[string]bool{}
	var out []section
	for _, h := range r.help.Headings {
		s := section{name: h.Name}
		for _, w := range h.Words {
			if slices.Contains(visible, w) && !placed[w] {
				placed[w] = true
				s.words = append(s.words, w)
				if slices.Contains(h.Common, w) {
					s.common = append(s.common, w)
				}
			}
		}
		out = append(out, s)
	}
	other := section{name: "Other"}
	for _, w := range visible {
		if !placed[w] {
			other.words = append(other.words, w)
			other.common = append(other.common, w)
		}
	}
	return append(out, other)
}

// visibleKids: the visible commands under words, in help's order.
func (r *Registry) visibleKids(words []string) []*Command {
	var kids []*Command
	for _, c := range r.children(words) {
		if !c.Hidden {
			kids = append(kids, c)
		}
	}
	return kids
}

// topRow: a top-level word's row on the root page: a group as `WORD …` with its summary, else the command.
func (r *Registry) topRow(word string) (string, string) {
	cmd := r.index[word]
	if cmd == nil {
		cmd = r.sessionVerb(word)
	}
	if len(r.visibleKids([]string{word})) > 0 {
		summary := r.help.Groups[word].Summary
		if summary == "" && cmd != nil {
			summary = cmd.Summary
		}
		return word + " …", summary
	}
	if cmd == nil {
		return word, ""
	}
	return cmd.Synopsis(), cmd.Summary
}

func writeTopHelp(out io.Writer, reg *Registry) {
	w := &bytes.Buffer{}
	defer func() { _, _ = out.Write(w.Bytes()) }()
	fmt.Fprintf(w, "%s\n\n", usageTop)
	var t helpTable
	for _, s := range reg.sections() {
		if len(s.common) == 0 {
			continue
		}
		t.line(s.name)
		for _, word := range s.common {
			t.row(reg.topRow(word))
		}
	}
	t.write(w, true)
	fmt.Fprintf(w, "\nabox help all lists every command. abox COMMAND -h shows the help for one command.\n%s\n", factsLine)
}

// writeAllHelp: every visible command, under the root page's headings.
func writeAllHelp(out io.Writer, reg *Registry) {
	w := &bytes.Buffer{}
	defer func() { _, _ = out.Write(w.Bytes()) }()
	fmt.Fprintf(w, "%s\n", usageTop)
	var t helpTable
	for _, s := range reg.sections() {
		if len(s.words) == 0 {
			continue
		}
		t.line("")
		t.line(s.name)
		for _, word := range s.words {
			for _, c := range append(slices.Clone(reg.cmds), reg.SessionVerbs()...) {
				if !c.Hidden && c.Path[0] == word {
					t.row(c.Synopsis(), c.Summary)
				}
			}
		}
	}
	t.write(w, false)
	fmt.Fprintf(w, "\nabox COMMAND -h shows a command's help and options.\n%s\n", factsLine)
}

func writeCommandHelp(out io.Writer, c *Command, fs *flag.FlagSet, kids []*Command) {
	w := &bytes.Buffer{}
	defer func() { _, _ = out.Write(w.Bytes()) }()
	fmt.Fprintf(w, "usage: %s\n", usageLine(c))
	if c.Summary != "" {
		fmt.Fprintf(w, "\n%s\n", strings.Join(wrapWords(c.Summary, helpWidth), "\n"))
	}
	if long := c.LongText(); long != "" {
		fmt.Fprintf(w, "\n%s\n", long)
	}
	if len(c.Examples) > 0 {
		fmt.Fprintf(w, "\nexamples:\n")
		for _, ex := range c.Examples {
			fmt.Fprintf(w, "%s%s\n", helpIndent, ex)
		}
	}
	var opts helpTable
	fs.VisitAll(func(f *flag.Flag) {
		if flagHidden(f) {
			return
		}
		valueName, usage := flag.UnquoteUsage(f)
		left := optionName(f.Name)
		if boolean, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !boolean.IsBoolFlag() {
			left += " " + valueName
		}
		if f.DefValue != "" && f.DefValue != "0" && f.DefValue != "false" {
			usage += fmt.Sprintf(" (default %s)", f.DefValue)
		}
		opts.row(left, usage)
	})
	opts.row(verboseRow(c))
	opts.row("-h, --help", "show this help")
	fmt.Fprintf(w, "\noptions:\n")
	opts.write(w, false)
	if len(kids) > 0 {
		fmt.Fprintf(w, "\ncommands:\n")
		commandRows(kids).write(w, false)
	}
}

func optionName(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// writeGroupHelp: the group's paragraph (about) and its commands.
func writeGroupHelp(out io.Writer, words []string, about string, kids []*Command) {
	w := &bytes.Buffer{}
	defer func() { _, _ = out.Write(w.Bytes()) }()
	group := strings.Join(words, " ")
	fmt.Fprintf(w, "usage: abox %s <command> [options]\n", group)
	if about != "" {
		fmt.Fprintf(w, "\n%s\n", strings.Join(wrapWords(about, helpWidth), "\n"))
	}
	fmt.Fprintf(w, "\ncommands:\n")
	commandRows(kids).write(w, false)
	fmt.Fprintf(w, "\nabox %s COMMAND -h shows a command's help and options.\n", group)
}

func commandRows(cmds []*Command) *helpTable {
	t := &helpTable{}
	for _, c := range cmds {
		if !c.Hidden {
			t.row(c.Synopsis(), c.Summary)
		}
	}
	return t
}

type helpRow struct {
	left, right string
	plain       bool // left is a line as it is: a heading, or "" a blank line
}

// helpTable: two columns at helpWidth.
type helpTable struct{ rows []helpRow }

func (t *helpTable) row(left, right string) {
	t.rows = append(t.rows, helpRow{left: left, right: right})
}

func (t *helpTable) line(s string) {
	t.rows = append(t.rows, helpRow{left: s, plain: true})
}

// write: each row indented, the left column as wide as its widest cell of at most leftMax, the right text wrapped
// under itself (oneLine: cut to the line, the root page's); a wider left cell takes a line of its own.
func (t *helpTable) write(w io.Writer, oneLine bool) {
	col := 0
	for _, r := range t.rows {
		if n := utf8.RuneCountInString(r.left); !r.plain && n <= leftMax {
			col = max(col, n)
		}
	}
	at := len(helpIndent) + col + 2
	pad := strings.Repeat(" ", at)
	for _, r := range t.rows {
		lead := helpIndent + r.left
		switch {
		case r.plain:
			fmt.Fprintln(w, r.left)
			continue
		case r.right == "":
			fmt.Fprintln(w, lead)
			continue
		}
		text := wrapWords(r.right, helpWidth-at)
		if oneLine {
			text = []string{cutWords(r.right, helpWidth-at)}
		}
		if n := utf8.RuneCountInString(lead); n <= at-2 {
			fmt.Fprintln(w, lead+strings.Repeat(" ", at-n)+text[0])
			text = text[1:]
		} else {
			fmt.Fprintln(w, lead)
		}
		for _, l := range text {
			fmt.Fprintln(w, pad+l)
		}
	}
}

// wrapWords: s's words in lines of at most width columns (a longer word stands alone).
func wrapWords(s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) <= width:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}
	if line != "" || len(lines) == 0 {
		lines = append(lines, line)
	}
	return lines
}

// cutWords: s within width columns, cut after a whole word (after a clause when one ends in the second half) and ended
// with … when it is longer.
func cutWords(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	cut, clause := "", ""
	for _, word := range strings.Fields(s) {
		next := word
		if cut != "" {
			next = cut + " " + word
		}
		if utf8.RuneCountInString(next)+1 > width {
			break
		}
		cut = next
		if strings.ContainsAny(word[len(word)-1:], ",;:") {
			clause = cut
		}
	}
	if utf8.RuneCountInString(clause) >= width/2 {
		cut = clause
	}
	return strings.TrimRight(cut, ",;:") + "…"
}

// rowLead: an indented line that is a table's row, `  word   text`: its text column.
var rowLead = regexp.MustCompile(`^ +\S+ {2,}`)

// longLines: a command's Long at width. A run of lines at the margin is a paragraph, its lines joined, except after one
// that ends a sentence (. ? !), and wrapped again. An indented line keeps its indent, its overflow under its text; a
// table's row (`  word   text`) takes the lines indented to its text column after it as its own. A blank line stays.
func longLines(long string, width int) []string {
	var out, para []string
	row, rowAt := "", 0
	flush := func() {
		if len(para) > 0 {
			out = append(out, wrapWords(strings.Join(para, " "), width)...)
			para = nil
		}
		if row != "" {
			out = append(out, hanging(row, rowAt, width)...)
			row = ""
		}
	}
	for _, line := range strings.Split(strings.TrimRight(long, "\n"), "\n") {
		line = strings.TrimRight(line, " ")
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case line == "":
			flush()
			out = append(out, "")
		case indent > 0 && row != "" && indent == rowAt && rowAt > len(row)-len(strings.TrimLeft(row, " ")):
			row += " " + strings.TrimSpace(line)
		case indent > 0:
			flush()
			row, rowAt = line, indent
			if m := rowLead.FindStringIndex(line); m != nil && m[1] <= width/2 {
				rowAt = m[1]
			}
		default:
			if row != "" {
				flush()
			}
			para = append(para, line)
			if strings.ContainsAny(line[len(line)-1:], ".?!") {
				flush()
			}
		}
	}
	flush()
	return out
}

// hanging: an indented line at width, its overflow under column at.
func hanging(line string, at, width int) []string {
	if utf8.RuneCountInString(line) <= width {
		return []string{line}
	}
	text := wrapWords(line[at:], width-at)
	out := []string{line[:at] + text[0]}
	for _, l := range text[1:] {
		out = append(out, strings.Repeat(" ", at)+l)
	}
	return out
}
