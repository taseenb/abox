// Package mask is the journal's pattern masking: runner/src/mask.ts maskText without exact secrets, in Go, so the box's
// helper masks journal lines before they leave it. Both are held to cli/testdata/mask-vectors.json, generated from
// mask.ts (the reference). RE2 lacks lookbehind, lookahead, backreferences, sticky flag, counts above 1000, Unicode
// `\s` and has ASCII-only `(?i)`: each affected rule is written to match what JavaScript matches.
package mask

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const Masked = "[MASKED]"

const jsSpace = `\t\n\x0B\f\r \x{00A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}`

const nonSpace = `[^` + jsSpace + `]`

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func isWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isAlnum(b byte) bool { return b != '_' && isWord(b) }

func isLower(b byte) bool { return b >= 'a' && b <= 'z' }

func ci(word string) string {
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteString("[" + string(c-32) + string(c) + "]")
		case c >= 'A' && c <= 'Z':
			b.WriteString("[" + string(c) + string(c+32) + "]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	return b.String()
}

const (
	lineNumber = `(?:[^` + jsSpace + `:]{0,200}:)?\d{1,7}[:-][ \t]?`
	value      = `"(?:\\.|[^"\\\n])*"|'[^'\n]*'|` + nonSpace + `+`
	// ENTRY_VALUE's quoted strings; brackets are read by hand: Go refuses counts above 1000, and the NFA would be 2000
	// states.
	quotedString = `"(?:\\.|[^"\\\n])*"|'[^'\n]*'`
	entryRun     = `[^` + jsSpace + `,}\]]+`
	colonValue   = `"(?:\\.|[^"\\\n])*"|'[^'\n]*'|[^` + jsSpace + `,;})\]]+`
)

var (
	valueAt      = regexp.MustCompile(`^(?:` + value + `)`)
	quotedAt     = regexp.MustCompile(`^(?:` + quotedString + `)`)
	entryRunAt   = regexp.MustCompile(`^(?:` + entryRun + `)`)
	colonValueAt = regexp.MustCompile(`^(?:` + colonValue + `)`)

	flagHead   = regexp.MustCompile(`(--[A-Za-z][\w-]{0,127})([ \t]+)`)
	quotedHead = regexp.MustCompile(`"([\w.-]+)"([ \t]*:[ \t]*)|'([\w.-]+)'([ \t]*:[ \t]*)`)
	yamlLine   = regexp.MustCompile(`(?m)^((?:` + lineNumber + `)?[ \t]*(?:-[ \t]+)?)([A-Za-z_][\w.-]{0,127})([ \t]*:[ \t]*)(` + nonSpace + `.*)$`)

	pemBlock      = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)`)
	authorization = regexp.MustCompile(`\b((?:` + ci("Proxy-") + `)?` + ci("Authorization") + `)([ \t]*:[ \t]*)[^"'\r\n]+`)
	quotedHeader  = regexp.MustCompile(`"([A-Za-z][\w-]*)(:[ \t]*)([^"'\n]*)"|'([A-Za-z][\w-]*)(:[ \t]*)([^"'\n]*)'`)
	bearer        = regexp.MustCompile(`(\b` + ci("Bearer") + `[ \t]+)[A-Za-z0-9._~+/=-]{8,}`)
	jwtStart      = regexp.MustCompile(`\beyJ`)
	urlUserinfo   = regexp.MustCompile(`\b([A-Za-z][A-Za-z0-9+.-]{0,31}://)[^` + jsSpace + `/@:]*:[^` + jsSpace + `/]*@`)
	userFlag      = regexp.MustCompile(`(-u|--user|--proxy-user)([ \t]+)[^` + jsSpace + `:'"-][^` + jsSpace + `:'"]*:[^` + jsSpace + `'"]+`)
	dotenvLine    = regexp.MustCompile(`(?m)^((?:` + lineNumber + `)?(?:export[ \t]+)?[A-Z_][A-Z0-9_]*=)(.+)$`)

	// util.ts SECRET_PATTERNS, in its order; the sk- one's lookbehind is checked by hand (skKeys).
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`ghs_[0-9]+_[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		nil,
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{10,}`),
		regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	}
)

