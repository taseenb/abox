package sys

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// OpenChangeFor reads changes' open one of a head: none is "", one opened is its URL, a host's error a Go value.
func TestTheRepoHostClientFindsAnOpenChange(t *testing.T) {
	fake := &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true}},
		SlugErrors: map[string]contracttest.FakeError{"o/slow": {Kind: "rate", Error: "the rate limit is spent", RetryAfter: 60}}}
	h := serveHost(t, fake)
	ctx := context.Background()
	if url, err := h.OpenChangeFor(ctx, "o/r", "abox/x"); err != nil || url != "" {
		t.Fatalf("before any draft: %q %v", url, err)
	}
	opened, err := h.OpenChange(ctx, "o/r", "abox/x", "main", "A title", "")
	if err != nil {
		t.Fatal(err)
	}
	if url, err := h.OpenChangeFor(ctx, "o/r", "abox/x"); err != nil || url != opened {
		t.Fatalf("after the draft: %q %v, want %q", url, err, opened)
	}
	if url, err := h.OpenChangeFor(ctx, "o/r", "abox/y"); err != nil || url != "" {
		t.Fatalf("another head: %q %v", url, err)
	}
	var he *RepoHostError
	if _, err := h.OpenChangeFor(ctx, "o/slow", "abox/x"); !errors.As(err, &he) || he.Kind != "rate" {
		t.Fatalf("a host's error: %#v", err)
	}
	if !slices.Contains(fake.Seen(), "GET /changes?head=abox%2Fx&slug=o%2Fr&state=open") {
		t.Errorf("asked: %q", fake.Seen())
	}
}
