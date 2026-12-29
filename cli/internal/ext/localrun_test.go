package ext

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The client carries the runner the box runs: scripts/dev/kit.mjs copies it, and this holds the copy equal.
func TestTheClientCarriesTheRunner(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "src", "extmain.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(LocalRunner(), source) {
		t.Fatal("authoring/runner/extmain.ts differs from runner/src/extmain.ts: run node scripts/dev/kit.mjs")
	}
}

// A local run reads the folder and the scratch folder, writes the scratch folder only, and starts no process,
// worker or addon.
func TestALocalRunIsHeldByThePermissionModel(t *testing.T) {
	args := LocalRunArgs("/src/hi", "/tmp/s", KindOp, "hello", "main.ts", false)
	want := []string{"--no-warnings", "--permission", "--allow-fs-read=/src/hi", "--allow-fs-read=/tmp/s", "--allow-fs-write=/tmp/s",
		"/tmp/s/extmain.ts", "op", "hello", "/src/hi/main.ts"}
	if !slices.Equal(args, want) {
		t.Fatalf("args %q, want %q", args, want)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--allow-child-process") || strings.HasPrefix(a, "--allow-worker") || strings.HasPrefix(a, "--allow-addons") ||
			strings.HasPrefix(a, "--allow-fs-write=/src") || strings.HasPrefix(a, "--allow-net") {
			t.Errorf("a local run allows %s", a)
		}
	}
	// the network, when given, is a permission before the runner, never one of the runner's words
	args = LocalRunArgs("/src/hi", "/tmp/s", KindOp, "hello", "main.ts", true)
	want = slices.Insert(slices.Clone(want), 5, "--allow-net")
	if !slices.Equal(args, want) {
		t.Fatalf("a networked run's args %q, want %q", args, want)
	}
}

// The network is a run's when its op or service declares it; a check declares none.
func TestALocalRunsNetworkIsDeclared(t *testing.T) {
	m := &Manifest{ID: "hi", Ops: map[string]AdminOp{"fetch": {Network: true}, "hello": {}},
		Services: map[string]Service{"poll": {Network: true}, "beat": {}}}
	for _, c := range []struct {
		kind, name string
		want       bool
	}{
		{KindOp, "fetch", true}, {KindOp, "hello", false}, {KindService, "poll", true}, {KindService, "beat", false},
		{KindCheck, "fetch", false}, {KindOp, "missing", false},
	} {
		if got := LocalRunNetwork(m, c.kind, c.name); got != c.want {
			t.Errorf("%s %s: network %v, want %v", c.kind, c.name, got, c.want)
		}
	}
}

// A local run's environment: the id, the folder, the options as JSON, the scratch folder as TMPDIR; a check's role.
func TestALocalRunsEnvironment(t *testing.T) {
	env, err := LocalRunEnv("hi", "/src/hi", "/tmp/s", KindCheck, map[string]any{"greeting": "hey"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ABOX_EXT_ID=hi", "ABOX_EXT_DIR=/src/hi", `ABOX_EXT_OPTIONS={"greeting":"hey"}`, "TMPDIR=/tmp/s", "ABOX_HOOK=check"}
	if !slices.Equal(env, want) {
		t.Fatalf("env %q, want %q", env, want)
	}
	env, _ = LocalRunEnv("hi", "/src/hi", "/tmp/s", KindOp, nil)
	var options map[string]any
	if slices.Contains(env, "ABOX_HOOK=check") || json.Unmarshal([]byte(strings.TrimPrefix(env[2], OptionsEnv+"=")), &options) != nil || len(options) != 0 {
		t.Fatalf("an op's env %q", env)
	}
}

// Below 22.18, or a 23 below 23.6, Node strips no types: refused, naming the version it needs; below the box's 26 it
// runs with a warning; 26 says nothing. From 25 its permission model closes the network (net).
func TestTheLocalNodesVersion(t *testing.T) {
	for _, c := range []struct {
		version, warn, err string
		net                bool
	}{
		{"v22.12.0", "", "this Node is 22.12.0, and ext run needs a Node that strips types (22.18 or newer)", false},
		{"20.1.0", "", "a Node that strips types (22.18 or newer)", false},
		{"22.18.0", "this Node is 22.18.0 and the box runs 26", "", false},
		{"23.5.0", "", "this Node is 23.5.0, and ext run needs a Node that strips types (23.6 or newer). Install a newer Node", false},
		{"23.6.0", "this Node is 23.6.0 and the box runs 26", "", false},
		{"24.16.0\n", "this Node is 24.16.0 and the box runs 26: an API newer than 24.16.0 fails here, not on the box", "", false},
		{"25.8.2", "this Node is 25.8.2 and the box runs 26", "", true},
		{"26.15.1", "", "", true},
		{"27.0.0", "", "", true},
		{"nonsense", "", "cannot read", false},
	} {
		warn, net, err := LocalRunNode(c.version)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: error %v, want %q", c.version, err, c.err)
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.version, err)
		case c.warn == "" && warn != "", c.warn != "" && !strings.Contains(warn, c.warn):
			t.Errorf("%s: warning %q, want %q", c.version, warn, c.warn)
		case net != c.net:
			t.Errorf("%s: net %v, want %v", c.version, net, c.net)
		}
	}
}
