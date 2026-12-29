package apply

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A job works on the Box it belongs to: a clone's jobs see the clone's fields, never the original's.
func TestACloneJobsWorkOnTheClone(t *testing.T) {
	b := New(context.Background(), sys.Session{Getenv: func(string) string { return "" }}, box.Paths{Etc: "/a"}, false)
	c := b.Clone()
	c.P.Etc = "/b"
	if b.Config.Box != b || c.Config.Box != c || c.Units.Box != c || c.Creds.Box != c || c.Config.P.Etc != "/b" || b.Config.P.Etc != "/a" {
		t.Fatalf("the jobs do not work on their own Box: %q %q", b.Config.P.Etc, c.Config.P.Etc)
	}
}

// A clone shares nothing it points to: its store's paths and its catalog are its own.
func TestACloneSharesNoStoreOrCatalog(t *testing.T) {
	b := New(context.Background(), sys.Session{Getenv: func(string) string { return "" }}, box.Paths{Etc: "/a"}, false)
	if b.Store == nil || b.Cat == nil {
		t.Fatal("New gives a store and a catalog")
	}
	c := b.Clone()
	c.Store.Paths.Etc = "/b"
	c.Cat.Tree = "/other"
	if b.Store.Paths.Etc != "/a" || b.Cat.Tree == "/other" {
		t.Fatalf("the clone's change reached the original: %q %q", b.Store.Paths.Etc, b.Cat.Tree)
	}
}
