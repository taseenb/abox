package mask

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// what a Stream gives back for the pieces, joined, End's rest last
func streamed(pieces []string) string {
	var s Stream
	var out strings.Builder
	for _, p := range pieces {
		out.WriteString(s.Push(p))
	}
	out.WriteString(s.End())
	return out.String()
}

// texts a stream crosses: the shapes that span a space or a line, cut anywhere (none is a real credential)
func streamTexts() []string {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	return []string{
		"The answer is plain words\nand a second line, with no secret at all.\n\n- a list item\n- another",
		"KEY_A=one\nsome text between\nKEY_B=two\nmore text\nKEY_C=three\nthe tail goes on here",
		"KEY_A=one\nonly two of them\nKEY_B=two\nand the end",
		"export FOO=bar\nexport BAR=baz\nexport BAZ=qux\nafter them",
		"intro words -----BEGIN " + "RSA PRIVATE KEY-----\nMIIEabc\ndef==\n-----END RSA PRIVATE KEY----- after: password: hunter22\nnext line",
		"words -----BEGIN " + "PRIVATE KEY-----\nnever ended\nstill in it",
		"-----BEGIN " + "PRIVATE KEY-----\na\n-----END PRIVATE KEY-----\n-----BEGIN " + "PRIVATE KEY----- b -----END PRIVATE KEY----- c\n",
		// a chain: one block's END and the next one's BEGIN share a line
		"-----BEGIN " + "RSA PRIVATE KEY-----\nMIIE\nlast==-----END RSA PRIVATE KEY----- -----BEGIN " + "RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----\ntail",
		"a\r\nb\rc\u2028d\u2029e and\r\n\r\nwords",
		"Use Authorization :   Basic dXNlcjpwYXNz now\nthe bearer   abcdefghijklmnopqrst here\nBearer abcdefghijklmnopqrst",
		"Send Bearer abcdefghijklmnopqrst with it, or BEARER  abcdefghijklmnopqrst too\n",
		"token " + token + " is it, and password  =  hunter22 too, with --token  v4lue and \"secret\": \"x\"\n",
		"plain é and 日本語 words with spaces \u00a0and a tab\there " + token + " end",
		"curl -u user:pass https://user:pw@example.test/x and 'api_key': 'v' then \"Authorization: Bearer abcdefghij\"",
		"name : value\npassword :\n  hunter22\nsecret: \nx",
		"  leading spaces then words   and trailing   ",
		"\xff\xfe bad bytes \xe2\x82 cut € euro",
	}
}

// the random cuts of each text: fewer under the race detector
var randomCuts = map[bool]int{false: 40, true: 8}[raceDetector]

