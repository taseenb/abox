package repoflow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// FixIDs fixes each id of the repo host's people to the account that its handle names now: SOURCE:HANDLE#ACCOUNT. When
// the host can't tell, nobody is added. Another source's id is kept as given.
func FixIDs(ctx context.Context, f sys.FS, p box.Paths, ids []string) ([]string, error) {
	h, err := apply.RepoHostOf(f, p)
	if err != nil {
		return nil, fmt.Errorf("nobody was added, because abox can't check the account: %w", err)
	}
	out := slices.Clone(ids)
	for i, id := range ids {
		name, given := box.PersonAccount(id)
		source, handle, _ := strings.Cut(name, ":")
		if source != h.Provider || !box.ValidPersonID(id) {
			continue
		}
		account, err := h.Account(ctx, handle)
		if err != nil {
			return nil, fmt.Errorf("nobody was added, because abox can't check the account of %s: %s", name, sys.RepoHostWords(err))
		}
		if given != "" && given != account {
			return nil, fmt.Errorf("%s is account %s, not %s.", name, account, given)
		}
		out[i] = name + "#" + account
	}
	return out, nil
}

// IDWords: an id as the list shows it: the name, and whether it is fixed to an account.
func IDWords(id string) string {
	name, account := box.PersonAccount(id)
	if account == "" {
		return name + " (no account number)"
	}
	return name + " (account " + account + ")"
}
