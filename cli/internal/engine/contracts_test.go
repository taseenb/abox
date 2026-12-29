package engine

import "github.com/taseenb/abox/cli/internal/contract/contracttest"

// the engine's tests bind from the release's registry: trigger@1 (which ext-test provides) and memory@1 (Memory
// provides it and the core uses it); contracttest finds the folder at test time
func init() {
	if dir, err := contracttest.RegistryDir(); err == nil {
		ContractRegistry = func(string) string { return dir }
	}
}
