//go:build !linux

package sys

import (
	"errors"
	"io"
)

// OSPeerUnit is Linux's alone: a box is Linux.
func OSPeerUnit(io.Reader) (string, error) {
	return "", errors.New("the peer of a socket is read on Linux only")
}
