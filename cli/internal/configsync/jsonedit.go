package configsync

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// Edited is doc changed to want's value as an edit of doc's text, so the admin's layout survives a sync: what is equal
// stays byte for byte (key order, indentation, spacing), a changed value is replaced where it stands, a removed
// member or element goes with its comma, and a new member goes after the object's last one, in want's order, spaced
// as its neighbours. A new or replaced object or array takes doc's indentation (compact in a compact doc). ok is
// false when either is not a JSON object, or holds a key twice in one object (the caller keeps want's bytes).
func Edited(doc, want []byte) (edited []byte, ok bool) {
	if !json.Valid(doc) || !json.Valid(want) {
		return nil, false
	}
	d, w := (&scanner{b: doc}).value(), (&scanner{b: want}).value()
	if d.kind != '{' || w.kind != '{' || d.twice() || w.twice() {
		return nil, false
	}
	e := &editor{doc: doc, want: want, unit: indentUnit(doc, d)}
	e.value(d, w)
	return e.apply()
}

// node is one JSON value of a text: its bytes, and for an object or an array its members or elements in order.
type node struct {
	start, end int
	kind       byte // '{', '[', or 0 for a scalar
	items      []item
}

// item is an object's member (key, its quoted key's bytes from start to keyEnd) or an array's element (its value starts
// at start).
type item struct {
	key           string
	start, keyEnd int
	val           *node
}

// twice: an object of n, or of a value within it, holds a key twice.
func (n *node) twice() bool {
	seen := map[string]bool{}
	for _, it := range n.items {
		if n.kind == '{' {
			if seen[it.key] {
				return true
			}
			seen[it.key] = true
		}
		if it.val.twice() {
			return true
		}
	}
	return false
}

