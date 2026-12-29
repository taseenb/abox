package remote

import (
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys/sudoagent"
)

// A Keeper remembers a sudo password typed at this machine past one command: the sudo agent. An Executor
// without one keeps a password for its process only (tests, and `ABOX_SUDO_REMEMBER=0`).
type Keeper interface {
	Recall(box Box) (secret.Secret, bool)
	// Remember's error is why the password is not remembered as set (a limit that does not parse): said once.
	Remember(box Box, pw secret.Secret) error
	Forget(box Box)
}

// DefaultRemember is how long a typed sudo password is remembered when nothing says otherwise.
const DefaultRemember = 48 * time.Hour

// ParseRemember reads a sudo_remember value: 0 (only for the command), or a Go duration from 1m to sudoagent.MaxTTL;
// empty is the default.
func ParseRemember(value string) (time.Duration, error) {
	if value == "" {
		return DefaultRemember, nil
	}
	if value == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 || (d > 0 && d < time.Minute) || d > sudoagent.MaxTTL {
		return 0, fmt.Errorf("%q is not a valid time to remember the sudo password. Use a duration from 1m to %dh, such as 48h, 12h or 30m. Use 0 to remember it only for the current command", value, int(sudoagent.MaxTTL/time.Hour))
	}
	return d, nil
}

// RememberFor is the limit in force and where it comes from: ABOX_SUDO_REMEMBER, else the registry's sudo_remember,
// else the default. A value that does not parse remembers nothing (0), with the reason: a mistyped "off" stays off.
func RememberFor(getenv func(string) string, res *Resolver) (limit time.Duration, from string, problem error) {
	if v := getenv("ABOX_SUDO_REMEMBER"); v != "" {
		d, err := ParseRemember(v)
		if err != nil {
			return 0, "ABOX_SUDO_REMEMBER is not valid", fmt.Errorf("ABOX_SUDO_REMEMBER: %w", err)
		}
		return d, "ABOX_SUDO_REMEMBER", nil
	}
	if res != nil {
		if reg, err := res.Registry(); err == nil && reg.SudoRemember() != "" {
			d, err := ParseRemember(reg.SudoRemember())
			if err != nil {
				return 0, "sudo_remember is not valid", fmt.Errorf("sudo_remember in %s: %w", reg.Path(), err)
			}
			return d, "sudo_remember in " + reg.Path(), nil
		}
	}
	return DefaultRemember, "the default", nil
}

// SudoAgent is the agent of this user's control directory.
func SudoAgent(getenv func(string) string) sudoagent.Agent {
	dir, _ := SocketPath(getenv, "")
	return sudoagent.Agent{Dir: dir}
}

// AgentKeeper keeps passwords in the sudo agent for the limit in force when each is remembered.
type AgentKeeper struct {
	Agent sudoagent.Agent
	Limit func() (time.Duration, error)
}

func NewAgentKeeper(getenv func(string) string, res *Resolver) AgentKeeper {
	return AgentKeeper{Agent: SudoAgent(getenv), Limit: func() (time.Duration, error) {
		d, _, problem := RememberFor(getenv, res)
		return d, problem
	}}
}

func (k AgentKeeper) Recall(box Box) (secret.Secret, bool) {
	pw, err := k.Agent.Get(box.Name, box.Dest)
	if err != nil {
		return secret.Secret{}, false
	}
	return pw, true
}

// Remember never fails a command: an agent that cannot start costs the remembering, nothing else. Its error is a
// limit that does not parse (nothing is remembered then).
func (k AgentKeeper) Remember(box Box, pw secret.Secret) error {
	limit, problem := k.Limit()
	if limit > 0 {
		_ = k.Agent.Put(box.Name, box.Dest, pw, limit)
	}
	return problem
}

func (k AgentKeeper) Forget(box Box) { _, _ = k.Agent.Forget(box.Name) }
