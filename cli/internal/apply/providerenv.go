package apply

import (
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Each harness reads the provider keys its own models use: the default harness and agentd read provider-env,
// another harness its own provider-env.<id> (box.HarnessProviderEnvFile).

// ProviderEnvFileAt: the provider-env harness id's unit reads at p: the default's (box.ProviderEnvFile) for the box's
// harness, none or another kind of provider; another harness's own.
func ProviderEnvFileAt(files sys.FS, p box.Paths, id string) string {
	return providerEnvFileOf(p, id, HarnessAt(files, p))
}

func providerEnvFileOf(p box.Paths, id, def string) string {
	if id == "" || id == def || !box.IsHarness(id) {
		return box.ProviderEnvFile(p)
	}
	return box.HarnessProviderEnvFile(p, id)
}

// ProviderEnvOf: this box's ProviderEnvFileAt (the installer's choice before a configuration is deployed).
func (b *Box) ProviderEnvOf(id string) string {
	return providerEnvFileOf(b.P, id, harnessOfID(b.S.FS, b.P, b.configuredHarness()))
}

// ProviderConfigOf: the provider configuration harness id's unit reads: ProviderConfig, as id's models
// (box.Config.ForHarness) when it reads its own provider-env.
func (b *Box) ProviderConfigOf(id string) *box.Config {
	cfg := b.ProviderConfig()
	if b.ProviderEnvOf(id) == box.ProviderEnvFile(b.P) {
		return cfg
	}
	return cfg.ForHarness(id)
}

// providerEnv: one provider-env to write: the harness reading it ("" the default's), its path and lines.
type providerEnv struct {
	id, path string
	body     []byte
}

// providerEnvs: every provider-env cfg's harnesses read: the default's, then each other harness's cfg holds, by id.
func (b *Box) providerEnvs(cfg *box.Config) []providerEnv {
	out := []providerEnv{{path: box.ProviderEnvFile(b.P), body: b.providerEnvBody(cfg, "")}}
	for _, id := range otherHarnessIDs(cfg) {
		out = append(out, providerEnv{id: id, path: box.HarnessProviderEnvFile(b.P, id), body: b.providerEnvBody(cfg.ForHarness(id), id)})
	}
	return out
}

// otherHarnessIDs: the release harnesses cfg holds besides its default, by id.
func otherHarnessIDs(cfg *box.Config) []string {
	var out []string
	for _, id := range box.HarnessIDs() {
		if id != cfg.Harness && cfg.Extension(id) != nil {
			out = append(out, id)
		}
	}
	return out
}
