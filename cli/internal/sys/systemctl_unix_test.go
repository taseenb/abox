//go:build unix

package sys

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSystemctl puts a systemctl that runs script first on PATH.
func fakeSystemctl(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSystemctlPastItsBoundNamesTheCall(t *testing.T) {
	fakeSystemctl(t, "sleep 5")
	defer func(b time.Duration) { systemctlBound = b }(systemctlBound)
	systemctlBound = 100 * time.Millisecond
	start := time.Now()
	err := Systemctl(context.Background(), OSRunner{}, "daemon-reload")
	if err == nil || !strings.Contains(err.Error(), "systemctl daemon-reload") || !strings.Contains(err.Error(), "ran too long") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("the bound did not stop it: %s", time.Since(start))
	}
}

func TestSystemctlCarriesStderrAndTellsAnAbsentUnit(t *testing.T) {
	fakeSystemctl(t, `case "$1" in
start) echo "Job for x.service failed because the control process exited with error code." >&2; echo "See more" >&2; exit 1 ;;
stop) echo "Failed to stop y.service: Unit y.service not loaded." >&2; exit 5 ;;
disable) echo "Failed to disable unit: Unit file z.service does not exist." >&2; exit 1 ;;
is-active) echo inactive; exit 3 ;;
esac`)
	ctx := context.Background()
	err := Systemctl(ctx, OSRunner{}, "start", "x.service")
	if err == nil || err.Error() != "systemctl start x.service: Job for x.service failed because the control process exited with error code." ||
		errors.Is(err, ErrUnitAbsent) {
		t.Fatalf("start: %v", err)
	}
	if err := Systemctl(ctx, OSRunner{}, "stop", "y.service"); !errors.Is(err, ErrUnitAbsent) {
		t.Fatalf("stop: %v", err)
	}
	if err := Systemctl(ctx, OSRunner{}, "disable", "--now", "z.service"); !errors.Is(err, ErrUnitAbsent) {
		t.Fatalf("disable: %v", err)
	}
	if err := Systemctl(ctx, OSRunner{}, "is-active", "--quiet", "w.service"); err == nil || err.Error() != "systemctl is-active --quiet w.service: exit 3" {
		t.Fatalf("is-active: %v", err)
	}
	if got := SystemctlWord(ctx, OSRunner{}, "is-active", "w.service"); got != "inactive" {
		t.Fatalf("word: %q", got)
	}
	var warned []string
	warn := func(f string, a ...any) { warned = append(warned, f) }
	SystemctlWarn(ctx, OSRunner{}, warn, "stop", "y.service")
	if len(warned) != 0 {
		t.Fatalf("an absent unit warned: %v", warned)
	}
	SystemctlWarn(ctx, OSRunner{}, warn, "start", "x.service")
	if len(warned) != 1 {
		t.Fatalf("a failure did not warn: %v", warned)
	}
}

func TestSystemctlBoundsByVerb(t *testing.T) {
	for args, want := range map[string]time.Duration{
		"daemon-reload":            TimeoutSystemctl,
		"enable x":                 TimeoutSystemctl,
		"is-active --quiet x":      TimeoutSystemctl,
		"enable --now x.socket":    TimeoutSystemctlJob,
		"disable --now x":          TimeoutSystemctlJob,
		"start x":                  TimeoutSystemctlJob,
		"restart x":                TimeoutSystemctlJob,
		"try-restart x.socket":     TimeoutSystemctlJob,
		"stop a.service b.service": TimeoutSystemctlJob,
	} {
		if got := systemctlCmd(strings.Fields(args)).Timeout; got != want {
			t.Errorf("%s: %s, want %s", args, got, want)
		}
	}
}

func TestACapturedCommandHasADefaultBoundAndAStreamedOneNone(t *testing.T) {
	defer func(b time.Duration) { capturedBound = b }(capturedBound)
	capturedBound = 100 * time.Millisecond
	_, err := OSRunner{}.Run(context.Background(), shell("sleep 5"))
	if err == nil || !strings.Contains(err.Error(), "ran too long") {
		t.Fatalf("captured: %v", err)
	}
	var out bytes.Buffer
	c := shell("sleep 0.4; echo done")
	c.Stdout = &out
	if res, err := (OSRunner{}).Run(context.Background(), c); err != nil || !res.OK() || out.String() != "done\n" {
		t.Fatalf("streamed: %+v %v", res, err)
	}
}

func TestACapturedOutputPastTheCapIsCut(t *testing.T) {
	defer func(n int) { captureLimit = n }(captureLimit)
	captureLimit = 10
	res, err := OSRunner{}.Run(context.Background(), shell("printf 0123456789abcdef; printf ok >&2"))
	if !errors.Is(err, ErrOutputCut) || !res.Cut || string(res.Stdout) != "0123456789" || string(res.Stderr) != "ok" {
		t.Fatalf("%+v %v", res, err)
	}
	if res, err := (OSRunner{}).Run(context.Background(), shell("printf 0123456789")); err != nil || res.Cut {
		t.Fatalf("at the cap: %+v %v", res, err)
	}
}
