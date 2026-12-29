package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A second open of a folder another open is preparing is refused, naming the wait and the command again;
// nothing is cloned under it. The lock is released when the prepare ends.
func TestASecondOpenOfTheSameFolderIsRefused(t *testing.T) {
	w := newSessionWorld(t)
	inner := sessionRigOf
	var locked []string
	held := false
	sessionRigOf = func(ctx context.Context, d Deps) (sessionRig, error) {
		r, err := inner(ctx, d)
		r.Lock = func(folder string) (func(), bool, error) {
			locked = append(locked, folder)
			return func() { held = false }, !held, nil
		}
		return r, err
	}
	held = true
	_, err := PrepareSession(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api", Verb: "opencode"})
	if KindOf(err) != KindRefused || err.Error() != "Another abox opencode is cloning acme/api. Wait for it, then run abox opencode acme/api again" {
		t.Fatalf("a held folder: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(w.work, "acme__api")); !os.IsNotExist(statErr) {
		t.Fatalf("cloned under another's lock: %v", statErr)
	}
	held = false
	if _, err := PrepareSession(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api", Verb: "opencode"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(locked, []string{"acme__api", "acme__api"}) || held {
		t.Fatalf("the locks: %q (held %v)", locked, held)
	}
}

// The box's lock is a file per folder in the box's state folder: one holder at a time, free again once released.
func TestTheBoxsFolderLock(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	lock := folderLock(d)
	release, held, err := lock("project.shop")
	if err != nil || !held {
		t.Fatalf("the first: %v %v", held, err)
	}
	if _, again, err := lock("project.shop"); err != nil || again {
		t.Fatalf("a second holder: %v %v", again, err)
	}
	if r, other, err := lock("acme__web"); err != nil || !other {
		t.Fatalf("another folder: %v %v", other, err)
	} else {
		r()
	}
	release()
	if r, again, err := lock("project.shop"); err != nil || !again {
		t.Fatalf("after the release: %v %v", again, err)
	} else {
		r()
	}
}

// A clone stopped half way (Ctrl-C cancels the context; the runner ends git's group) leaves no folder, so the next
// open clones again; the clone's wait is said first.
func TestAStoppedCloneLeavesNoFolder(t *testing.T) {
	w := newSessionWorld(t)
	inner := sessionRigOf
	ctx, cancel := context.WithCancel(context.Background())
	sessionRigOf = func(ctx context.Context, d Deps) (sessionRig, error) {
		r, err := inner(ctx, d)
		run := r.Run
		r.Run = func(ctx context.Context, dir string, stdin []byte, args ...string) (string, string, error) {
			if slices.Contains(args, "clone") {
				_ = os.MkdirAll(filepath.Join(dir, "acme__api", ".git"), 0o750) // half a clone
				cancel()
				return "", "", errors.New("git: stopped: context canceled")
			}
			return run(ctx, dir, stdin, args...)
		}
		return r, err
	}
	var said []string
	w.d.Wait = func(words string) func() { said = append(said, words); return func() {} }
	_, err := PrepareSession(ctx, w.d, SessionPrepareArgs{Unit: "acme/api", Verb: "opencode"})
	if err == nil || !strings.Contains(err.Error(), "cannot clone acme/api through the gateway") {
		t.Fatalf("a stopped clone: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(w.work, "acme__api")); !os.IsNotExist(statErr) {
		t.Fatalf("half a clone was left: %v", statErr)
	}
	if !slices.Equal(said, []string{"Cloning acme/api through the gateway (first open)…"}) {
		t.Fatalf("the wait: %q", said)
	}
	sessionRigOf = inner
	res, err := PrepareSession(context.Background(), w.d, SessionPrepareArgs{Unit: "acme/api"})
	if err != nil || len(res.Folders) != 1 || !res.Folders[0].Made {
		t.Fatalf("the next open: %+v %v", res, err)
	}
}

// No deployed configuration is said as such (ConfigAt's ok, not an empty configuration's units).
func TestNoDeployedConfigurationIsSaid(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	const want = "the box has no deployed configuration. Run sudo abox config sync to deploy it"
	if _, err := PrepareSession(context.Background(), d, SessionPrepareArgs{Unit: "acme/web"}); KindOf(err) != KindRefused || err.Error() != want {
		t.Errorf("the prepare: %v", err)
	}
	if _, err := pushUnit(d, ""); KindOf(err) != KindRefused || err.Error() != want {
		t.Errorf("the push: %v", err)
	}
}
