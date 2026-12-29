// Package testhooks is the one door of the test switches (ABOX_TEST, ABOX_TEST_*, the path overrides): the suites and
// replays run the test build (tag aboxtesthooks, scripts/build.sh --testhooks), where On is true; a release has On
// false, reads none of them, and its paths are the box's own.
package testhooks

// Getenv is getenv(name) in the test build and "" in a release.
func Getenv(getenv func(string) string, name string) string {
	if !On || getenv == nil {
		return ""
	}
	return getenv(name)
}

// Test: the suites' world is on (ABOX_TEST=1); always false in a release.
func Test(getenv func(string) string) bool { return Getenv(getenv, "ABOX_TEST") == "1" }
