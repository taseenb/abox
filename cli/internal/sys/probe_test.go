package sys_test

import (
	"bytes"
	"context"
	"fmt"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestProbeUnitArgs(t *testing.T) {
	got := strings.Join(sys.ProbeUnitArgs(sys.ProbeRequest{
		Credential: "provider_deepseek",
		File:       "/etc/credstore.encrypted/.rotate.AbC123",
		Setenv:     []string{"ABOX_PROVIDER=deepseek", "NO_PROXY=127.0.0.1"},
		Exec:       []string{"/opt/abox/bin/abox", "probe", "llm"},
	}, 4242, 17), " ")
	want := "--wait --pipe --collect --quiet --unit=abox-probe-provider-deepseek-4242-17" +
		" --property=LoadCredentialEncrypted=provider_deepseek:/etc/credstore.encrypted/.rotate.AbC123" +
		" --property=NoNewPrivileges=yes --property=PrivateTmp=yes --property=ProtectSystem=strict --property=ProtectHome=read-only" +
		" --property=UMask=0077 --setenv=HOME=/tmp --setenv=NO_COLOR=1 --setenv=ABOX_PROVIDER=deepseek --setenv=NO_PROXY=127.0.0.1" +
		" /opt/abox/bin/abox probe llm"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRunProbe(t *testing.T) {
	dir := t.TempDir()
	sealed := filepath.Join(dir, "abox-gh-token.cred")
	if err := os.WriteFile(sealed, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &systest.FakeRunner{}
	f.On("systemd-run").Prints("login=bot\ngh: ok\n")
	req := sys.ProbeRequest{Credential: "gh_token", File: sealed, Exec: []string{"/bin/abox", "probe", "gh"}}
	res, err := sys.RunProbe(context.Background(), f, sys.OSFS{}, req)
	if err != nil || !res.OK() || string(res.Stdout) != "login=bot\ngh: ok\n" {
		t.Fatalf("%+v %v", res, err)
	}
	call := f.Recorded()[0]
	if call.Cmd.Timeout != sys.ProbeTimeout || call.Cmd.Stdin != nil || len(call.Cmd.Env) != 0 {
		t.Errorf("the probe runs with the backstop timeout and nothing of ours: %+v", call.Cmd)
	}
	if !regexp.MustCompile(`^--unit=abox-probe-gh-token-[0-9]+-[0-9]+$`).MatchString(call.Cmd.Args[4]) {
		t.Errorf("unit name %s", call.Cmd.Args[4])
	}

	for _, file := range []string{filepath.Join(dir, "missing.cred"), filepath.Join(dir, "empty.cred")} {
		_ = os.WriteFile(filepath.Join(dir, "empty.cred"), nil, 0o600)
		f := &systest.FakeRunner{}
		var stderr bytes.Buffer
		res, err := sys.RunProbe(context.Background(), f, sys.OSFS{}, sys.ProbeRequest{Credential: "gh_token", File: file, Exec: []string{"x"}, Stderr: &stderr})
		if err != nil || res.ExitCode != 1 || stderr.String() != "probe: missing credential gh_token\n" || len(f.Calls()) != 0 {
			t.Errorf("%s: %+v %v %q %v", file, res, err, stderr.String(), f.Calls())
		}
	}

	req.Setenv = []string{"NOVALUE"}
	if _, err := sys.RunProbe(context.Background(), &systest.FakeRunner{}, sys.OSFS{}, req); err == nil {
		t.Error("a malformed unit variable was passed on")
	}
}

// Killing the client does not stop the unit (it would keep the decrypted credential until its program ends).
func TestAProbeThatRanTooLongIsStopped(t *testing.T) {
	dir := t.TempDir()
	sealed := filepath.Join(dir, "abox-gh-token.cred")
	if err := os.WriteFile(sealed, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &systest.FakeRunner{}
	f.On("systemd-run").Fails(fmt.Errorf("systemd-run: stopped, it ran too long: %w", context.DeadlineExceeded))
	_, err := sys.RunProbe(context.Background(), f, sys.OSFS{}, sys.ProbeRequest{Credential: "gh_token", File: sealed, Exec: []string{"/bin/abox", "probe", "gh"}})
	if err == nil {
		t.Fatal("no error")
	}
	calls := f.Recorded()
	unit := strings.TrimPrefix(calls[0].Cmd.Args[4], "--unit=")
	if len(calls) != 2 || calls[1].Cmd.Describe() != "systemctl stop "+unit {
		t.Errorf("the unit was not stopped: %v", f.Calls())
	}

	f = &systest.FakeRunner{}
	f.On("systemd-run").Exits(1)
	if _, err := sys.RunProbe(context.Background(), f, sys.OSFS{}, sys.ProbeRequest{Credential: "gh_token", File: sealed, Exec: []string{"x"}}); err != nil || len(f.Calls()) != 1 {
		t.Errorf("%v %v", err, f.Calls())
	}
}
