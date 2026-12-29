// Package flow holds how a flow ends (a usage error, an exit code), below the framework.
package flow

import (
	"errors"
	"fmt"
	"strings"
)

type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func Usagef(format string, args ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, args...)}
}

type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error { return e.Err }

func Exit(code int) error {
	return &ExitError{Code: code}
}

// WithExitCode: err as the end of a command that ran on the box: with the exit code the box gave (remote.RemoteError),
// err itself when it has none.
func WithExitCode(err error) error {
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return &ExitError{Code: coded.ExitCode(), Err: err}
	}
	return err
}

// Yes: whether answer says y or yes; an empty one is byDefault.
func Yes(answer string, byDefault bool) bool {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true
	case "":
		return byDefault
	}
	return false
}
