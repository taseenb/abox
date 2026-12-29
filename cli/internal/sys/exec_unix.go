//go:build unix

package sys

import (
	"os"
	"strings"
	"syscall"
)

type OSExecer struct{}

// Exec replaces the process with the whole environment, as if the command ran directly.
func (x OSExecer) Exec(program string, args []string) error { return x.ExecEnv(program, args, nil) }

func (OSExecer) ExecEnv(program string, args, extra []string) error {
	env := mergeEnv(os.Environ(), extra)
	path, err := lookPath(program, env)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{path}, args...), env)
}

func mergeEnv(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	keys := map[string]bool{}
	for _, kv := range extra {
		k, _, _ := strings.Cut(kv, "=")
		keys[k] = true
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		if k, _, _ := strings.Cut(kv, "="); !keys[k] {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}
