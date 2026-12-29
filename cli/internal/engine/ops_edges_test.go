package engine

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func shOp(script string, op ext.AdminOp) *OpCall {
	return &OpCall{M: &ext.Manifest{ID: "x"}, Name: "y", Op: op, Unit: "abox-op-x_y-0",
		Cmd: sys.Cmd{Name: "sh", Args: []string{"-c", script}, Timeout: 60 * time.Second}}
}

// Past the cap the answer is drained, not left in the pipe: the op is refused at its exit, not at its bound.
func TestAnAnswerPastTheCapIsRefusedAtTheExit(t *testing.T) {
	c := shOp("head -c 2097152 /dev/zero; exit 0", ext.AdminOp{TimeoutS: 60})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	out, _, err := c.Run(ctx, sys.OSRunner{}, OpRequest{Op: "y"}, nil)
	if !errors.Is(err, ErrAnswerTooLong) || out != nil || time.Since(start) > 5*time.Second {
		t.Fatalf("2 MiB: %d bytes, %v after %v", len(out), err, time.Since(start))
	}
}

// The op's stderr never shows a secret argument's value, also split across two writes.
func TestAnOpsStderrHidesItsSecretArguments(t *testing.T) {
	op := ext.AdminOp{Args: map[string]ext.OpArg{"key": {Type: "secret"}, "word": {Type: "string"}}}
	c := shOp(`printf 'one tok-s3cr' >&2; sleep 0.2; printf '3t-long two\nshort and tok-s3cr3t-long\n' >&2`, op)
	var errOut bytes.Buffer
	_, _, err := c.Run(context.Background(), sys.OSRunner{}, OpRequest{Op: "y",
		Args: map[string]any{"key": "tok-s3cr3t-long", "word": "short"}}, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	got := errOut.String()
	if strings.Contains(got, "s3cr3t") || got != "one <secret key> two\nshort and <secret key>\n" {
		t.Errorf("stderr %q", got)
	}
}

// A multi-line secret printed line by line is redacted too: each 8+ byte line is its own pattern.
func TestAMultiLineSecretIsRedactedLineByLine(t *testing.T) {
	op := ext.AdminOp{Args: map[string]ext.OpArg{"key": {Type: "secret"}}}
	pem := "-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEow-body-line-AAAA\nend\n-----END RSA PRIVATE KEY-----\n"
	c := shOp(`printf '%s\n' "$1" >&2; printf 'read: MIIEow-body-line-AAAA\n' >&2`, op)
	c.Cmd.Args = append(c.Cmd.Args, "sh", pem)
	var errOut bytes.Buffer
	if _, _, err := c.Run(context.Background(), sys.OSRunner{}, OpRequest{Op: "y", Args: map[string]any{"key": pem}}, &errOut); err != nil {
		t.Fatal(err)
	}
	got := errOut.String()
	if strings.Contains(got, "MIIEow") || strings.Contains(got, "PRIVATE KEY") {
		t.Errorf("stderr %q", got)
	}
}

// A PEM argument printed JSON-escaped (JSON.stringify: its line breaks as \n) is redacted whole.
func TestAJSONEscapedSecretIsRedacted(t *testing.T) {
	op := ext.AdminOp{Args: map[string]ext.OpArg{"key": {Type: "secret"}}}
	pem := "-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEow-body-line-AAAA\nend\n-----END RSA PRIVATE KEY-----\n"
	c := shOp(`printf '%s\n' '"-----BEGIN RSA `+"PRIVATE"+` KEY-----\nMIIEow-body-line-AAAA\nend\n-----END RSA `+"PRIVATE"+` KEY-----\n"' >&2`, op)
	var errOut bytes.Buffer
	if _, _, err := c.Run(context.Background(), sys.OSRunner{}, OpRequest{Op: "y", Args: map[string]any{"key": pem}}, &errOut); err != nil {
		t.Fatal(err)
	}
	if got := errOut.String(); got != "\"<secret key>\"\n" {
		t.Errorf("stderr %q", got)
	}
}

// The escaped form is JSON.stringify's: U+2028, U+2029, "<", "&" and non-ASCII stay raw, other C0 characters are \u00xx
// lowercase.
func TestTheJSONFormIsJavaScripts(t *testing.T) {
	for in, want := range map[string]string{
		"a b\"c":       "a b\\\"c",
		" \\":          " \\\\",
		"\b\f\n\r\t":   `\b\f\n\r\t`,
		"\x00\x1f\x7f": `\u0000\u001f` + "\x7f",
		"<&>é":         "<&>é",
	} {
		if got := jsonEscaped(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// A signal ends systemd-run and not its unit, which holds the decrypted credentials: the run stops it.
func TestAnInterruptedOpStopsItsUnit(t *testing.T) {
	run := &systest.FakeRunner{}
	run.On("systemd-run").Fails(context.Canceled)
	run.On("systemctl", "stop")
	c := &OpCall{M: &ext.Manifest{ID: "x"}, Name: "y", Unit: "abox-op-x_y-1", Cmd: sys.Cmd{Name: "systemd-run"}}
	if _, _, err := c.Run(context.Background(), run, OpRequest{Op: "y"}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("the run: %v", err)
	}
	if !run.Called("systemctl stop abox-op-x_y-1") {
		t.Errorf("the unit was not stopped: %q", run.Calls())
	}
}
