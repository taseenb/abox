//go:build aboxtesthooks

package testhooks

import "os"

// On: the test build.
const On = true

// Every process the test build starts carries ABOX_TEST_BUILD=1: an extension then never calls the real repo host.
func init() { _ = os.Setenv("ABOX_TEST_BUILD", "1") }
