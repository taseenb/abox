package flow

import (
	"context"
	"errors"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"time"
)

// The CLI's own writes' audit lines (an operation writes its own): Args name a repository or a name, never a value.

type operationKey struct{}

func InOperation(ctx context.Context) context.Context {
	return context.WithValue(ctx, operationKey{}, true)
}

type AuditWriter func(ctx context.Context, e *Env, name string, args map[string]any, err error, took time.Duration)

// Audited runs one write and logs it: on the box as root, never for a client's run nor inside an operation.
func (e *Env) Audited(ctx context.Context, name string, args map[string]any, run func() error) error {
	root := e.IsRoot != nil && e.IsRoot() || testhooks.Test(e.Getenv)
	if e.AuditWrite == nil || e.BoxName != "" || !root || ctx.Value(operationKey{}) != nil {
		return unmarked(run())
	}
	now := e.Now
	if now == nil {
		now = time.Now
	}
	start := now()
	err := run()
	// written whatever ended the write, a Ctrl-C included
	e.AuditWrite(context.WithoutCancel(ctx), e, name, args, err, now().Sub(start))
	return unmarked(err)
}

func unmarked(err error) error {
	if r, ok := err.(*refusedWrite); ok {
		return r.err
	}
	return err
}

// RefusedWrite marks a write refused before it changed anything: its line says refused.
func RefusedWrite(err error) error {
	if err == nil {
		return nil
	}
	return &refusedWrite{err}
}

type refusedWrite struct{ err error }

func (r *refusedWrite) Error() string { return r.err.Error() }
func (r *refusedWrite) Unwrap() error { return r.err }

func IsRefusedWrite(err error) bool {
	var r *refusedWrite
	return errors.As(err, &r)
}
