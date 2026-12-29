package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
)

func fakeBox(t *testing.T) (root, binary string) {
	t.Helper()
	root = t.TempDir()
	binary = filepath.Join(root, "opt/abox/bin/abox")
	for path, body := range map[string]string{filepath.Join(root, "etc/abox/instance.json"): `{"schema":"abox/instance@1","schema_version":1}`,
		binary: "#!/bin/sh\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root, binary
}

func boxRegistry() *cli.Registry {
	reg := registry()
	reg.Add(
		cli.Simple(cli.Spec{Path: []string{"status"}, Summary: "the box's state", Where: cli.OnBox, Remote: cli.RemotePassthrough, RawArgs: true, NoJSON: true},
			func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("status here"), nil }),
		cli.Simple(cli.Spec{Path: []string{"install"}, Args: "DESTINATION", Summary: "install a box", Where: cli.OnClient,
			Raw: &cli.RawForm{
				Wants: func(e *cli.Env, args []string) bool { return e.Getenv("RAW") == "1" },
				Run: func(_ context.Context, e *cli.Env, args []string) int {
					e.Out.Write([]byte("raw install " + strings.Join(args, " ") + "\n"))
					return 7
				}}},
			func(_ context.Context, _ *cli.Env, args []string) (cli.Result, error) {
				return cli.Say("client install %v", args), nil
			}),
	)
	return reg
}

func TestTheRawFormTakesItsArgumentsUntouched(t *testing.T) {
	root := t.TempDir()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "RAW": "1"})
	if code := h.Run(boxRegistry(), "install", "--source", "/t", "--bogus", "x"); code != 7 || h.Out.String() != "raw install --source /t --bogus x\n" {
		t.Errorf("%d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(map[string]string{"ABOX_ROOT": root})
	if code := h.Run(boxRegistry(), "install", "user@host"); code != 0 || h.Out.String() != "client install [user@host]\n" {
		t.Errorf("%d %q %q", code, h.Out.String(), h.Err.String())
	}
}

func TestOffABoxABoxVerbSaysWhereItRuns(t *testing.T) {
	root := t.TempDir() // no manifest, no binary: a laptop
	for _, words := range [][]string{{"repos", "list"}, {"repos", "add", "o/r"}, {"status"}} {
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
		code := h.Run(boxRegistry(), words...)
		name := strings.Join(words, " ")
		if i := strings.Index(name, " o/r"); i > 0 {
			name = name[:i]
		}
		want := `"` + name + `" runs on a box. Run abox -b BOX ` + name + ", or set a default box with abox default NAME. abox list shows the boxes you registered\n"
		if code != 1 || h.Out.String() != "" || h.Err.String() != "abox: "+want {
			t.Errorf("%v: code %d, stdout %q, stderr %q", words, code, h.Out.String(), h.Err.String())
		}
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	if code := h.Run(boxRegistry(), "repos", "list", "--help"); code != 0 || !strings.Contains(h.Out.String(), "usage: abox repos list") {
		t.Errorf("help: code %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
	}
}

func TestABoxWithoutItsManifestIsStillABox(t *testing.T) {
	root, _ := fakeBox(t)
	if err := os.Remove(filepath.Join(root, "etc/abox/instance.json")); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root})
	if code := h.Run(boxRegistry(), "status"); code != 0 || h.Out.String() != "status here\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, h.Out.String(), h.Err.String())
	}
}

func TestABoxIgnoresABoxDefaultButNotAFlag(t *testing.T) {
	root, _ := fakeBox(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ABOX_BOX=home\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, vars := range []map[string]string{
		{"ABOX_ROOT": root, "ABOX_BOX": "prod"}, // the environment
		{"ABOX_ROOT": root},                     // ./.env
	} {
		h, calls := boxHarness(vars)
		if code := h.Run(boxRegistry(), "repos", "list"); code != 0 || h.Out.String() != "no repositories\n" || len(*calls) != 0 {
			t.Errorf("%v: a default sent a box verb away from the box: code %d, stdout %q, remote %v", vars, code, h.Out.String(), *calls)
		}
		if h.Err.String() != "" {
			t.Errorf("%v: no terminal, so no note: %q", vars, h.Err.String())
		}
		h, calls = boxHarness(vars)
		if code := h.Run(boxRegistry(), "status"); code != 0 || len(*calls) != 0 || h.Out.String() != "status here\n" {
			t.Errorf("%v: status did not stay on the box: code %d, remote %v, stdout %q", vars, code, *calls, h.Out.String())
		}
	}
	h, _ := boxHarness(map[string]string{"ABOX_ROOT": root, "ABOX_BOX": "prod"})
	h.Env.ErrTTY = true
	if code := h.Run(boxRegistry(), "repos", "list"); code != 0 || !strings.Contains(h.Err.String(), "ABOX_BOX in the environment names box prod, but on a box that setting is ignored and repos list runs here. To run it on another box, use abox -b prod repos list") {
		t.Errorf("no note on a terminal: code %d, stderr %q", code, h.Err.String())
	}
	for _, args := range [][]string{{"-b", "prod", "repos", "list"}, {"-b", "prod", "status"}} {
		h, calls := boxHarness(map[string]string{"ABOX_ROOT": root})
		code := h.Run(boxRegistry(), args...)
		if code != 0 || len(*calls) != 1 || (*calls)[0].box != "prod" {
			t.Errorf("%v: code %d, remote %v, stderr %q", args, code, *calls, h.Err.String())
		}
	}
}
