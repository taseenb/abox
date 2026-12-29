package sys

import (
	"context"
	"io"
	"strings"
)

// Accounts is the write side of the account database and the user manager (useradd, usermod, userdel, loginctl).
type Accounts struct {
	R Runner
}

func (a Accounts) Add(ctx context.Context, name, home, comment string, stderr io.Writer) bool {
	res, err := a.R.Run(ctx, Cmd{Name: "useradd", Args: []string{"--create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin",
		"--user-group", "--comment", comment, name}, Stdout: stderr, Stderr: stderr, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

// AddSystem is a system account with no home and no login.
func (a Accounts) AddSystem(ctx context.Context, name, comment string, stderr io.Writer) bool {
	res, err := a.R.Run(ctx, Cmd{Name: "useradd", Args: []string{"--system", "--no-create-home", "--home-dir", "/nonexistent",
		"--shell", "/usr/sbin/nologin", "--user-group", "--comment", comment, name}, Stdout: stderr, Stderr: stderr, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

// AddGroup is a system group.
func (a Accounts) AddGroup(ctx context.Context, name string, stderr io.Writer) bool {
	res, err := a.R.Run(ctx, Cmd{Name: "groupadd", Args: []string{"--system", name}, Stdout: stderr, Stderr: stderr, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

func (a Accounts) DeleteSystem(ctx context.Context, name string) (bool, string) {
	res, err := a.R.Run(ctx, Cmd{Name: "userdel", Args: []string{name}})
	out := strings.TrimRight(string(res.Stdout)+string(res.Stderr), "\n")
	return err == nil && res.OK(), out
}

func (a Accounts) DeleteGroup(ctx context.Context, name string) (bool, string) {
	res, err := a.R.Run(ctx, Cmd{Name: "groupdel", Args: []string{name}})
	out := strings.TrimRight(string(res.Stdout)+string(res.Stderr), "\n")
	return err == nil && res.OK(), out
}

func (a Accounts) ClearGroups(ctx context.Context, name string, stderr io.Writer) bool {
	res, err := a.R.Run(ctx, Cmd{Name: "usermod", Args: []string{"-G", "", name}, Stdout: stderr, Stderr: stderr, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

func (a Accounts) Linger(ctx context.Context, name string, on bool) bool {
	verb := "disable-linger"
	if on {
		verb = "enable-linger"
	}
	res, err := a.R.Run(ctx, Cmd{Name: "loginctl", Args: []string{verb, name}, Quiet: true, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

func (a Accounts) UID(ctx context.Context, name string) string {
	res, err := a.R.Run(ctx, Cmd{Name: "id", Args: []string{"-u", name}})
	if err != nil || !res.OK() {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func (a Accounts) Delete(ctx context.Context, name string) (bool, string) {
	res, err := a.R.Run(ctx, Cmd{Name: "userdel", Args: []string{"--remove", name}})
	out := strings.TrimRight(string(res.Stdout)+string(res.Stderr), "\n")
	return err == nil && res.OK(), out
}