var sensitiveWords = []string{"key", "token", "secret", "password", "passwd", "passphrase", "credential", "private", "authoriz", "cookie", "sessionid"}

func isSensitive(name string) bool {
	lower := asciiLower(name)
	for _, w := range sensitiveWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	for _, w := range []string{"pass", "pwd", "auth"} {
		for from := 0; ; {
			k := strings.Index(lower[from:], w)
			if k < 0 {
				break
			}
			k += from
			end := k + len(w)
			if (k == 0 || !isLower(lower[k-1])) && (end == len(lower) || !isLower(lower[end])) {
				return true
			}
			from = k + 1
		}
	}
	return false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

var fillers = map[rune]bool{0x034F: true, 0x115F: true, 0x1160: true, 0x17B4: true, 0x17B5: true, 0x2800: true, 0x3164: true, 0xFFA0: true}

var lineSeparators = strings.NewReplacer("\r\n", "\n", "\r", "\n", " ", "\n", " ", "\n")

func stripUnsafe(s string) string {
	s = lineSeparators.Replace(s)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return r
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co), fillers[r],
			r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
			return -1
		}
		return r
	}, s)
}

func Text(text string) string {
	return maskDotenvBlock(maskLines(stripUnsafe(strings.ToValidUTF8(text, "�"))))
}

// maskLines is Text without the dotenv rule (which counts the whole text's KEY= lines), on clean text (stripUnsafe's):
// every other shape is masked within a line or a PEM block, so text cut between lines outside a block is masked as
// its parts are (Stream).
func maskLines(clean string) string {
	masked := pemBlock.ReplaceAllStringFunc(clean, func(block string) string {
		return Masked + strings.Repeat("\n", strings.Count(block, "\n"))
	})
	masked = redact(masked)
	return maskAssignments(maskCredentials(masked))
}

func redact(text string) string {
	for _, re := range secretPatterns {
		if re == nil {
			text = skKeys(text)
			continue
		}
		text = re.ReplaceAllLiteralString(text, Masked)
	}
	return text
}

// skKeys is util.ts's `(?<![A-Za-z0-9])sk-[A-Za-z0-9_-]{16,}`, read from each literal `sk-`: retrying a regexp match
// one character on would rescan the run each time (quadratic: 10 s for 64 KB).
func skKeys(text string) string {
	var out strings.Builder
	from := 0
	for at := 0; ; {
		k := strings.Index(text[at:], "sk-")
		if k < 0 {
			break
		}
		k += at
		if k > 0 && isAlnum(text[k-1]) {
			at = k + 1
			continue
		}
		n := 0
		for end := k + 3; end+n < len(text) && (isWord(text[end+n]) || text[end+n] == '-'); {
			n++
		}
		if n < 16 {
			at = k + 1
			continue
		}
		out.WriteString(text[from:k])
		out.WriteString(Masked)
		from = k + 3 + n
		at = from
	}
	if from == 0 {
		return text
	}
	out.WriteString(text[from:])
	return out.String()
}

// find is re's leftmost match in text at or after from (nil: none); re must not hold \b or ^.
func find(re *regexp.Regexp, text string, from int) []int {
	m := re.FindStringSubmatchIndex(text[from:])
	for k := range m {
		if m[k] >= 0 {
			m[k] += from
		}
	}
	return m
}

// findBehind: find with a lookbehind, retried at the next passing position as JavaScript does.
func findBehind(re *regexp.Regexp, text string, from int, ok func(prev byte) bool) []int {
	for pos := from; pos <= len(text); {
		m := find(re, text, pos)
		if m == nil {
			return nil
		}
		if m[0] == 0 || ok(text[m[0]-1]) {
			return m
		}
		for pos = m[0] + 1; pos < len(text) && !ok(text[pos-1]); pos++ {
		}
	}
	return nil
}

// nameHead reads `NAME = ` or `name: ` back from its separator: a regexp was 300 ms for 16 KiB of long names.
type nameHead struct {
	sep    byte
	inName func(b byte) bool
	behind func(prev byte) bool
	ahead  bool
}

