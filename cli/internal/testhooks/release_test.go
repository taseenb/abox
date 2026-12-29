//go:build !aboxtesthooks

package testhooks

import "testing"

func TestAReleaseReadsNoSwitch(t *testing.T) {
	env := func(string) string { return "1" }
	if On || Test(env) || Getenv(env, "ABOX_TEST_PATH") != "" {
		t.Fatal("a release build read a test switch")
	}
}
