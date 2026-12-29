package mask

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// generated from runner/src/mask.ts and read by the runner's test too: both maskers give the same text
type vector struct {
	Name string   `json:"name"`
	In   []string `json:"in"`
	Out  string   `json:"out"`
}

func vectors(t *testing.T) []vector {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "mask-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []vector `json:"vectors"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) < 100 {
		t.Fatalf("only %d vectors", len(file.Vectors))
	}
	return file.Vectors
}

func TestTextAnswersEverySharedVectorAsTheRunnerDoes(t *testing.T) {
	for _, v := range vectors(t) {
		if got := Text(strings.Join(v.In, "")); got != v.Out {
			t.Errorf("%s:\n got %q\nwant %q", v.Name, got, v.Out)
		}
	}
}

func TestMaskingAMaskedTextChangesNothing(t *testing.T) {
	for _, v := range vectors(t) {
		if got := Text(v.Out); got != v.Out {
			t.Errorf("%s: masked again:\n got %q\nwant %q", v.Name, got, v.Out)
		}
	}
}

func TestTheMarkerIsTheRunnersMarker(t *testing.T) {
	if Masked != "[MASKED]" {
		t.Fatalf("Masked = %q", Masked)
	}
}

// Hostile inputs must not make the masker slow. Measured as growth, not against a clock: sixteen times the text may
// take about sixteen times as long, never 256. The race detector is ~15x slower: tests/go.test.sh reruns this without
// it.
func TestHostileTextIsMaskedInTimeThatDoesNotGrowWithTheSquareOfItsLength(t *testing.T) {
	if raceDetector {
		t.Skip("timed without the race detector (tests/go.test.sh runs it again so)")
	}
	hostile := []struct {
		name, unit string
		count      int
		tail       string
	}{
		{"dotted words", "a.", 32000, ""},
		{"hyphenated words", "a-", 32000, ""},
		{"flags", "--a", 21000, ""},
		{"JWT starts", "eyJ-", 16000, ""},
		{"scheme characters", "a.", 30000, "://x:y@h"},
		{"assignments inside assignments", "a=", 32000, ""},
		{"sensitive assignments inside each other", "password=", 7000, ""},
		{"colons", "a:", 32000, ""},
		{"unquoted keys with values", "a: b ", 12000, ""},
		{"line numbers", "1:", 30000, ""},
		{"quoted entries", `"a":`, 14000, ""},
		{"unclosed brackets", `"password": [`, 4000, ""},
		{"names before a digit", "9token", 10000, ""},
		{"long names", strings.Repeat("a", 200) + " ", 320, ""},
		{"sk- after a letter", "ask-", 4000, ""},
		{"long names before an equals sign", strings.Repeat("a", 200) + "=", 320, ""},
		{"long names before a colon", strings.Repeat("a", 200) + ":", 320, ""},
		{"long flag names", "a--" + strings.Repeat("a", 200) + " ", 320, ""},
	}
	fastest := func(text string, runs int) time.Duration {
		var best time.Duration
		for i := 0; i < runs; i++ {
			started := time.Now()
			Text(text)
			if took := time.Since(started); i == 0 || took < best {
				best = took
			}
		}
		return best
	}
	// re-measured up to three times (a loaded machine pauses); 16 KiB within 50 ms: the helper masks 500 in 30 s
	const window, windowBound = 16 << 10, 50 * time.Millisecond
	for _, h := range hostile {
		var part, whole, windowed time.Duration
		for try := 0; try < 3; try++ {
			part = fastest(strings.Repeat(h.unit, h.count/16)+h.tail, 3)
			whole = fastest(strings.Repeat(h.unit, h.count)+h.tail, 2)
			windowed = fastest((strings.Repeat(h.unit, window/len(h.unit)+1) + h.tail)[:window], 3)
			if whole <= 32*part+5*time.Millisecond && windowed <= windowBound {
				break
			}
			if try == 2 {
				t.Errorf("%s: %v for %d bytes, %v for a sixteenth of them, %v for 16 KiB (three times)", h.name, whole,
					h.count*len(h.unit)+len(h.tail), part, windowed)
			}
		}
	}
}
