// Package golden keeps a recorded case as its change from another one. The replays (scripts/golden/) record whole
// boxes: what every case shares stands once, in a base case, and each other file holds what is its own.
//
// A case is a head (`# args: …`, `# exit: …`) and parts, each under a line `--- NAME` (`## NAME` in a snapshot). A
// packed case starts with `# as BASE`. A part that is the same in BASE is left out. The others are written whole, or:
//
//	--- NAME: changed    lines of the base's part taken away (-), put in (+), or passed over to find the place ( )
//	--- NAME: gone       the base has this part, the case does not
//
// A changed part that is indented JSON has one line for each value, with its path: `.web.enabled = true`.
package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const asBase = "# as "

// worthwhile is how many bytes a change must save: a short part is easier to read whole.
const worthwhile = 1000

// Read is the case dir/NAME.txt, whole. A base is named from dir.
func Read(dir, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)+".txt"))
	if err != nil {
		return "", err
	}
	first, rest, _ := strings.Cut(string(data), "\n")
	base, packed := strings.CutPrefix(first, asBase)
	if !packed {
		return string(data), nil
	}
	whole, err := Read(dir, base)
	if err != nil {
		return "", fmt.Errorf("%s: its base: %w", name, err)
	}
	text, err := expand(rest, whole)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return text, nil
}

// Part is the text of one part of a whole case.
func Part(text, name string) (string, bool) {
	p := parse(text).find(name)
	if p == nil {
		return "", false
	}
	return p.body, true
}

// Pack is the shortest form of a case: whole, or as its change from one of the bases (name to whole text).
func Pack(text string, bases map[string]string) string {
	best := text
	names := make([]string, 0, len(bases))
	for name := range bases {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		packed := shrink(text, bases[name])
		if back, err := expand(packed, bases[name]); err != nil || back != text {
			continue
		}
		if packed = asBase + name + "\n" + packed; len(packed) < len(best) {
			best = packed
		}
	}
	return best
}

// Differences tells where two whole cases differ: the part, the line, and in JSON the path. Empty when they are equal.
func Differences(want, got string) string {
	if want == got {
		return ""
	}
	var out strings.Builder
	w, g := parse(want), parse(got)
	if w.head != g.head {
		fmt.Fprintf(&out, "head\n%s", numbered(lines(w.head), lines(g.head)))
	}
	for _, p := range w.parts {
		q := g.find(p.name)
		switch {
		case q == nil:
			fmt.Fprintf(&out, "%s: not there\n", p.name)
		case p.body != q.body:
			before, after := comparable(p.body, q.body)
			fmt.Fprintf(&out, "%s\n%s", p.name, numbered(before, after))
		}
	}
	for _, q := range g.parts {
		if w.find(q.name) == nil {
			fmt.Fprintf(&out, "%s: not recorded\n%s", q.name, numbered(nil, lines(q.body)))
		}
	}
	if out.Len() == 0 {
		return "the parts stand in another order\n"
	}
	return out.String()
}

// part's name is unique in its case: a second `--- NAME` is `NAME (2)`, and a packed case writes it so.
type part struct{ name, body string }

type doc struct {
	marker string
	head   string
	parts  []part
}

var (
	firstHeader = regexp.MustCompile(`(?m)^(---|##) `)
	again       = regexp.MustCompile(` \([0-9]+\)$`)
)

func parse(text string) doc {
	d := doc{marker: "---"}
	at := firstHeader.FindStringSubmatchIndex(text)
	if at == nil {
		d.head = text
		return d
	}
	d.marker, d.head = text[at[2]:at[3]], text[:at[0]]
	for _, line := range strings.SplitAfter(text[at[0]:], "\n") {
		if name, ok := strings.CutPrefix(line, d.marker+" "); ok {
			name = strings.TrimSuffix(name, "\n")
			key := name
			for n := 2; d.find(key) != nil; n++ {
				key = fmt.Sprintf("%s (%d)", name, n)
			}
			d.parts = append(d.parts, part{name: key})
		} else {
			d.parts[len(d.parts)-1].body += line
		}
	}
	return d
}

func (d doc) find(name string) *part {
	for i := range d.parts {
		if d.parts[i].name == name {
			return &d.parts[i]
		}
	}
	return nil
}

func (d doc) text() string {
	var out strings.Builder
	out.WriteString(d.head)
	for _, p := range d.parts {
		fmt.Fprintf(&out, "%s %s\n%s", d.marker, p.name, p.body)
	}
	return out.String()
}

const changed, gone = ": changed", ": gone"

func shrink(text, base string) string {
	d, b := parse(text), parse(base)
	out := doc{marker: d.marker, head: d.head}
	for _, p := range d.parts {
		old := b.find(p.name)
		if old == nil {
			out.parts = append(out.parts, p)
			continue
		}
		if old.body == p.body {
			continue
		}
		before, after := comparable(old.body, p.body)
		if change := join(diff(before, after)); (flat(old.body) == nil || flat(p.body) != nil) && len(change)+worthwhile <= len(p.body) {
			p = part{p.name + changed, change}
		}
		out.parts = append(out.parts, p)
	}
	for _, old := range b.parts {
		if d.find(old.name) == nil {
			out.parts = append(out.parts, part{name: old.name + gone})
		}
	}
	return out.text()
}

func expand(packed, base string) (string, error) {
	d, out := parse(packed), parse(base)
	out.head = d.head
	for _, p := range d.parts {
		if name, ok := strings.CutSuffix(p.name, gone); ok {
			out.parts = slices.DeleteFunc(out.parts, func(q part) bool { return q.name == name })
			continue
		}
		name, isChange := strings.CutSuffix(p.name, changed)
		old := out.find(name)
		switch {
		case !isChange && old == nil:
			out.parts = append(out.parts, p)
		case !isChange:
			old.body = p.body
		case old == nil:
			return "", fmt.Errorf("the base has no part %q to change", name)
		default:
			body, err := change(old.body, lines(p.body))
			if err != nil {
				return "", fmt.Errorf("%s: %w", name, err)
			}
			old.body = body
		}
	}
	for i := range out.parts {
		out.parts[i].name = again.ReplaceAllString(out.parts[i].name, "")
	}
	return out.text(), nil
}

func change(body string, script []string) (string, error) {
	if paths := flat(body); paths != nil {
		after, err := patch(paths, script)
		return nested(after), err
	}
	after, err := patch(lines(body), script)
	return join(after), err
}

// comparable is two bodies as lines: with paths when both are indented JSON.
func comparable(a, b string) ([]string, []string) {
	if x, y := flat(a), flat(b); x != nil && y != nil {
		return x, y
	}
	return lines(a), lines(b)
}

func lines(body string) []string {
	if body == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(body, "\n"), "\n")
}

func join(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}
