package mask

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Stream masks a text that comes in pieces (an answer as its model writes it): what Push and End give back,
// joined, is Text of the whole text, and what they give back as it comes is always Text of the text so far, cut where
// the rest cannot change it. Text's shapes are a token with no space, a name and its value (which a space or a line
// may part), and two that span lines (a PEM block; the dotenv rule: three KEY= lines mask every one's value). So:
//
//   - a complete line is masked as a line;
//   - a line not yet ended is given back up to its last space or tab only while it holds none of `: = " ' -` and no
//     "bearer" (any case): the characters every name-and-value shape needs, so its words are masked as they will be;
//   - a PEM block's lines are held from the line of its BEGIN to its END (or the text's end), a chain of blocks that
//     share lines from the first one's;
//   - from the first KEY= line the text is held until there are three (then every KEY= line is masked, as Text masks
//     the whole) or the end;
//   - a trailing carriage return (it may start "\r\n") and an unfinished UTF-8 sequence wait for what follows.
//
// The zero Stream is ready; it is not safe for concurrent use.
type Stream struct {
	raw     string // input not yet cleaned: a trailing '\r' or unfinished UTF-8 sequence
	pend    string // clean text from a line's start, not yet masked: an open PEM block's lines, the line not ended
	sent    int    // the bytes of pend's line not ended already given back by words
	blocked bool   // that line holds a name-and-value character: it waits for its end
	owed    string // the masked words given back ahead of their line, which its mask starts with
	held    string // masked lines held for the dotenv rule, from the first KEY= line
	seen    int    // KEY= lines so far
}

var (
	pemBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`)
	pemEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`)
)

// Push takes the next piece and gives back the masked text that is final now (often "").
func (s *Stream) Push(piece string) string {
	s.raw += piece
	end := readyEnd(s.raw)
	ready := s.raw[:end]
	s.raw = s.raw[end:]
	return s.take(ready, false)
}

// End gives back the rest, masked: the stream is whole.
func (s *Stream) End() string {
	ready := s.raw
	s.raw = ""
	return s.take(ready, true)
}

// readyEnd: how much of raw can be cleaned now, without a trailing '\r' or unfinished (or invalid) UTF-8 sequence,
// whose meaning the next bytes decide (ToValidUTF8 makes one replacement of an invalid run).
func readyEnd(raw string) int {
	end := len(raw)
	for end > 0 {
		r, size := utf8.DecodeLastRuneInString(raw[:end])
		if r != utf8.RuneError || size > 1 {
			break
		}
		end -= size
	}
	if end > 0 && raw[end-1] == '\r' {
		end--
	}
	return end
}

func (s *Stream) take(ready string, final bool) string {
	clean := stripUnsafe(strings.ToValidUTF8(ready, "�"))
	if strings.IndexByte(clean, '\n') >= 0 {
		// the line given back by words has ended: its mask is the whole line's
		s.sent, s.blocked = 0, false
	}
	s.pend += clean
	var out strings.Builder
	if final {
		out.WriteString(s.give(s.pend, true))
		s.pend = ""
		return out.String()
	}
	if last := strings.LastIndexByte(s.pend, '\n'); last >= 0 {
		cut := last + 1
		if open := pemOpen(s.pend[:cut]); open >= 0 {
			cut = open
		}
		if cut > 0 {
			out.WriteString(s.give(s.pend[:cut], false))
			s.pend = s.pend[cut:]
		}
	}
	out.WriteString(s.words())
	return out.String()
}

// pemOpen: the start of the line of a PEM block's BEGIN that text holds no END for, else -1 (pemBlock's own reading: the
// first BEGIN, to the first END after it, and on). A BEGIN on the line of the END before it (a chain of blocks that share
// lines) cuts at the chain's first line, so no line of an ended block goes out before the open one's END.
func pemOpen(text string) int {
	chain := 0
	for from := 0; ; {
		b := pemBegin.FindStringIndex(text[from:])
		if b == nil {
			return -1
		}
		if line := strings.LastIndexByte(text[:from+b[0]], '\n') + 1; line >= from {
			chain = line
		}
		e := pemEnd.FindStringIndex(text[from+b[1]:])
		if e == nil {
			return chain
		}
		from += b[1] + e[1]
	}
}

// give masks whole lines (the rest, when final) and gives them back, unless the dotenv rule holds them.
func (s *Stream) give(lines string, final bool) string {
	m := maskLines(lines)
	n := len(dotenvLine.FindAllStringIndex(m, -1))
	s.seen += n
	switch {
	case s.seen >= dotenvBlockLines:
		m, s.held = dotenvLine.ReplaceAllString(s.held+m, "${1}"+Masked), ""
	case final:
		m, s.held = s.held+m, ""
	case s.held != "" || n > 0:
		s.held += m
		return ""
	}
	if s.owed != "" {
		// the words already given back start the line (a word never holds a name and its value)
		m = strings.TrimPrefix(m, s.owed)
		s.owed = ""
	}
	return m
}

// words gives back the line not ended up to its last space or tab, while nothing is held before it and its words hold
// no name-and-value character.
func (s *Stream) words() string {
	if s.blocked || s.held != "" || strings.IndexByte(s.pend, '\n') >= 0 {
		return ""
	}
	at := strings.LastIndexAny(s.pend[s.sent:], " \t")
	if at < 0 {
		return ""
	}
	at += s.sent + 1
	words := s.pend[s.sent:at]
	if strings.ContainsAny(words, ":=\"'-") || strings.Contains(asciiLower(words), "bearer") {
		s.blocked = true
		return ""
	}
	m := maskLines(words)
	s.sent = at
	s.owed += m
	return m
}
