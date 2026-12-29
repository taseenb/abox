//go:build aboxtesthooks

package testhooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTheTestBuildReadsTheSwitches(t *testing.T) {
	env := map[string]string{"ABOX_TEST": "1", "ABOX_TEST_PATH": "/stubs"}
	if !Test(func(k string) string { return env[k] }) || Getenv(func(k string) string { return env[k] }, "ABOX_TEST_PATH") != "/stubs" {
		t.Fatal("the test build did not read its switches")
	}
	if Test(func(string) string { return "" }) || Getenv(nil, "ABOX_TEST") != "" {
		t.Fatal("an unset switch read as set")
	}
}

// Every test-build process carries ABOX_TEST_BUILD=1: github without ABOX_GITHUB_API refuses the real GitHub.
func TestTheTestBuildNeverCallsGitHub(t *testing.T) {
	if os.Getenv("ABOX_TEST_BUILD") != "1" {
		t.Fatal("the test build does not set ABOX_TEST_BUILD=1")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	ops, err := filepath.Abs(filepath.Join("..", "..", "..", "extensions", "github", "src", "ops", "ops.ts"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "--input-type=module", "-e", "import { apiOf } from "+strconv.Quote(ops)+"; apiOf(process.env);")
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "ABOX_GITHUB_API=") })
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "the test build never calls GitHub: set ABOX_GITHUB_API") {
		t.Fatalf("the github extension without ABOX_GITHUB_API in the test build: err %v, output:\n%s", err, out)
	}
}
