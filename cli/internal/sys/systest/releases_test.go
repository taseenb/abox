package systest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func TestTheFakeServesFilesAndRecordsWhatWasAsked(t *testing.T) {
	f := &FakeReleases{Files: map[string][]byte{"https://github.com/x/a": []byte("A")}}
	var buf bytes.Buffer
	if err := f.Fetch(context.Background(), "https://github.com/x/a", 10, &buf); err != nil || buf.String() != "A" {
		t.Fatalf("%q %v", buf.String(), err)
	}
	if err := f.Fetch(context.Background(), "https://github.com/x/missing", 10, &buf); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("%v", err)
	}
	if err := f.Fetch(context.Background(), "https://github.com/x/a", 0, &buf); err == nil {
		t.Fatal("the fake keeps the cap too")
	}
	if len(f.Fetched) != 3 {
		t.Fatalf("%v", f.Fetched)
	}
}

func TestTheFakeKnowsWhereLatestGoes(t *testing.T) {
	f := &FakeReleases{Redirects: map[string]string{"https://github.com/x/releases/latest": "https://github.com/x/releases/tag/v1.2.3"}}
	if got, err := f.Latest(context.Background(), "https://github.com/x/releases/latest"); err != nil || got != "https://github.com/x/releases/tag/v1.2.3" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := f.Latest(context.Background(), "https://github.com/x/nothing"); err == nil {
		t.Fatal("an unknown URL does not redirect")
	}
}

// The fake answers a missing file as the real one does: ErrReleaseNotFound.
func TestTheFakeAnswersNotFoundAsTheRealOneDoes(t *testing.T) {
	f := &FakeReleases{}
	if err := f.Fetch(context.Background(), "https://github.com/x/missing", 10, io.Discard); !errors.Is(err, sys.ErrReleaseNotFound) {
		t.Errorf("fake fetch: %v", err)
	}
	if _, err := f.Latest(context.Background(), "https://github.com/x/releases/latest"); !errors.Is(err, sys.ErrReleaseNotFound) {
		t.Errorf("fake latest: %v", err)
	}
}
