//go:build unix

package sys

import "syscall"

const xOK = 1

// Executable is `test -x PATH` (access(2)): mode bits alone miss root's pass and an unsearchable 0700 parent.
func Executable(path string) bool {
	return syscall.Access(path, xOK) == nil
}
