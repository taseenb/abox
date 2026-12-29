package extcmd

import (
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/engine"
)

// the verbs' tests bind from the test registry: echo@1 and memory@1; contracttest makes the folder at test time
func init() {
	if dir, err := contracttest.RegistryDir(); err == nil {
		engine.ContractRegistry = func(string) string { return dir }
	}
}
