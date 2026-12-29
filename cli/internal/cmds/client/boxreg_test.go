package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys/sudoagent"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	client.RegisterBoxes(reg)
	reg.Add(cli.Simple(cli.Spec{Path: []string{"status"}, Summary: "show the box", Where: cli.OnBox, Remote: cli.RemotePassthrough,
		RawArgs: true, NoJSON: true}, func(context.Context, *cli.Env, []string) (cli.Result, error) { return cli.Say("status"), nil }))
	return reg
}

func harness(t *testing.T) (*clitest.Harness, string) {
	t.Helper()
	dir := t.TempDir()
	return clitest.New(map[string]string{"XDG_CONFIG_HOME": dir}), filepath.Join(dir, "abox", "boxes.json")
}

func run(h *clitest.Harness, args ...string) int {
	h.Out.Reset()
	h.Err.Reset()
	return h.Run(registry(), args...)
}

func TestAddListShowRemove(t *testing.T) {
	h, file := harness(t)

	if code := run(h, "list"); code != 0 || !strings.Contains(h.Out.String(), "no boxes are registered") {
		t.Fatalf("empty list: %d %q", code, h.Out.String())
	}
	if code := run(h, "add", "prod", "admin@box.example.com"); code != 0 {
		t.Fatalf("add: %d %q", code, h.Err.String())
	}
	if want := "box prod registered (ssh admin@box.example.com)\nit is the default box: box commands go to it when no box is named. Change it with abox default NAME\nNext, run abox -b prod version. On the first connection, ssh asks about the host key if it is new.\n"; h.Out.String() != want {
		t.Fatalf("add said %q", h.Out.String())
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	if code := run(h, "add", "home", "pi@10.0.0.7:2222", "--web-port", "50000"); code != 0 {
		t.Fatalf("add home: %d %q", code, h.Err.String())
	}

	if code := run(h, "list", "--json"); code != 0 {
		t.Fatal(code)
	}
	var list client.BoxList
	if err := json.Unmarshal(h.Out.Bytes(), &list); err != nil || len(list.Boxes) != 2 || list.Boxes[0].Name != "home" || list.Boxes[0].WebPort != 50000 ||
		list.Boxes[1].WebPort != 49390 { // the first box's port is above a box's own (49380-49389)
		t.Fatalf("%s %v", h.Out.String(), err)
	}
	if code := run(h, "list"); code != 0 {
		t.Fatal(code)
	}
	clitest.Golden(t, "list.txt", h.Out.String())

	if code := run(h, "show", "home"); code != 0 || !strings.Contains(h.Out.String(), "ssh pi@10.0.0.7:2222") || !strings.Contains(h.Out.String(), "Web port:  50000") {
		t.Fatalf("show: %d %q", code, h.Out.String())
	}
	if code := run(h, "show", "home", "--json"); code != 0 || h.Out.String() != `{"name":"home","dest":"pi@10.0.0.7:2222","web_port":50000}`+"\n" {
		t.Fatalf("show --json: %d %q", code, h.Out.String())
	}
	if code := run(h, "remove", "prod"); code != 0 || !strings.Contains(h.Out.String(), "The box itself is not changed") {
		t.Fatalf("remove: %d %q", code, h.Out.String())
	}
	if code := run(h, "show", "prod"); code != 1 || !strings.Contains(h.Err.String(), `no box named "prod"`) {
		t.Fatalf("a removed box is gone: %d %q", code, h.Err.String())
	}
}

func TestAddRefusesWhatItShould(t *testing.T) {
	h, file := harness(t)
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"add", "prod"}, 2, "needs a NAME and a DESTINATION"},
		{[]string{"add", "Prod", "h"}, 1, "not a valid box name"},
		{[]string{"add", "status", "h"}, 1, "is an abox command"},
		{[]string{"add", "list", "h"}, 1, "is an abox command"},
		{[]string{"add", "default", "h"}, 1, "is an abox command"},
		{[]string{"add", "help", "h"}, 1, "is an abox command"},
		{[]string{"add", "doctor", "h"}, 1, "is an abox command"},
		{[]string{"add", "ok", "-oProxyCommand=evil"}, 2, "unknown option: -oProxyCommand=evil"},
		{[]string{"add", "ok", "--", "-oProxyCommand=evil"}, 1, "starts with a dash"},
		{[]string{"add", "ok", "h", "--web-port", "99999"}, 1, "not a port"},
		{[]string{"add", "ok", "h", "--web-port", "49384"}, 1, "49384 is one of a box's own ports (49380-49389), which a VM on this machine can forward here. Leave out --web-port to use the next free one"},
	}
	for _, c := range cases {
		if code := run(h, c.args...); code != c.code || !strings.Contains(h.Err.String(), c.want) {
			t.Errorf("%v: code %d stderr %q, want %d and %q", c.args, code, h.Err.String(), c.code, c.want)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a refused add must not create the registry")
	}
	if code := run(h, "add", "prod", "h"); code != 0 {
		t.Fatal(code)
	}
	if code := run(h, "add", "prod", "h2"); code != 1 || !strings.Contains(h.Err.String(), "already registered") {
		t.Fatalf("duplicate: %d %q", code, h.Err.String())
	}
}

