package render

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// vectors are the formatters' frozen outputs, never recorded again.
type vectors struct {
	TtySafe []struct{ In, Out string }           `json:"ttysafe"`
	USD     []struct{ In, Out string }           `json:"usd"`
	Limit   []struct{ Spent, Limit, Out string } `json:"usd_vs_limit"`
	Bytes   []struct{ In, Out string }           `json:"bytes"`
	Age     []struct {
		Ts  string
		Now int64
		Out string
	} `json:"age"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/render-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.TtySafe) < 20 || len(v.USD) < 20 || len(v.Limit) < 10 || len(v.Bytes) < 40 || len(v.Age) < 40 {
		t.Fatalf("the vector file is too small to trust: %d/%d/%d/%d/%d", len(v.TtySafe), len(v.USD), len(v.Limit), len(v.Bytes), len(v.Age))
	}
	return v
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSafeIsItsVectors(t *testing.T) {
	for _, c := range loadVectors(t).TtySafe {
		in := mustHex(t, c.In)
		if got := hex.EncodeToString([]byte(Safe(string(in)))); got != c.Out {
			t.Errorf("Safe(%s) = %s, want %s", c.In, got, c.Out)
		}
	}
}

func TestSafeWriterGivesTheSameAnswerWhateverTheChunks(t *testing.T) {
	for _, c := range loadVectors(t).TtySafe {
		in := mustHex(t, c.In)
		var buf bytes.Buffer
		w := NewSafeWriter(&buf)
		for _, b := range in {
			if n, err := w.Write([]byte{b}); err != nil || n != 1 {
				t.Fatalf("write: %d %v", n, err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		if got := hex.EncodeToString(buf.Bytes()); got != c.Out {
			t.Errorf("byte by byte, %s gave %s, want %s", c.In, got, c.Out)
		}
	}
}

func TestSafeNeverPassesAControlCharacter(t *testing.T) {
	var hostile strings.Builder
	for b := 0; b < 256; b++ {
		hostile.WriteByte(byte(b))
	}
	got := Safe(hostile.String())
	for i := 0; i < len(got); i++ {
		b := got[i]
		if (b < 0x20 && b != '\t' && b != '\n') || b == 0x7f {
			t.Fatalf("control byte %#x survived at %d", b, i)
		}
	}
	if strings.Contains(got, "\xc2\x80") || strings.Contains(got, "\xc2\x9f") {
		t.Fatal("a UTF-8 C1 control survived")
	}
	if Safe("a\x00b") != "a?b" {
		t.Fatal("NUL must become ?")
	}
	if Safe("café — ✓\t\n") != "café — ✓\t\n" {
		t.Fatal("valid UTF-8, tab and newline must pass unchanged")
	}
}

func TestUSDIsItsVectors(t *testing.T) {
	for _, c := range loadVectors(t).USD {
		if got := USDString(c.In); got != c.Out {
			t.Errorf("USDString(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
	if USD(-1) != "?" || USD(0) != "$0.00" {
		t.Error("a negative amount is ?, zero is $0.00")
	}
}

func TestUSDVsLimitIsItsVectors(t *testing.T) {
	for _, c := range loadVectors(t).Limit {
		if got := USDVsLimit(c.Spent, c.Limit); got != c.Out {
			t.Errorf("USDVsLimit(%q, %q) = %q, want %q", c.Spent, c.Limit, got, c.Out)
		}
	}
}

func TestBytesMatchesNumfmt(t *testing.T) {
	whole := regexp.MustCompile(`^-?[0-9]+$`)
	compared := 0
	for _, c := range loadVectors(t).Bytes {
		if !whole.MatchString(c.In) {
			continue
		}
		n, err := strconv.ParseInt(c.In, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		compared++
		if got := Bytes(n); got != c.Out {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, c.Out)
		}
	}
	if compared < 40 {
		t.Fatalf("only %d sizes were compared", compared)
	}
}

func TestAgeIsItsVectors(t *testing.T) {
	for _, c := range loadVectors(t).Age {
		if got := AgeSince(c.Ts, time.Unix(c.Now, 0)); got != c.Out {
			t.Errorf("AgeSince(%q) = %q, want %q", c.Ts, got, c.Out)
		}
	}
	r := New(false, func() time.Time { return time.Unix(1000, 0) })
	if got := r.Age("1970-01-01T00:15:00Z"); got != "1m" {
		t.Errorf("Renderer.Age = %q, want 1m", got)
	}
}

func TestTableMatchesTheHistoryPrintf(t *testing.T) {
	min := []int{16, 30, 14, 18, 6, 8, 8, 16, 0}
	rows := [][]string{
		{"TIME (UTC)", "REPO#ISSUE", "TRIGGER", "OUTCOME", "PR", "DURATION", "COST", "REVIEW", "MODELS"},
		{"2026-11-10 08:00", "o/r#12", "mention", "delivered", "#5", "4m12s", "$0.0061", "2/approved", "deepseek/flash"},
	}
	var want strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&want, "%-16s  %-30s  %-14s  %-18s  %-6s  %-8s  %-8s  %-16s  %s\n",
			row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7], row[8])
	}
	tbl := Table{Min: min}
	for _, row := range rows {
		tbl.Row(row...)
	}
	var got bytes.Buffer
	if err := tbl.Write(&got); err != nil {
		t.Fatal(err)
	}
	if got.String() != want.String() {
		t.Fatalf("table:\n%q\nhistory printf:\n%q", got.String(), want.String())
	}
}

func TestTableGrowsCountsCharactersAndTrims(t *testing.T) {
	tbl := Table{Indent: "  "}
	tbl.Row("ab", "x")
	tbl.Row("café", "y", "")
	tbl.Row("abcdef")
	var got bytes.Buffer
	if err := tbl.Write(&got); err != nil {
		t.Fatal(err)
	}
	want := "  ab      x\n  café    y\n  abcdef\n"
	if got.String() != want {
		t.Fatalf("got %q, want %q", got.String(), want)
	}
}

func TestColorPolicy(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name string
		env  map[string]string
		tty  bool
		want bool
	}{
		{"a terminal", nil, true, true},
		{"a pipe", nil, false, false},
		{"NO_COLOR", map[string]string{"NO_COLOR": "1"}, true, false},
		{"a dumb terminal", map[string]string{"TERM": "dumb"}, true, false},
		{"forced on", map[string]string{"ABOX_COLOR": "1"}, false, true},
		{"forced on beats NO_COLOR", map[string]string{"ABOX_COLOR": "always", "NO_COLOR": "1"}, false, true},
		{"forced off", map[string]string{"ABOX_COLOR": "never"}, true, false},
		{"forced off by 0", map[string]string{"ABOX_COLOR": "0"}, true, false},
	}
	for _, c := range cases {
		if got := ColorEnabled(env(c.env), c.tty); got != c.want {
			t.Errorf("%s: ColorEnabled = %v, want %v", c.name, got, c.want)
		}
	}
	off, on := New(false, nil), New(true, nil)
	if off.Bold("x") != "x" {
		t.Error("with colour off the text must be unchanged")
	}
	if on.Bold("x") != "\033[1mx\033[0m" {
		t.Errorf("bold = %q", on.Bold("x"))
	}
}

// The framework's stderr writer is shared: ssh's messages arrive from a copying goroutine while the command prints.
func TestSafeWriterIsSafeForConcurrentWriters(t *testing.T) {
	var buf bytes.Buffer
	w := NewSafeWriter(&buf)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if _, err := w.Write([]byte("a line from one writer\n")); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Count(buf.String(), "a line from one writer\n"), 8*200; got != want {
		t.Fatalf("%d intact lines of %d", got, want)
	}
}

func TestEscapeJSONOnlyTouchesDELAndTheC1Controls(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"a":"plain ünï ✓ \u0001"}`, `{"a":"plain ünï ✓ \u0001"}`},
		{"{\"a\":\"x\x7fy\"}", `{"a":"x\u007fy"}`},
		{"{\"a\":\"\u0080\u009d\u009f\"}", `{"a":"\u0080\u009d\u009f"}`},
		{"{\"a\":\"nbsp\u00a0 and \u00c2 and \u00a1\"}", "{\"a\":\"nbsp\u00a0 and \u00c2 and \u00a1\"}"},
		{"a\xc2", "a\xc2"},
		{"", ""},
	} {
		if got := string(EscapeJSON([]byte(c.in))); got != c.want {
			t.Errorf("EscapeJSON(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
