package systest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func TestFakeRunnerAnswersFromRulesAndLogsCalls(t *testing.T) {
	f := &FakeRunner{}
	f.On("systemctl", "is-active").Prints("active\n")
	f.On("systemctl").Exits(3).Complains("boom")
	ctx := context.Background()

	res, err := f.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"is-active", "abox-web.service"}})
	if err != nil || string(res.Stdout) != "active\n" || !res.OK() {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = f.Run(ctx, sys.Cmd{Name: "systemctl", Args: []string{"restart", "abox-agentd.service"}})
	if err != nil || res.ExitCode != 3 || string(res.Stderr) != "boom" {
		t.Fatalf("the first matching rule wins and a later, wider one catches the rest: %+v %v", res, err)
	}
	want := []string{"systemctl is-active abox-web.service", "systemctl restart abox-agentd.service"}
	if got := f.Calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("log: %v", got)
	}
	if !f.Called("restart abox-agentd") || f.Called("stop") {
		t.Fatal("Called")
	}
}

func TestFakeRunnerFailsLoudlyOnAnUnexpectedCall(t *testing.T) {
	_, err := (&FakeRunner{}).Run(context.Background(), sys.Cmd{Name: "rm", Args: []string{"-rf", "/"}})
	if err == nil || !strings.Contains(err.Error(), "no rule for: rm -rf /") {
		t.Fatalf("%v", err)
	}
}

func TestFakeRunnerRecordsStdinAndOnceAndErrors(t *testing.T) {
	f := &FakeRunner{}
	f.On("systemd-creds", "encrypt").Once()
	f.On("systemd-creds", "encrypt").Fails(errors.New("cannot start"))
	ctx := context.Background()
	if _, err := f.Run(ctx, sys.Cmd{Name: "systemd-creds", Args: []string{"encrypt"}, Stdin: secret.FromString("hunter2").Reader()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Run(ctx, sys.Cmd{Name: "systemd-creds", Args: []string{"encrypt"}}); err == nil || err.Error() != "cannot start" {
		t.Fatalf("the second call meets the second rule: %v", err)
	}
	rec := f.Recorded()
	if rec[0].Stdin != "hunter2" || strings.Contains(f.Calls()[0], "hunter2") {
		t.Fatalf("stdin is recorded apart from the command line: %+v %v", rec, f.Calls())
	}
	// a recorded call printed in a failure message shows the length of its input, never the input
	for _, shown := range []string{fmt.Sprintf("%v", rec), fmt.Sprintf("%+v", rec), fmt.Sprintf("%#v", rec), fmt.Sprintf("%s %q", rec[0].Stdin, rec[0].Stdin), rec[0].Stdin.String()} {
		if strings.Contains(shown, "hunter2") || !strings.Contains(shown, "[stdin: 7 bytes]") {
			t.Errorf("printing a call shows its input: %s", shown)
		}
	}
}

func TestFakeRunnerDeliversToWriters(t *testing.T) {
	f := &FakeRunner{}
	f.On("echo").Prints("hi\n")
	var out strings.Builder
	res, err := f.Run(context.Background(), sys.Cmd{Name: "echo", Stdout: &out})
	if err != nil || out.String() != "hi\n" || res.Stdout != nil {
		t.Fatalf("%q %+v %v", out.String(), res, err)
	}
}

func TestFakeProcessBlocksUntilSignalled(t *testing.T) {
	f := &FakeRunner{}
	f.On("ssh", "-N").Blocks()
	p, err := f.Start(context.Background(), sys.Cmd{Name: "ssh", Args: []string{"-N", "box"}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan sys.Result, 1)
	go func() { res, _ := p.Wait(); done <- res }()
	select {
	case <-done:
		t.Fatal("Wait returned before a signal")
	case <-time.After(50 * time.Millisecond):
	}
	_ = p.Signal(os.Interrupt)
	select {
	case res := <-done:
		if res.Signal == "" {
			t.Fatalf("%+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait did not return after the signal")
	}
}