func TestWithoutAHomeThereIsNowhereToKeepTheRegistry(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(registry(), "list"); code != 1 || !strings.Contains(h.Err.String(), "cannot find your home directory") {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

func TestBoxCommandsRunOnThisMachineAndTakeNoBox(t *testing.T) {
	h, _ := harness(t)
	h.Env.KnownBox = func(name string) (bool, error) { return name == "prod", nil }
	h.Env.Remote = func(context.Context, *cli.Env, string, *cli.Command, []string) (cli.Result, error) {
		t.Fatal("a box command must never be sent to a box")
		return nil, nil
	}
	if code := h.Run(registry(), "-b", "prod", "list"); code != 2 || !strings.Contains(h.Err.String(), "runs on this machine") {
		t.Fatalf("%d %q", code, h.Err.String())
	}
}

func TestTheDefaultBox(t *testing.T) {
	h, file := harness(t)
	if code := run(h, "default"); code != 1 || !strings.Contains(h.Err.String(), "no default box. Set one with abox default NAME") {
		t.Fatalf("no default yet: %d %q", code, h.Err.String())
	}
	if code := run(h, "default", "--json"); code != 0 || h.Out.String() != `{"default":null}`+"\n" {
		t.Fatalf("no default, json: %d %q", code, h.Out.String())
	}
	if code := run(h, "add", "prod", "admin@box.example.com"); code != 0 || !strings.Contains(h.Out.String(), "it is the default box") {
		t.Fatalf("the first box is the default: %d %q", code, h.Out.String())
	}
	if code := run(h, "add", "home", "pi@10.0.0.7"); code != 0 || strings.Contains(h.Out.String(), "default") {
		t.Fatalf("the second is not: %d %q", code, h.Out.String())
	}
	if code := run(h, "default"); code != 0 || h.Out.String() != "prod\n" {
		t.Fatalf("default: %d %q", code, h.Out.String())
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), `"default": "prod"`) || !strings.Contains(string(raw), `"schema": 1`) {
		t.Fatalf("file: %s", raw)
	}
	if code := run(h, "default", "nope"); code != 1 || !strings.Contains(h.Err.String(), `no box named "nope"`) {
		t.Fatalf("unknown: %d %q", code, h.Err.String())
	}
	if code := run(h, "default", "home"); code != 0 || h.Out.String() != "box home is the default box\n" {
		t.Fatalf("set: %d %q", code, h.Out.String())
	}
	if code := run(h, "default", "--json"); code != 0 || h.Out.String() != `{"default":"home"}`+"\n" {
		t.Fatalf("json: %d %q", code, h.Out.String())
	}
	if code := run(h, "show", "home"); code != 0 || !strings.Contains(h.Out.String(), "Default:   yes") {
		t.Fatalf("show: %d %q", code, h.Out.String())
	}
	if code := run(h, "show", "prod"); code != 0 || strings.Contains(h.Out.String(), "Default") {
		t.Fatalf("show prod: %d %q", code, h.Out.String())
	}
	if code := run(h, "list"); code != 0 || !strings.Contains(h.Out.String(), "* home") || !strings.Contains(h.Out.String(), "  prod") {
		t.Fatalf("list: %d %q", code, h.Out.String())
	}
	if code := run(h, "default", "--unset"); code != 0 {
		t.Fatalf("unset: %d %q", code, h.Err.String())
	}
	if code := run(h, "default"); code != 1 {
		t.Fatalf("unset stays: %d %q", code, h.Out.String())
	}
	if code := run(h, "default", "home", "--unset"); code != 2 {
		t.Fatalf("both: %d", code)
	}
	if code := run(h, "add", "spare", "me@spare"); code != 0 || !strings.Contains(h.Out.String(), "it is the default box") {
		t.Fatalf("added after an unset: %d %q", code, h.Out.String())
	}
	_ = run(h, "remove", "spare")
	_ = run(h, "default", "home")
	_ = run(h, "remove", "home")
	if code := run(h, "default", "--json"); code != 0 || h.Out.String() != `{"default":null}`+"\n" {
		t.Fatalf("removed default: %d %q", code, h.Out.String())
	}
	if code := run(h, "add", "lab", "me@lab"); code != 0 || !strings.Contains(h.Out.String(), "it is the default box") {
		t.Fatalf("with no default, the next box added becomes it: %d %q", code, h.Out.String())
	}
}

func TestADanglingDefaultIsIgnored(t *testing.T) {
	h, file := harness(t)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"schema":1,"default":"gone","boxes":[{"name":"prod","dest":"a@b"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run(h, "default"); code != 1 {
		t.Fatalf("%d %q", code, h.Out.String())
	}
}

// remove not given a NAME on a terminal offers the registered boxes, the default first and marked; without a terminal
// (or with --json) it removes the default box, as it always did.
func TestRemoveAsksWhichBoxOnATerminal(t *testing.T) {
	registered := func(t *testing.T) *clitest.Harness {
		t.Helper()
		h, _ := harness(t)
		for _, add := range [][]string{{"add", "prod", "admin@box.example.com"}, {"add", "home", "pi@10.0.0.7"}, {"add", "spare", "spare.example.com"}} {
			if code := run(h, add...); code != 0 {
				t.Fatalf("%v: %d %q", add, code, h.Err.String())
			}
		}
		return h
	}
	onTerminal := func(h *clitest.Harness, keys string) {
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
	}
	boxes := func(t *testing.T, h *clitest.Harness) string {
		t.Helper()
		if code := run(h, "list", "--json"); code != 0 {
			t.Fatal(code)
		}
		var list client.BoxList
		if err := json.Unmarshal(h.Out.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, b := range list.Boxes {
			names = append(names, b.Name)
		}
		return strings.Join(names, " ") + " (default " + list.Default + ")"
	}

	h := registered(t)
	onTerminal(h, "\x1b[B\r") // the second: the default (prod) comes first
	if code := run(h, "remove"); code != 0 || !strings.Contains(h.Out.String(), "removed the box home") ||
		!strings.Contains(h.Err.String(), "Which box?") {
		t.Fatalf("a choice: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	if got := boxes(t, h); got != "prod spare (default prod)" {
		t.Fatalf("after the choice: %s", got)
	}

	h = registered(t)
	onTerminal(h, "\r")
	if code := run(h, "remove"); code != 0 || !strings.Contains(h.Out.String(), "removed the box prod") {
		t.Fatalf("the default, first: %d %q %q", code, h.Out.String(), h.Err.String())
	}

	h = registered(t)
	if code := run(h, "remove"); code != 0 || !strings.Contains(h.Out.String(), "removed the box prod") || h.Err.Len() != 0 {
		t.Fatalf("no terminal: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	if got := boxes(t, h); got != "home spare (default )" {
		t.Fatalf("after no terminal: %s", got)
	}

	h, _ = harness(t)
	onTerminal(h, "\r")
	if code := run(h, "remove"); code != 2 || !strings.Contains(h.Err.String(), "no box to choose from") {
		t.Fatalf("none registered: %d %q", code, h.Err.String())
	}
}

func TestTheBoxChoiceShowsEachBoxWithTheDefaultFirst(t *testing.T) {
	items := client.BoxItems([]remote.Box{{Name: "home", Dest: "pi@10.0.0.7"}, {Name: "prod", Dest: "admin@box.example.com"}}, "prod")
	if len(items) != 2 || items[0].Name != "prod" || items[0].Note != "ssh admin@box.example.com · the default" ||
		items[1].Name != "home" || items[1].Note != "ssh pi@10.0.0.7" {
		t.Fatalf("%+v", items)
	}
}

// Removing a box forgets its remembered sudo password.
func TestRemoveForgetsTheBoxsSudoPassword(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "abr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	env := map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"}
	h := clitest.New(env)
	ctrl, _ := remote.SocketPath(func(k string) string { return env[k] }, "")
	ready, stop, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- sudoagent.Serve(ctrl, sudoagent.Options{Grace: time.Hour, Ready: func() { close(ready) }, Stop: stop})
	}()
	t.Cleanup(func() { close(stop); <-done })
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the agent did not start: %v", err)
	}
	agent := sudoagent.Agent{Dir: ctrl}
	if code := run(h, "add", "prod", "admin@box.example.com"); code != 0 {
		t.Fatalf("add: %d %q", code, h.Err.String())
	}
	if err := agent.Put("prod", "admin@box.example.com", secret.FromString("hunter2"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if code := run(h, "remove", "prod"); code != 0 {
		t.Fatalf("remove: %d %q", code, h.Err.String())
	}
	if _, err := agent.Get("prod", "admin@box.example.com"); !errors.Is(err, sudoagent.ErrNone) {
		t.Fatalf("the password is still remembered: %v", err)
	}
}

// abox remove leaves the box's data here unless --purge; abox list names what is left, and abox purge deletes it later.
func TestTheDataOfARemovedBoxStaysUntilItIsPurged(t *testing.T) {
	home := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "HOME": home, "XDG_RUNTIME_DIR": t.TempDir()})
	kept := func(name string) string { return filepath.Join(home, ".abox", "state", name) }
	for _, name := range []string{"spare", "vm"} {
		if code := run(h, "add", name, "tester@"+name+".example"); code != 0 {
			t.Fatalf("add: %d %q", code, h.Err.String())
		}
		if err := os.MkdirAll(kept(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if code := run(h, "list"); code != 0 || strings.Contains(h.Out.String(), "still keeps") {
		t.Fatalf("a registered box's data is not left behind: %d %q", code, h.Out.String())
	}
	if code := run(h, "remove", "spare"); code != 0 {
		t.Fatalf("remove: %d %q", code, h.Err.String())
	}
	if code := run(h, "list"); code != 0 || !strings.Contains(h.Out.String(), "for boxes that are not registered: spare. Run abox purge NAME") {
		t.Fatalf("list: %d %q", code, h.Out.String())
	}
	var list client.BoxList
	if code := run(h, "list", "--json"); code != 0 || json.Unmarshal(h.Out.Bytes(), &list) != nil || len(list.Kept) != 1 || list.Kept[0] != "spare" {
		t.Fatalf("list --json: %d %q", code, h.Out.String())
	}
	if code := run(h, "purge", "spare"); code != 0 || !strings.Contains(h.Out.String(), "deleted the data this machine kept for spare") {
		t.Fatalf("purge: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	if code := run(h, "purge", "spare"); code != 0 || !strings.Contains(h.Out.String(), "keeps no data for spare") {
		t.Fatalf("purge again: %d %q", code, h.Out.String())
	}
	if code := run(h, "remove", "vm", "--purge"); code != 0 || !strings.Contains(h.Out.String(), "and the data this machine kept for it") {
		t.Fatalf("remove --purge: %d %q", code, h.Out.String())
	}
	for _, name := range []string{"spare", "vm"} {
		if _, err := os.Stat(kept(name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if code := run(h, "purge"); code != 2 {
		t.Fatalf("purge needs a name: %d", code)
	}
}
