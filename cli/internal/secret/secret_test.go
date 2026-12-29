package secret

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const value = "ghp_SuperSecretToken123"

type exported struct{ Token Secret }
type unexported struct{ token Secret }
type nested struct {
	Name  string
	Inner unexported
	List  []Secret
	Map   map[string]Secret
	Ptr   *Secret
}

func TestNoFormattingVerbPrintsTheValue(t *testing.T) {
	s := FromString(value)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T", "%p", "%10s", "%-10v"} {
		if got := fmt.Sprintf(verb, s); strings.Contains(got, value) || strings.Contains(got, "ghp_") {
			t.Errorf("%s printed part of the secret: %q", verb, got)
		}
	}
	if fmt.Sprintf("%v", s) != redacted || fmt.Sprint(s) != redacted || s.String() != redacted {
		t.Error("the verbs print [redacted]")
	}
	if fmt.Sprintf("%v", &s) != redacted {
		t.Errorf("a pointer to a secret printed %q", fmt.Sprintf("%v", &s))
	}
}

// fmt prints unexported fields by reflection: the bytes must not be reachable that way.
func TestAnUnexportedFieldDoesNotLeakThroughReflection(t *testing.T) {
	s := FromString(value)
	in := nested{Name: "x", Inner: unexported{token: s}, List: []Secret{s}, Map: map[string]Secret{"k": s}, Ptr: &s}
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		out := fmt.Sprintf(verb, in) + fmt.Sprintf(verb, unexported{token: s}) + fmt.Sprintf(verb, exported{Token: s})
		for _, leak := range []string{value, "ghp_", "103 104 112"} { // the text and the decimal bytes
			if strings.Contains(out, leak) {
				t.Errorf("%s leaked %q: %s", verb, leak, out)
			}
		}
	}
	if got := fmt.Sprintf("%+v", exported{Token: s}); got != "{Token:[redacted]}" {
		t.Errorf("an exported field is printed through Format: %q", got)
	}
}

func TestEncodersRefuse(t *testing.T) {
	s := FromString(value)
	if b, err := json.Marshal(exported{Token: s}); err == nil || bytes.Contains(b, []byte(value)) {
		t.Fatalf("JSON must refuse: %q %v", b, err)
	}
	if _, err := json.Marshal(map[string]Secret{"k": s}); err == nil {
		t.Fatal("JSON must refuse inside a map")
	}
	if _, err := s.MarshalText(); err == nil {
		t.Fatal("text encoding must refuse")
	}
}

func TestStructuredLogsAreRedacted(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("sealed", "token", FromString(value))
	if strings.Contains(buf.String(), value) || !strings.Contains(buf.String(), redacted) {
		t.Fatalf("log line: %s", buf.String())
	}
}

func TestRevealReaderAndDestroy(t *testing.T) {
	s := FromString(value)
	if string(s.Reveal()) != value || s.Len() != len(value) || s.IsEmpty() {
		t.Fatal("Reveal returns the bytes")
	}
	var got bytes.Buffer
	if _, err := got.ReadFrom(s.Reader()); err != nil || got.String() != value {
		t.Fatalf("Reader: %q %v", got.String(), err)
	}
	backing := s.Reveal()
	s.Destroy()
	for _, b := range backing {
		if b != 0 {
			t.Fatal("Destroy must zero the bytes")
		}
	}
}

func TestNewCopies(t *testing.T) {
	src := []byte(value)
	s := New(src)
	Wipe(src)
	if string(s.Reveal()) != value {
		t.Fatal("New must copy its input")
	}
}

func TestZeroValueIsEmptyAndSafe(t *testing.T) {
	var s Secret
	if !s.IsEmpty() || s.Len() != 0 || s.Reveal() != nil || fmt.Sprintf("%v", s) != redacted {
		t.Fatal("the zero Secret is an empty secret")
	}
	s.Destroy()
}

func TestFromReaderTrimsTheNewlineAndHonoursTheLimit(t *testing.T) {
	s, err := FromReader(strings.NewReader(value+"\r\n"), 100)
	if err != nil || string(s.Reveal()) != value {
		t.Fatalf("%q %v", s.Reveal(), err)
	}
	if _, err := FromReader(strings.NewReader(strings.Repeat("x", 101)), 100); !errors.Is(err, ErrTooLong) {
		t.Fatalf("over the limit: %v", err)
	}
	if s, err := FromReader(strings.NewReader(strings.Repeat("x", 100)), 100); err != nil || s.Len() != 100 {
		t.Fatalf("at the limit: %v", err)
	}
}

func TestScrub(t *testing.T) {
	s := FromString("k-123")
	if got := s.Scrub("bad key k-123, again k-123."); got != "bad key ***, again ***." {
		t.Errorf("%q", got)
	}
	if got := (Secret{}).Scrub("nothing k-123"); got != "nothing k-123" {
		t.Errorf("an empty secret scrubs nothing: %q", got)
	}
}

func TestJoinPrefixesWithoutChangingTheSecret(t *testing.T) {
	s := FromString("key")
	j := Join("app_id=1\n", s)
	if string(j.Reveal()) != "app_id=1\nkey" || string(s.Reveal()) != "key" {
		t.Fatalf("%q %q", j.Reveal(), s.Reveal())
	}
	j.Destroy()
	if string(s.Reveal()) != "key" {
		t.Fatal("destroying the join destroyed the original")
	}
	if string(Join("x", Secret{}).Reveal()) != "x" {
		t.Fatal("an empty secret")
	}
}

func TestTrimNewlinesDropsOnlyTheTrailingLineEnds(t *testing.T) {
	for in, want := range map[string]string{"ghp_x\n": "ghp_x", "a\r\n\n": "a", "app_id=1\npem\n": "app_id=1\npem", "x": "x", "\n": ""} {
		if got := string(FromString(in).TrimNewlines().Reveal()); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