func TestAStreamGivesBackTextOfTheWholeHoweverItIsCut(t *testing.T) {
	texts := streamTexts()
	for _, v := range vectors(t) {
		texts = append(texts, strings.Join(v.In, ""))
	}
	rng := rand.New(rand.NewPCG(29, 2))
	for _, text := range texts {
		want := Text(text)
		check := func(how string, pieces []string) {
			t.Helper()
			if got := streamed(pieces); got != want {
				t.Fatalf("%s of %q:\n got %q\nwant %q", how, text, got, want)
			}
		}
		check("whole", []string{text})
		// every byte of a short text; of a long one (the hostile vectors, 8 KiB), 256 places (under the race detector,
		// about 15 times slower: every byte to 512, 32 places)
		short, places := 2048, 256
		if raceDetector {
			short, places = 512, 32
		}
		step := max(1, len(text)/places)
		if len(text) <= short {
			step = 1
		}
		for i := 0; i <= len(text); i += step {
			check("cut at "+itoa(i), []string{text[:i], text[i:]})
		}
		bytes := make([]string, len(text))
		for i := 0; i < len(text); i++ {
			bytes[i] = text[i : i+1]
		}
		check("byte by byte", bytes)
		for range randomCuts {
			var pieces []string
			for rest := text; rest != ""; {
				n := min(len(rest), 1+rng.IntN(12))
				pieces = append(pieces, rest[:n])
				rest = rest[n:]
			}
			check("random pieces", pieces)
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

// a stream gives back as it comes: a plain line by its words, a line with a name and a value by lines, a PEM block and
// KEY= lines when they can no longer change
func TestAStreamGivesBackWhatCanNoLongerChange(t *testing.T) {
	var s Stream
	steps := []struct{ in, out string }{
		{"The answer", "The "},
		{" is", "answer "},
		{" short ", "is short "},
		{"and plain\n", "and plain\n"},
		{"Set password: hun", ""},
		{"ter22 and go ", ""},
		{"on\n", "Set password: [MASKED] and go on\n"},
		{"-----BEGIN " + "RSA PRIVATE KEY-----\nMIIE\n", ""},
		{"-----END RSA PRIVATE KEY-----\n", "[MASKED]\n\n\n"},
		{"API_A=1\n", ""},
		{"words between\n", ""},
		{"API_B=2\n", ""},
		{"API_C=3\n", "API_A=[MASKED]\nwords between\nAPI_B=[MASKED]\nAPI_C=[MASKED]\n"},
		{"API_D=4\n", "API_D=[MASKED]\n"},
		{"done", ""},
	}
	for i, st := range steps {
		if got := s.Push(st.in); got != st.out {
			t.Fatalf("step %d: push %q gave %q, want %q", i, st.in, got, st.out)
		}
	}
	if got := s.End(); got != "done" {
		t.Fatalf("End gave %q, want done", got)
	}
}

// fewer than three KEY= lines: held to the end, then given back unmasked by the rule (Text's answer)
// a chain of blocks that share lines is held from the first one's BEGIN to the last one's END: no line of the first
// goes out while the next is open
func TestAStreamHoldsAChainOfPEMBlocksWhole(t *testing.T) {
	var s Stream
	var out strings.Builder
	for _, piece := range []string{
		"-----BEGIN " + "RSA PRIVATE KEY-----\nMIIE\n",
		"last==-----END RSA PRIVATE KEY----- -----BEGIN " + "RSA PRIVATE KEY-----\n",
		"x\n",
	} {
		if got := s.Push(piece); got != "" {
			t.Fatalf("push %q gave %q while the chain is open", piece, got)
		}
	}
	out.WriteString(s.Push("-----END RSA PRIVATE KEY-----\ntail"))
	out.WriteString(s.End())
	if got := out.String(); strings.Contains(got, "last==") || strings.Contains(got, "MIIE") || !strings.HasSuffix(got, "\ntail") {
		t.Fatalf("the chain gave %q", got)
	}
}

func TestAStreamHoldsKeyLinesUntilTheRuleIsKnown(t *testing.T) {
	var s Stream
	if got := s.Push("FOO=1\nthen a long line of words "); got != "" {
		t.Fatalf("gave %q while one KEY= line was held", got)
	}
	if got := s.End(); got != "FOO=1\nthen a long line of words " {
		t.Fatalf("End gave %q", got)
	}
}

// a long answer in small pieces stays linear: a 64 KiB line a few bytes at a time
func TestAStreamOfALongLineInSmallPiecesIsQuick(t *testing.T) {
	text := strings.Repeat("word ", 64<<10/5)
	var s Stream
	var out strings.Builder
	for i := 0; i < len(text); i += 3 {
		out.WriteString(s.Push(text[i:min(i+3, len(text))]))
	}
	out.WriteString(s.End())
	if out.String() != Text(text) {
		t.Fatal("the long line's mask differs")
	}
}

// A PEM block whose BEGIN follows other words on its line is held from that line's start: the words before it are
// masked with their line, as Text masks the whole.
func TestAStreamHoldsTheLineOfABEGINFromItsStart(t *testing.T) {
	for _, text := range []string{
		"key: -----BEGIN " + "RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----\nafter\n",
		"export KEY='-----BEGIN " + "PRIVATE KEY-----\nMIIE\n-----END PRIVATE KEY-----'\n",
		"before\npassword=hunter2 -----BEGIN " + "EC PRIVATE KEY-----\nMIIE\n-----END EC PRIVATE KEY-----\n",
	} {
		var s Stream
		var out strings.Builder
		for _, line := range strings.SplitAfter(text, "\n") {
			out.WriteString(s.Push(line))
		}
		out.WriteString(s.End())
		if got, want := out.String(), Text(text); got != want {
			t.Errorf("%q: the stream gave %q, Text %q", text, got, want)
		}
	}
}