// scanner reads a text json.Valid accepted.
type scanner struct {
	b []byte
	i int
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (s *scanner) space() {
	for s.i < len(s.b) && isSpace(s.b[s.i]) {
		s.i++
	}
}

func (s *scanner) value() *node {
	s.space()
	n := &node{start: s.i}
	switch c := s.b[s.i]; c {
	case '{', '[':
		n.kind = c
		end := byte('}')
		if c == '[' {
			end = ']'
		}
		s.i++
		for {
			s.space()
			if s.b[s.i] == end {
				s.i++
				break
			}
			if s.b[s.i] == ',' {
				s.i++
				s.space()
			}
			it := item{start: s.i}
			if c == '{' {
				s.str()
				it.keyEnd = s.i
				_ = json.Unmarshal(s.b[it.start:s.i], &it.key)
				s.space()
				s.i++ // the colon
			}
			it.val = s.value()
			n.items = append(n.items, it)
		}
	case '"':
		s.str()
	default:
		for s.i < len(s.b) && !isSpace(s.b[s.i]) && !strings.ContainsRune(",]}", rune(s.b[s.i])) {
			s.i++
		}
	}
	n.end = s.i
	return n
}

func (s *scanner) str() {
	s.i++
	for s.b[s.i] != '"' {
		if s.b[s.i] == '\\' {
			s.i++
		}
		s.i++
	}
	s.i++
}

type edit struct {
	start, end int
	text       string
}

type editor struct {
	doc, want []byte
	// unit: one level of doc's indentation, "" when doc is compact
	unit  string
	edits []edit
}

func (e *editor) value(d, w *node) {
	if same(e.doc[d.start:d.end], e.want[w.start:w.end]) {
		return
	}
	switch {
	case d.kind == '{' && w.kind == '{':
		e.object(d, w)
	case d.kind == '[' && w.kind == '[':
		e.array(d, w)
	default:
		e.replace(d, w)
	}
}

func (e *editor) replace(d, w *node) {
	e.edits = append(e.edits, edit{d.start, d.end, e.encode(w, lineIndent(e.doc, d.start))})
}

func (e *editor) object(d, w *node) {
	wanted := map[string]*node{}
	for _, it := range w.items {
		wanted[it.key] = it.val
	}
	last := -1 // the last member kept
	have := map[string]bool{}
	for i, it := range d.items {
		have[it.key] = true
		if wv, ok := wanted[it.key]; ok {
			last = i
			e.value(it.val, wv)
		}
	}
	if last < 0 {
		e.replace(d, w)
		return
	}
	for i, it := range d.items {
		if _, ok := wanted[it.key]; ok {
			continue
		}
		if i < last { // a member kept follows: up to the next one's key
			e.cut(it.start, d.items[i+1].start)
		} else { // after the last kept: from the member before it
			e.cut(d.items[i-1].val.end, it.val.end)
		}
	}
	var added []item
	for _, it := range w.items {
		if !have[it.key] {
			added = append(added, it)
		}
	}
	first := d.items[0]
	colon := string(e.doc[first.keyEnd:first.val.start]) // as doc spaces its colons
	e.append(d, added, func(it item) string { return string(e.want[it.start:it.keyEnd]) + colon })
}

func (e *editor) array(d, w *node) {
	n := min(len(d.items), len(w.items))
	if n == 0 {
		e.replace(d, w)
		return
	}
	for i := 0; i < n; i++ {
		e.value(d.items[i].val, w.items[i].val)
	}
	if len(d.items) > n {
		e.cut(d.items[n-1].val.end, d.items[len(d.items)-1].val.end)
	}
	e.append(d, w.items[n:], func(item) string { return "" })
}

// append adds items after d's last member or element, each after a comma and the space that comes before d's last one.
func (e *editor) append(d *node, items []item, lead func(item) string) {
	if len(items) == 0 {
		return
	}
	lastItem := d.items[len(d.items)-1]
	space := spaceBefore(e.doc, lastItem.start)
	at := lastItem.start
	var b strings.Builder
	for _, it := range items {
		b.WriteString(",")
		b.WriteString(space)
		b.WriteString(lead(it))
		b.WriteString(e.encode(it.val, lineIndent(e.doc, at)))
	}
	end := lastItem.val.end
	e.edits = append(e.edits, edit{end, end, b.String()})
}

func (e *editor) cut(start, end int) { e.edits = append(e.edits, edit{start, end, ""}) }

// encode: w's text with doc's indentation from a line indented by prefix, or compact.
func (e *editor) encode(w *node, prefix string) string {
	var b bytes.Buffer
	src := e.want[w.start:w.end]
	var err error
	if e.unit == "" {
		err = json.Compact(&b, src)
	} else {
		err = json.Indent(&b, src, prefix, e.unit)
	}
	if err != nil {
		return string(src)
	}
	return b.String()
}

// apply: doc with the edits, which never overlap (an insertion sits at the end of a replaced or cut span).
func (e *editor) apply() ([]byte, bool) {
	slices.SortStableFunc(e.edits, func(a, b edit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	var out bytes.Buffer
	at := 0
	for _, ed := range e.edits {
		if ed.start < at {
			return nil, false
		}
		out.Write(e.doc[at:ed.start])
		out.WriteString(ed.text)
		at = ed.end
	}
	out.Write(e.doc[at:])
	return out.Bytes(), true
}

// same: the two texts hold the same JSON value (numbers compared as written).
func same(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	va, oka := decoded(a)
	vb, okb := decoded(b)
	return oka && okb && reflect.DeepEqual(va, vb)
}

func decoded(data []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v) == nil
}

// lineIndent: the blanks that start the line holding pos.
func lineIndent(doc []byte, pos int) string {
	start := bytes.LastIndexByte(doc[:pos], '\n') + 1
	end := start
	for end < pos && (doc[end] == ' ' || doc[end] == '\t') {
		end++
	}
	return string(doc[start:end])
}

// spaceBefore: the blanks between pos and the comma or bracket before it.
func spaceBefore(doc []byte, pos int) string {
	start := pos
	for start > 0 && isSpace(doc[start-1]) {
		start--
	}
	return string(doc[start:pos])
}

// indentUnit: one level of doc's indentation (the root's first member's, past the root's own); "" when compact.
func indentUnit(doc []byte, root *node) string {
	if len(root.items) == 0 {
		return ""
	}
	space := spaceBefore(doc, root.items[0].start)
	nl := strings.LastIndexByte(space, '\n')
	if nl < 0 {
		return ""
	}
	return strings.TrimPrefix(space[nl+1:], lineIndent(doc, root.start))
}
