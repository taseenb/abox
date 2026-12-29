package sudoagent

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// The passwords live in one small fixed region outside the Go heap: mapped once, locked so the system does not write
// it to swap, and kept out of a core file on Linux (lockMem). A fixed region, not mlockall, so the Go runtime's own
// mappings stay unlocked. The lock is best effort: a refused lock (RLIMIT_MEMLOCK) does not stop remembering.

// arenaSlots is how many passwords the agent holds at once; each slot holds one password of up to MaxPassword bytes.
const arenaSlots = 16

var errFull = fmt.Errorf("the sudo agent already holds %d passwords. Run abox lock to forget them", arenaSlots)

type arena struct {
	mem    []byte
	used   [arenaSlots]bool
	locked bool
}

func newArena() (*arena, error) {
	mem, err := unix.Mmap(-1, 0, arenaSlots*MaxPassword, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
	if err != nil {
		return nil, fmt.Errorf("the sudo agent cannot reserve its memory: %w", err)
	}
	return &arena{mem: mem, locked: lockMem(mem)}, nil
}

func (a *arena) slot(i int) []byte { return a.mem[i*MaxPassword : (i+1)*MaxPassword] }

// put copies pw into slot i (-1: a free one) and returns the slot used.
func (a *arena) put(i int, pw []byte) (int, error) {
	if a.mem == nil {
		return -1, errors.New("the sudo agent is stopping")
	}
	if len(pw) > MaxPassword {
		return -1, errors.New("the password is too long")
	}
	if i < 0 {
		for j, u := range a.used {
			if !u {
				i = j
				break
			}
		}
		if i < 0 {
			return -1, errFull
		}
	}
	s := a.slot(i)
	wipe(s)
	copy(s, pw)
	a.used[i] = true
	return i, nil
}

// get is slot i's first n bytes, in the arena itself (never a copy).
func (a *arena) get(i, n int) []byte { return a.slot(i)[:n] }

// free wipes slot i and makes it free.
func (a *arena) free(i int) {
	wipe(a.slot(i))
	a.used[i] = false
}

// close wipes the whole region and gives it back.
func (a *arena) close() {
	if a.mem == nil {
		return
	}
	wipe(a.mem)
	a.used = [arenaSlots]bool{}
	if a.locked {
		_ = unix.Munlock(a.mem)
	}
	_ = unix.Munmap(a.mem)
	a.mem = nil
}
