package render

import (
	"bytes"
	"io"
	"sync"
	"time"
)

// hintFlushAfter: a held tail is written after this pause (a prompt like "pass s" needs no newline).
const hintFlushAfter = 100 * time.Millisecond

// BoxHint is the shape of every hint the box prints: `sudo abox VERB`, runnable on the box only.
const BoxHint = "sudo abox "

// ClientHint is what a box hint becomes on this machine: `abox VERB` for the default box, `abox -b BOX VERB` otherwise.
func ClientHint(box string, isDefault bool) string {
	if isDefault {
		return "abox "
	}
	return "abox -b " + box + " "
}

// HintWriter relays the box's human output, rewriting each word-initial `sudo abox ` into the client's form. Nothing
// else changes; a tail that may start a split hint is held until the next write, Close, or hintFlushAfter.
type HintWriter struct {
	mu      sync.Mutex
	timer   *time.Timer
	w       io.Writer
	to      []byte
	pending []byte
	prev    byte // the last byte written out, for the word boundary across writes
}

func NewHintWriter(w io.Writer, to string) *HintWriter { return &HintWriter{w: w, to: []byte(to)} }

func (h *HintWriter) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopTimer()
	h.pending = append(h.pending, p...)
	keep := partialHint(h.pending, h.prev)
	if err := h.emit(h.pending[:len(h.pending)-keep]); err != nil {
		return 0, err
	}
	h.pending = append(h.pending[:0], h.pending[len(h.pending)-keep:]...)
	if len(h.pending) > 0 {
		h.timer = time.AfterFunc(hintFlushAfter, h.flushHeld)
	}
	return len(p), nil
}

// flushHeld writes a tail no write followed; a stale timer finds nothing held.
func (h *HintWriter) flushHeld() {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.emit(h.pending)
	h.pending = h.pending[:0]
}

func (h *HintWriter) stopTimer() {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
}

// Close writes out what is held back and stops the flush timer.
func (h *HintWriter) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopTimer()
	err := h.emit(h.pending)
	h.pending = nil
	return err
}

func (h *HintWriter) emit(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, 0, len(b))
	prev := h.prev
	for i := 0; i < len(b); {
		if bytes.HasPrefix(b[i:], []byte(BoxHint)) && !wordByte(prev) {
			out = append(out, h.to...)
			i += len(BoxHint)
			prev = ' '
			continue
		}
		out = append(out, b[i])
		prev = b[i]
		i++
	}
	h.prev = prev
	_, err := h.w.Write(out)
	return err
}

// partialHint: how many trailing bytes of b may start a hint (a proper prefix at a word's start: the byte before it,
// or prev before b, is no word's).
func partialHint(b []byte, prev byte) int {
	for k := len(BoxHint) - 1; k > 0; k-- {
		if len(b) >= k && bytes.Equal(b[len(b)-k:], []byte(BoxHint[:k])) {
			before := prev
			if len(b) > k {
				before = b[len(b)-k-1]
			}
			if wordByte(before) {
				return 0
			}
			return k
		}
	}
	return 0
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '/'
}
