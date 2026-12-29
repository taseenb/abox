//go:build aboxtesthooks

package exttree

import "os"

// The suites (ABOX_TEST=1) clone file:// repositories; Go unit tests set allowFileURLs themselves where needed.
func init() { allowFileURLs = os.Getenv("ABOX_TEST") == "1" }