func (h nameHead) find(text string, from int) []int {
	for at := from; at < len(text); {
		q := strings.IndexByte(text[at:], h.sep)
		if q < 0 {
			return nil
		}
		q += at
		at = q + 1
		k := q
		for k > from && (text[k-1] == ' ' || text[k-1] == '\t') {
			k--
		}
		end := q + 1
		for end < len(text) && (text[end] == ' ' || text[end] == '\t') {
			end++
		}
		if h.ahead {
			if end == len(text) {
				continue
			}
			if r, _ := utf8.DecodeRuneInString(text[end:]); isJSSpace(r) {
				continue
			}
		}
		lo := max(from, k-128)
		start := k
		for start > lo && h.inName(text[start-1]) {
			start--
		}
		for p := start; p < k; p++ {
			if c := text[p]; (c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') && (p == 0 || h.behind(text[p-1])) {
				return []int{p, end, p, k, k, end}
			}
		}
	}
	return nil
}

var (
	assignmentHead = nameHead{sep: '=', inName: func(b byte) bool { return isWord(b) || b == '.' || b == '-' },
		behind: func(prev byte) bool { return !isWord(prev) }}
	colonHead = nameHead{sep: ':', inName: func(b byte) bool { return isWord(b) || b == '-' },
		behind: func(prev byte) bool { return !isWord(prev) && !strings.ContainsRune(`"'.-`, rune(prev)) }, ahead: true}
)

func replaceWhere(text string, re *regexp.Regexp, ok func(prev byte) bool, repl func(text string, m []int) string) string {
	var out strings.Builder
	from := 0
	for at := 0; at <= len(text); {
		m := findBehind(re, text, at, ok)
		if m == nil {
			break
		}
		out.WriteString(text[from:m[0]])
		out.WriteString(repl(text, m))
		from, at = m[1], m[1]
		if m[1] == m[0] {
			at++
		}
	}
	if from == 0 {
		return text
	}
	out.WriteString(text[from:])
	return out.String()
}

func group(text string, m []int, g int) string {
	if m[2*g] < 0 {
		return ""
	}
	return text[m[2*g]:m[2*g+1]]
}

func maskCredentials(text string) string {
	text = authorization.ReplaceAllString(text, "${1}${2}"+Masked)
	text = quotedHeader.ReplaceAllStringFunc(text, func(whole string) string {
		m := quotedHeader.FindStringSubmatch(whole)
		quote, name, sep := `"`, m[1], m[2]
		if m[1] == "" {
			quote, name, sep = "'", m[4], m[5]
		}
		if !isSensitive(name) {
			return whole
		}
		return quote + name + sep + Masked + quote
	})
	text = bearer.ReplaceAllString(text, "${1}"+Masked)
	text = maskJWT(text)
	text = urlUserinfo.ReplaceAllString(text, "${1}"+Masked+"@")
	return replaceWhere(text, userFlag, func(prev byte) bool { return !isWord(prev) && prev != '-' }, func(t string, m []int) string {
		return group(t, m, 1) + group(t, m, 2) + Masked
	})
}

// maskJWT is JWT: `eyJ`, then three [\w-] parts: 5-512, 5-4096 and up to 1024 of the third (longer is cut there).
func maskJWT(text string) string {
	var out strings.Builder
	from := 0
	for _, st := range jwtStart.FindAllStringIndex(text, -1) {
		if st[0] < from {
			continue
		}
		end, ok := jwtEnd(text, st[1])
		if !ok {
			continue
		}
		out.WriteString(text[from:st[0]])
		out.WriteString(Masked)
		from = end
	}
	if from == 0 {
		return text
	}
	out.WriteString(text[from:])
	return out.String()
}

// wordRun counts a [\w-] run to at most limit+1: counting it whole made JWT starts quadratic (20 s for 512 KB).
func wordRun(text string, at, limit int) int {
	n := 0
	for n <= limit && at+n < len(text) && (isWord(text[at+n]) || text[at+n] == '-') {
		n++
	}
	return n
}

