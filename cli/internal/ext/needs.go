package ext

import "strings"

// RepoHostContract: the contract of the box's repo host.
const RepoHostContract = "repo-host@1"

// AgentdNeeds: the single contracts agentd needs a provider of before it starts work, in the order a person adds them.
var AgentdNeeds = []string{HarnessContract, RepoHostContract}

// Need: a contract agentd needs that no installed extension provides, and the ids of the catalog's extensions that
// provide it.
type Need struct {
	Contract  string   `json:"contract"`
	Providers []string `json:"providers"`
}

// Command: the command that adds a provider of the need, each of the catalog's providers named.
func (n Need) Command() string { return AddCommand(n.Providers) }

// Thing: what the box has none of, in words ("harness", "repo host"), else the contract.
func (n Need) Thing() string {
	if w := needWords[n.Contract]; w != "" {
		return w
	}
	return "provider of " + n.Contract
}

var needWords = map[string]string{HarnessContract: "harness", RepoHostContract: "repo host"}

// AddCommand: "sudo abox ext add ID" for each of ids, joined by "or"; a literal ID when the catalog has none.
func AddCommand(ids []string) string {
	if len(ids) == 0 {
		return "sudo abox ext add ID"
	}
	adds := make([]string, len(ids))
	for i, id := range ids {
		adds[i] = "sudo abox ext add " + id
	}
	return strings.Join(adds, " or ")
}

// NoHarness: the one wording for a box with no harness, so (what follows from it) after it, then the command that adds
// each of the catalog's harnesses (never harness default, which picks among installed ones).
func NoHarness(cat Catalog, so string) string {
	return NoProvider(HarnessContract, cat.ProvidersOf(HarnessContract), so)
}

// NoProvider: the one wording for a box with no provider of contract k, so after it, then the command that adds each
// of providers.
func NoProvider(k string, providers []string, so string) string {
	return "This box has no " + Need{Contract: k}.Thing() + so + ". Run " + AddCommand(providers) + " to add one"
}

// ProvidersOf: the ids of the catalog's extensions that provide contract k, sorted. A harness is only a trusted one
// (IsHarness), as only a trusted extension may be one.
func (c Catalog) ProvidersOf(k string) []string {
	ids := []string{}
	for _, id := range c.IDs() {
		m := c[id]
		if _, ok := m.Provides[k]; ok && (k != HarnessContract || Trusted(m)) {
			ids = append(ids, id)
		}
	}
	return ids
}

// BoxNeeds: what the box lacks to start work, the one fact status and the web's overview read: each of AgentdNeeds that
// no installed extension (its recorded manifest, else the catalog's) provides, nor one configured (added, not applied
// yet: config sync applies it), with the catalog's providers of it; a contract the catalog has no provider of is no
// need, as nothing could be added (the doctor says a broken tree). A failed install provides nothing.
func BoxNeeds(cat Catalog, installed State, configured func(id string) bool) []Need {
	var out []Need
	for _, k := range AgentdNeeds {
		if ids := cat.ProvidersOf(k); len(ids) > 0 && !provided(cat, installed, configured, k) {
			out = append(out, Need{Contract: k, Providers: ids})
		}
	}
	return out
}

func provided(cat Catalog, installed State, configured func(id string) bool, k string) bool {
	for id, inst := range installed {
		if m := RecordedOr(inst, cat[id]); inst.Status != StatusFailed && m != nil {
			if _, ok := m.Provides[k]; ok {
				return true
			}
		}
	}
	for id, m := range cat {
		if _, ok := m.Provides[k]; ok && configured(id) {
			return true
		}
	}
	return false
}
