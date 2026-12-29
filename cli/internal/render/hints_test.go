package render

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A prompt ending in a possible hint prefix ("pass s") is not held until the next write.
func TestHintWriterFlushesAHeldTailAfterAPause(t *testing.T) {
	var out lockedBuf
	h := NewHintWriter(&out, "abox ")
	defer h.Close()
	if _, err := h.Write([]byte("pass s")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if out.String() == "pass s" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("after 200 ms the writer holds %q", out.String())
}

// Only a tail at a word's start may begin a hint: a word that ends in s is written at once; a hint split across writes
// is still rewritten.
func TestHintWriterHoldsOnlyAWordsStart(t *testing.T) {
	var out lockedBuf
	h := NewHintWriter(&out, "abox -b box-1 ")
	defer h.Close()
	for _, part := range []string{"3 extensions", " added; run sudo", " abox ext status x; the dogs", "\n"} {
		if _, err := h.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
		switch got := out.String(); part {
		case "3 extensions":
			if got != "3 extensions" {
				t.Fatalf("a word's last s was held: %q", got)
			}
		case " added; run sudo":
			if got != "3 extensions added; run " {
				t.Fatalf("a hint's start was not held: %q", got)
			}
		}
	}
	if got := out.String(); got != "3 extensions added; run abox -b box-1 ext status x; the dogs\n" {
		t.Errorf("%q", got)
	}
}