func jwtEnd(text string, at int) (int, bool) {
	for _, bound := range [][2]int{{5, 512}, {5, 4096}} {
		n := wordRun(text, at, bound[1])
		if n < bound[0] || n > bound[1] || at+n >= len(text) || text[at+n] != '.' {
			return 0, false
		}
		at += n + 1
	}
	return at + min(wordRun(text, at, 1024), 1024), true
}

const entryBracketRunes = 2000

func readEntryValue(s string) string {
	if v := quotedAt.FindString(s); v != "" {
		return v
	}
	if s != "" && (s[0] == '[' || s[0] == '{') {
		closing := byte(']')
		if s[0] == '{' {
			closing = '}'
		}
		runes := 0
		for i, r := range s[1:] {
			if byte(r) == closing && r < utf8.RuneSelf {
				return s[:i+2]
			}
			if r == '\n' {
				break
			}
			if runes++; runes > entryBracketRunes {
				break
			}
		}
	}
	return entryRunAt.FindString(s)
}

type head struct {
	find func(text string, from int) []int
	name func(text string, m []int) string
	read func(s string) string
	mask func(v string) string
}

// maskAfterHeads masks after each sensitive head and keeps scanning, so a sensitive name inside a value is found.
func maskAfterHeads(text string, h head) string {
	var out strings.Builder
	from, at := 0, 0
	for {
		m := h.find(text, at)
		if m == nil {
			break
		}
		at = m[1]
		if !isSensitive(h.name(text, m)) {
			continue
		}
		start := m[1]
		if strings.HasPrefix(text[start:], Masked) {
			continue
		}
		v := h.read(text[start:])
		if v == "" {
			continue
		}
		out.WriteString(text[from:start])
		out.WriteString(h.mask(v))
		from = start + len(v)
		at = from
	}
	if from == 0 {
		return text
	}
	out.WriteString(text[from:])
	return out.String()
}

func maskedLike(v string) string {
	if q := v[0]; (q == '"' || q == '\'') && len(v) >= 2 && v[len(v)-1] == q {
		return string(q) + Masked + string(q)
	}
	return Masked
}

func masked(string) string { return Masked }

var (
	assignments = head{
		find: assignmentHead.find,
		name: func(text string, m []int) string { return group(text, m, 1) },
		read: valueAt.FindString, mask: masked,
	}
	flags = head{
		find: func(text string, from int) []int {
			for pos := from; ; {
				m := findBehind(flagHead, text, pos, func(prev byte) bool { return !isWord(prev) && prev != '-' })
				if m == nil || m[1] >= len(text) || text[m[1]] != '-' {
					return m
				}
				// (?!-): JavaScript gives blanks back until no '-' follows: the head ends one blank sooner, no value
				// starts blank.
				if m[5]-m[4] > 1 {
					m[1]--
					m[5]--
					return m
				}
				pos = m[0] + 1
			}
		},
		name: func(text string, m []int) string { return group(text, m, 1) },
		read: valueAt.FindString, mask: masked,
	}
	quoted = head{
		find: func(text string, from int) []int { return find(quotedHead, text, from) },
		name: func(text string, m []int) string {
			if n := group(text, m, 1); n != "" {
				return n
			}
			return group(text, m, 3)
		},
		read: readEntryValue, mask: maskedLike,
	}
	colons = head{
		find: colonHead.find,
		name: func(text string, m []int) string { return group(text, m, 1) },
		read: colonValueAt.FindString, mask: maskedLike,
	}
)

func maskAssignments(text string) string {
	text = maskAfterHeads(text, assignments)
	text = maskAfterHeads(text, flags)
	text = maskAfterHeads(text, quoted)
	text = maskAfterHeads(text, colons)
	return yamlLine.ReplaceAllStringFunc(text, func(whole string) string {
		m := yamlLine.FindStringSubmatch(whole)
		if !isSensitive(m[2]) {
			return whole
		}
		return m[1] + m[2] + m[3] + Masked
	})
}

const dotenvBlockLines = 3

func maskDotenvBlock(text string) string {
	if len(dotenvLine.FindAllStringIndex(text, -1)) < dotenvBlockLines {
		return text
	}
	return dotenvLine.ReplaceAllString(text, "${1}"+Masked)
}
