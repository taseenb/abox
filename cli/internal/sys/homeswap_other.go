//go:build !linux

package sys

import "errors"

// exchange: no exchange of two names outside Linux (SwapIn renames twice).
func (h *Home) exchange(a, b string) error {
	if _, _, _, ok := h.sameParent(a, b); !ok {
		return errors.ErrUnsupported
	}
	return errors.ErrUnsupported
}
