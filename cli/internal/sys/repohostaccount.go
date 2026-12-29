package sys

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/taseenb/abox/cli/internal/box"
)

// ErrNoAccountRead: the host answered 404 to account (a provider without it).
var ErrNoAccountRead = errors.New("the repo host extension can't tell a person's account. Update the extension")

// Account asks GET /account?handle=HANDLE: the account that the handle names now.
func (h *RepoHost) Account(ctx context.Context, handle string) (string, error) {
	var out struct {
		Account string `json:"account"`
	}
	if err := h.get(ctx, "account", "/account", url.Values{"handle": {handle}}, h.Timeout, &out); err != nil {
		var e *RepoHostError
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			return "", ErrNoAccountRead
		}
		return "", err
	}
	if !box.ValidAccount(out.Account) {
		return "", h.notOurs("account", "it names no account")
	}
	return out.Account, nil
}
