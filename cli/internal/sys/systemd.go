package sys

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SystemdRetryWait is how long SystemdVersion waits before it asks systemctl a second time.
const SystemdRetryWait = 500 * time.Millisecond

// SystemdVersion asks `systemctl --version` for systemd's version, once more after SystemdRetryWait when the command
// fails. A second failure, or an answer that is not systemd's, is the error: nothing is built on a guessed version.
func SystemdVersion(ctx context.Context, r Runner) (int, error) {
	if r == nil {
		return 0, systemdVersionError("abox has no way to run it")
	}
	c := Cmd{Name: "systemctl", Args: []string{"--version"}, Timeout: TimeoutSystemctl}
	var why string
	for try := 0; try < 2; try++ {
		if try > 0 {
			t := time.NewTimer(SystemdRetryWait)
			select {
			case <-ctx.Done():
				t.Stop()
				return 0, fmt.Errorf("%w: %w", systemdVersionError(why), ctx.Err())
			case <-t.C:
			}
		}
		res, err := r.Run(ctx, c)
		switch {
		case err != nil:
			why = err.Error()
		case !res.OK():
			why = failedRun(res)
		default:
			if v := SystemdVersionOf(string(res.Stdout)); v > 0 {
				return v, nil
			}
			line, _, _ := strings.Cut(string(res.Stdout), "\n")
			return 0, systemdVersionError(fmt.Sprintf("its answer %q is not systemd's", strings.TrimSpace(line)))
		}
	}
	return 0, systemdVersionError(why)
}

func systemdVersionError(why string) error {
	return errors.New("abox cannot read the systemd version from `systemctl --version`: " + why +
		". abox needs it to build the sandbox of an extension. Run `systemctl --version` to check that systemd runs " +
		"on this machine")
}

func failedRun(res Result) string {
	what := "it exited with code " + strconv.Itoa(res.ExitCode)
	if res.Signal != "" {
		what = "it was stopped by signal " + res.Signal
	}
	if msg := strings.TrimSpace(string(res.Stderr)); msg != "" {
		line, _, _ := strings.Cut(msg, "\n")
		what += " (" + line + ")"
	}
	return what
}

// SystemdVersionOf reads `systemctl --version`'s first line ("systemd 255 (...)"): 0 when not systemd's.
func SystemdVersionOf(out string) int {
	line, _, _ := strings.Cut(out, "\n")
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "systemd" {
		return 0
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 {
		return 0
	}
	return n
}
