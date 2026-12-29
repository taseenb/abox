package ext

import "strings"

// The Compose scan's reading of one line (compose.go): a key and its value, or a value, and what it cannot read.

// unquoteCompose: a scalar's text; ok false for a double-quoted one with an escape (it could spell anything).
func unquoteCompose(v string) (string, bool) {
	switch {
	case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
		inner := v[1 : len(v)-1]
		return inner, !strings.Contains(inner, `\`)
	case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), true
	}
	return v, true
}

type composeNode struct {
	key     string
	keyed   bool
	value   string // after the key's colon, or the whole node; its comment cut, trimmed
	problem string
}

func lexCompose(s string) (out composeNode) {
	depth, keyAt, end := 0, -1, len(s)
	start, quoted := true, false // at a scalar's start; the token before was a quoted scalar
scan:
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == ' ' || ch == '\t':
			if i+1 < len(s) && s[i+1] == '#' {
				end = i
				break scan
			}
			continue
		case ch == '#' && i == 0:
			end = 0
			break scan
		}
		wasQuoted := quoted
		quoted = false
		if start {
			start = false
			switch ch {
			case '"', '\'':
				j := closingQuote(s, i)
				if j < 0 {
					out.problem = "a quoted value that goes on past its line. Keep it on one line"
					return out
				}
				i, quoted = j, true
				continue
			case '&':
				out.problem = "a YAML anchor (&NAME). Write the keys out"
				return out
			case '*':
				out.problem = "a YAML alias (*NAME). Write the keys out"
				return out
			case '!':
				out.problem = "a YAML tag (!NAME)"
				return out
			case '?':
				if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
					out.problem = "a complex key (? KEY). Write KEY: VALUE"
					return out
				}
			case '[', '{':
				depth++
				start = true
				continue
			}
		}
		next := byte(' ')
		if i+1 < len(s) {
			next = s[i+1]
		}
		if depth > 0 {
			switch ch {
			case '[', '{':
				depth++
				start = true
			case ']', '}':
				depth--
			case ',':
				start = true
			case ':':
				start = start || wasQuoted || next == ' ' || next == '\t' || next == ',' || next == ']' || next == '}'
			}
			continue
		}
		if ch == ':' && keyAt < 0 && (next == ' ' || next == '\t' || wasQuoted) {
			keyAt, start = i, true
		}
	}
	if depth != 0 {
		out.problem = "a flow mapping or sequence ({…} or […]) that goes on past its line. Keep it on one line"
		return out
	}
	code := s[:end]
	if keyAt < 0 {
		out.value = strings.TrimSpace(code)
		return out
	}
	key, ok := unquoteCompose(strings.TrimSpace(code[:keyAt]))
	if !ok {
		out.problem = "an escape (\\) in a quoted key. Write it plainly"
		return out
	}
	out.key, out.keyed, out.value = key, true, strings.TrimSpace(code[keyAt+1:])
	return out
}

func closingQuote(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch {
		case q == '"' && s[j] == '\\':
			j++
		case q == '\'' && s[j] == '\'' && j+1 < len(s) && s[j+1] == '\'':
			j++
		case s[j] == q:
			return j
		}
	}
	return -1
}

func documentMarker(line string) string {
	for _, m := range []string{"---", "..."} {
		if strings.HasPrefix(line, m) && (len(line) == 3 || line[3] == ' ' || line[3] == '\t') {
			return m
		}
	}
	return ""
}
