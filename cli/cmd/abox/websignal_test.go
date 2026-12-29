package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// `abox web close` sends a foreground abox web SIGINT from another process: main's context ends the command as Ctrl-C
// does, so its tunnel closes and its session file goes.
func TestASIGINTFromAnotherProcessEndsAForegroundWebAsCtrlCDoes(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "abs") // the session file's folder: a socket path's limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "ABOX_OPEN": "testopen", "HOME": "/home/t", "USER": "t"})
	rc := remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv))
	reg := newRegistry(rc)
	registry, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, reg.HasWord); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	client.Install(h.Env, rc)
	remoteIs := func(suffix string) func(sys.Cmd) bool {
		return func(c sys.Cmd) bool { return c.Name == "ssh" && strings.HasSuffix(c.Args[len(c.Args)-1], suffix) }
	}
	h.Runner.OnCmd(remoteIs("web status --json")).Prints(`{"installed":true,"enabled_choice":true,"active":"active","enabled":"enabled","port":49381,"listening":true,"version":"1.2.3"}` + "\n")
	h.Runner.OnCmd(remoteIs(" sh web --json")).Prints(`{"tunnel":"x","url":"http://127.0.0.1:49381/#grant=ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefg","expires_at":"x"}` + "\n")
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" && c.Args[0] == "-N" }).Blocks() // the tunnel
	h.Runner.On("testopen")
	h.Net.Answers = []systest.FakeAnswer{{Status: 200, Body: `{"ok":true,"version":"1.2.3"}`}}

	ctx, stop := stopContext()
	defer stop()
	done := make(chan int, 1)
	go func() { done <- h.RunContext(ctx, reg, "-b", "prod", "web") }()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(h.Err.String(), "tunnel up"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the tunnel did not come up: %q", h.Err.String())
		}
	}
	dir, _ := remote.SocketPath(h.Env.Getenv, "prod")
	session := filepath.Join(dir, "web-prod.json")
	if _, err := os.Stat(session); err != nil {
		t.Fatalf("the session file web close reads: %v", err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 || h.Out.String() != "tunnel to prod closed\n" {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("SIGINT did not end abox web")
	}
	if _, err := os.Stat(session); !os.IsNotExist(err) {
		t.Fatalf("the session file outlived the session: %v", err)
	}
}
