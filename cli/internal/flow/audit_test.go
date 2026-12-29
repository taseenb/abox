package flow

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Audited logs a root write on the box after it; never for a client's run, inside an operation, or with no writer.
func TestAuditedWritesTheLineOfARootWriteOnTheBox(t *testing.T) {
	type line struct {
		name string
		args map[string]any
		err  error
		took time.Duration
	}
	clock := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	env := func(root bool, vars map[string]string, lines *[]line) *Env {
		e := &Env{Session: sys.Session{Getenv: func(k string) string { return vars[k] }, Now: func() time.Time {
			clock = clock.Add(time.Second)
			return clock
		}}, IsRoot: func() bool { return root }}
		e.AuditWrite = func(ctx context.Context, _ *Env, name string, args map[string]any, err error, took time.Duration) {
			if ctx.Err() != nil {
				t.Error("the line's context is cancelled")
			}
			*lines = append(*lines, line{name, args, err, took})
		}
		return e
	}
	failed := errors.New("the apply failed")
	for _, c := range []struct {
		name     string
		root     bool
		vars     map[string]string
		boxName  string
		inOp     bool
		noWriter bool
		want     bool
	}{
		{"root on the box", true, nil, "", false, false, true},
		{"the test mode stands in for root", false, map[string]string{"ABOX_TEST": "1"}, "", false, false, true},
		{"the admin: the trail is root's", false, nil, "", false, false, false},
		{"a client's run: the box writes its own", true, nil, "my-box", false, false, false},
		{"inside an operation: it writes its own", true, nil, "", true, false, false},
		{"no writer", true, nil, "", false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var lines []line
			e := env(c.root, c.vars, &lines)
			e.BoxName = c.boxName
			if c.noWriter {
				e.AuditWrite = nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			if c.inOp {
				ctx = InOperation(ctx)
			}
			ran := false
			err := e.Audited(ctx, "config.apply", map[string]any{"k": "v"}, func() error {
				ran = true
				cancel() // a Ctrl-C during the write: the line is still written
				return failed
			})
			if !ran || !errors.Is(err, failed) {
				t.Fatalf("ran %v, err %v", ran, err)
			}
			if !c.want {
				if len(lines) != 0 {
					t.Fatalf("a line: %+v", lines)
				}
				return
			}
			if len(lines) != 1 || lines[0].name != "config.apply" || lines[0].args["k"] != "v" || !errors.Is(lines[0].err, failed) ||
				lines[0].took != time.Second {
				t.Fatalf("lines %+v", lines)
			}
		})
	}
}
