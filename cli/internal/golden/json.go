package golden

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	keyed     = regexp.MustCompile(`^("(?:[^"\\]|\\.)*"): (.*)$`)
	plainKey  = regexp.MustCompile(`^"[A-Za-z_][A-Za-z0-9_-]*"$`)
	firstStep = regexp.MustCompile(`^(?:\.("(?:[^"\\]|\\.)*"|[A-Za-z_][A-Za-z0-9_-]*)|\[([0-9]+)\])`)
)

// flat is a text of JSON, indented by two spaces, as one line for each value: `.a.b[0] = 1`. Each value stays as it is
// written. nil for any other text, and for JSON that nested would not give back byte for byte.
func flat(body string) []string {
	if !strings.HasPrefix(body, "{\n") && !strings.HasPrefix(body, "[\n") {
		return nil
	}
	type level struct {
		path  string
		array bool
		next  int
	}
	var stack []level
	var out []string
	for _, line := range lines(body) {
		value := strings.TrimSuffix(strings.TrimLeft(line, " "), ",")
		if value == "}" || value == "]" {
			if len(stack) == 0 {
				return nil
			}
			stack = stack[:len(stack)-1]
			continue
		}
		path := ""
		if len(stack) > 0 {
			in := &stack[len(stack)-1]
			if in.array {
				path = fmt.Sprintf("%s[%d]", in.path, in.next)
				in.next++
			} else {
				m := keyed.FindStringSubmatch(value)
				if m == nil {
					return nil
				}
				key := m[1]
				if plainKey.MatchString(key) {
					key = strings.Trim(key, `"`)
				}
				path, value = in.path+"."+key, m[2]
			}
		}
		if value == "{" || value == "[" {
			stack = append(stack, level{path: path, array: value == "["})
			continue
		}
		out = append(out, path+" = "+value)
	}
	if nested(out) != body {
		return nil
	}
	return out
}

type node struct {
	key   string // as written, with its quotes; empty in an array
	value string // of a leaf
	array bool
	in    []*node
}

// nested is flat's JSON again.
func nested(paths []string) string {
	root := &node{}
	for _, line := range paths {
		at, rest := root, line
		for {
			m := firstStep.FindStringSubmatch(rest)
			if m == nil {
				break
			}
			rest = rest[len(m[0]):]
			at.array = m[2] != ""
			key := m[1]
			if !at.array && !strings.HasPrefix(key, `"`) {
				key = `"` + key + `"`
			}
			last := len(at.in) - 1
			if (at.array && m[2] != fmt.Sprint(last)) || (!at.array && (last < 0 || at.in[last].key != key)) {
				at.in = append(at.in, &node{key: key})
				last++
			}
			at = at.in[last]
		}
		at.value = strings.TrimPrefix(rest, " = ")
	}
	var out strings.Builder
	root.write(&out, "")
	out.WriteString("\n")
	return out.String()
}

func (n *node) write(out *strings.Builder, indent string) {
	if n.in == nil {
		out.WriteString(n.value)
		return
	}
	open, end := "{", "}"
	if n.array {
		open, end = "[", "]"
	}
	out.WriteString(open)
	for i, child := range n.in {
		if i > 0 {
			out.WriteString(",")
		}
		out.WriteString("\n" + indent + "  ")
		if !n.array {
			out.WriteString(child.key + ": ")
		}
		child.write(out, indent+"  ")
	}
	out.WriteString("\n" + indent + end)
}
