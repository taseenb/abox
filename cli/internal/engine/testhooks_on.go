//go:build aboxtesthooks

package engine

import "os"

// The test build's contracts: ABOX_TEST_CONTRACTS names the suites' registry folder; a release reads only its tree's.
func init() {
	if dir := os.Getenv("ABOX_TEST_CONTRACTS"); dir != "" {
		ContractRegistry = func(string) string { return dir }
	}
}
