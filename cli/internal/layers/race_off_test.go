//go:build !race

package layers

// raceBuild: the test binary is built with -race (race_on_test.go holds the other value).
const raceBuild = false
