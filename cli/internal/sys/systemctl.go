package sys

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// ErrUnitAbsent: systemctl found no such unit (exit 5, "not loaded", or a unit file that "does not exist").
var ErrUnitAbsent = errors.New("unit not loaded")

// systemctlBound and systemctlJobBound are variables for the tests alone.
var (
	systemctlBound    = TimeoutSystemctl
	systemctlJobBound = TimeoutSystemctlJob
)

// jobVerbs wait for systemd's job (and --now with enable or disable).
var jobVerbs = []string{"start", "stop", "restart", "reload", "try-restart", "reload-or-restart", "try-reload-or-restart"}

func systemctlCmd(args []string) Cmd {
	bound := systemctlBound
	for _, a := range args {
		if a == "--now" || slices.Contains(jobVerbs, a) {
			bound = systemctlJobBound
			break
		}
	}
	return Cmd{Name: "systemctl", Args: args, Timeout: bound}
}

// Systemctl is abox's one way to call systemctl: bounded, nil on exit 0, else an error with stderr's first line;
// ErrUnitAbsent when the unit is not there. Callers decide: daemon-reload, enable and start fail their step; stop,
// disable --now and try-restart warn (SystemctlWarn); reset-failed is ignored.
func Systemctl(ctx context.Context, r Runner, args ...string) error {
	call := "systemctl " + strings.Join(args, " ")
	res, err := r.Run(ctx, systemctlCmd(args))
	if err != nil {
		return fmt.Errorf("%s: %w", call, err)
	}
	if res.OK() {
		return nil
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
	why := fmt.Sprintf("exit %d", res.ExitCode)
	if res.Signal != "" {
		why = "killed by " + res.Signal
	}
	if line != "" {
		why = line
	}
	if res.ExitCode == 5 || strings.Contains(line, "not loaded") || strings.Contains(line, "does not exist") {
		return fmt.Errorf("%s: %s: %w", call, why, ErrUnitAbsent)
	}
	return fmt.Errorf("%s: %s", call, why)
}

// SystemctlWarn runs a call whose failure leaves the box usable: a failure is a warning, an absent unit none.
func SystemctlWarn(ctx context.Context, r Runner, warn func(format string, args ...any), args ...string) {
	if err := Systemctl(ctx, r, args...); err != nil && !errors.Is(err, ErrUnitAbsent) {
		warn("%v", err)
	}
}

// SystemctlWord: systemctl's first line for verb unit (the word, not the exit status, answers); "" when it cannot run.
func SystemctlWord(ctx context.Context, r Runner, verb, unit string) string {
	res, err := r.Run(ctx, systemctlCmd([]string{verb, unit}))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(res.Stdout), "\n")
	return strings.TrimSpace(line)
}

// UnitState is a unit's ActiveState ("inactive" when none) and UnitFileState ("unknown" when none).
type UnitState struct{ Active, Enabled string }

// IsActive: the unit is up, as `systemctl is-active` answers it.
func (u UnitState) IsActive() bool {
	return u.Active == "active" || u.Active == "reloading" || u.Active == "refreshing"
}

// UnitProps asks systemd once for unit's props (`systemctl show`, timestamps in UTC): each by its name; nil when
// systemctl cannot answer.
func UnitProps(ctx context.Context, r Runner, unit string, props ...string) map[string]string {
	args := []string{"show", "--timestamp=utc"}
	for _, p := range props {
		args = append(args, "-p", p)
	}
	res, err := r.Run(ctx, systemctlCmd(append(args, unit)))
	if err != nil || !res.OK() {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[key] = value
		}
	}
	return out
}

// UnitMemory: the memory unit's processes use now, as systemd counts it (MemoryCurrent); 0 when it is
// not set (the unit is down, or its memory not accounted), not known, or systemctl cannot answer.
func UnitMemory(ctx context.Context, r Runner, unit string) uint64 {
	n, err := strconv.ParseUint(UnitProps(ctx, r, unit, "MemoryCurrent")["MemoryCurrent"], 10, 64)
	if err != nil || n >= math.MaxInt64 {
		return 0
	}
	return n
}

// UnitStates asks systemd once for each unit's state (`systemctl show`, its blocks in the order asked).
func UnitStates(ctx context.Context, r Runner, units ...string) []UnitState {
	out := make([]UnitState, len(units))
	var blocks []string
	if len(units) > 0 {
		args := append([]string{"show", "-p", "ActiveState", "-p", "UnitFileState"}, units...)
		if res, err := r.Run(ctx, systemctlCmd(args)); err == nil {
			blocks = strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n\n")
		}
	}
	for i := range out {
		if i < len(blocks) {
			for _, line := range strings.Split(blocks[i], "\n") {
				key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
				switch key {
				case "ActiveState":
					out[i].Active = value
				case "UnitFileState":
					out[i].Enabled = value
				}
			}
		}
		if out[i].Active == "" {
			out[i].Active = "inactive"
		}
		if out[i].Enabled == "" {
			out[i].Enabled = "unknown"
		}
	}
	return out
}
