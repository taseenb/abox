//go:build linux

package sys

import (
	"errors"

	"golang.org/x/sys/unix"
)

// exchange swaps a and b, two names in one folder of the home, at once (renameat2's RENAME_EXCHANGE on the folder
// opened through the home's root, neither name followed); errors.ErrUnsupported where the file system cannot.
func (h *Home) exchange(a, b string) error {
	dir, na, nb, ok := h.sameParent(a, b)
	if !ok {
		return errors.ErrUnsupported
	}
	d, err := h.root.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	raw, err := d.SyscallConn()
	if err != nil {
		return err
	}
	var xerr error
	if err := raw.Control(func(fd uintptr) { xerr = unix.Renameat2(int(fd), na, int(fd), nb, unix.RENAME_EXCHANGE) }); err != nil {
		return err
	}
	if errors.Is(xerr, unix.ENOSYS) || errors.Is(xerr, unix.EINVAL) {
		return errors.ErrUnsupported
	}
	return xerr
}
