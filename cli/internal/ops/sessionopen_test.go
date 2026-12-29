package ops

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// abox session open's folder: no identity is fine for a folder already cloned; a clone still to make needs it.
func TestPrepareSessionNeedsTheIdentityOnlyToClone(t *testing.T) {
	w := newSessionWorld(t)
	ctx := context.Background()
	writeFile(t, w.global, "")
	_, err := PrepareSession(ctx, w.d, SessionPrepareArgs{Unit: "acme/api"})
	if KindOf(err) != KindRefused || !errors.Is(err, ErrNoIdentity) || err.Error() != "acme/api is not cloned yet, and its first open needs your git name and email. "+
		"Run abox from your own computer, where git config holds them" {
		t.Fatalf("a first open without the identity: %v", err)
	}
	writeFile(t, w.global, "[user]\n\tname = Ada\n\temail = ada@example.test\n")
	w.prepare(t, "acme/api")
	writeFile(t, w.global, "")
	res, err := PrepareSession(ctx, w.d, SessionPrepareArgs{Unit: "ACME/api"})
	if err != nil || res.Unit != "acme/api" || res.Folder != filepath.Join(w.work, "acme__api") || res.Folders[0].Made {
		t.Fatalf("an opened folder without the identity: %+v %v", res, err)
	}
}
