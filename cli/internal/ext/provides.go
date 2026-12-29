package ext

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/contract"
)

// A provided contract: for each socket contract K that extension ID provides, the engine renders abox-ID-SLUG.socket,
// which systemd holds at /run/abox-svc/SLUG/ID.sock (root:abox-SLUG 0660, folder 0750 from the core's tmpfiles.d) and
// hands to the providing service (FileDescriptorName=SLUG). Core units join the groups they need and list the folder to
// find providers; root reads directly. {{provides.K}} is the provider's own endpoint, /run/ID/contracts/SLUG.sock, for
// a service run without a handed socket. URLContracts (memory@1) are served on the loopback instead (provides.K.url):
// the consumer, the harness's plugin in the agents' account, is in no provider's group, and the provider is a oneshot
// with no process to hand a socket to; health is asked over TCP.

const (
	// SvcRoot: the providers' sockets, /run/abox-svc/SLUG/ID.sock.
	SvcRoot        = "/run/abox-svc"
	SvcGroupPrefix = "abox-"
	// ProvideEnvPrefix: ABOX_PROVIDE_SLUG (trigger-1: ABOX_PROVIDE_TRIGGER_1), a provided contract's endpoint.
	ProvideEnvPrefix = "ABOX_PROVIDE_"
	ContractsFolder  = "contracts"
	// mkdirBin makes the contracts folder at each start (/bin: coreutils with or without merged /usr)
	mkdirBin = "/bin/mkdir"
)

// The registry's facts, read from the binary's copy of each contract.json (authoring/contracts, held equal to the
// registry by a test), so no list here repeats a contract's file.
var (
	// URLContracts: the registry's contracts served on a URL (transport url) by a oneshot provider; the others on a
	// socket.
	URLContracts []string
	// ProviderGroups: one group per socket contract (its group), made by install and update, removed by uninstall.
	ProviderGroups []string
	// ProviderAccounts: contracts whose provider runs as an account other than a system service's own
	// (provider_account): agent-harness@1's runs as the agents, rendered as a system unit run by that account. Every
	// other provider is a system service.
	ProviderAccounts map[string]string
	// CoreContracts: the contracts the core provides (provided_by core: run-state@1, agentd's), which an extension
	// consumes (consumes) and never provides.
	CoreContracts []string
)

func init() {
	r := registryFacts(authoring, initContracts)
	URLContracts, ProviderGroups, ProviderAccounts, CoreContracts = r.urls, r.groups, r.accounts, r.core
}

// registryLists: the registry's facts as lists, each in name order.
type registryLists struct {
	urls, groups, core []string
	accounts           map[string]string
}

// registryFacts: the transports, groups, provider accounts and core contracts of the contracts under dir of fsys, in
// name order. A contract that does not parse is the binary's own fault (TestEveryRegistryContractParses), so it panics.
func registryFacts(fsys fs.FS, dir string) registryLists {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		panic(err)
	}
	r := registryLists{accounts: map[string]string{}}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		c, err := contract.Load(func(name string) ([]byte, error) { return fs.ReadFile(fsys, filepath.ToSlash(name)) }, dir, e.Name())
		if err != nil {
			panic(err)
		}
		switch c.Transport {
		case contract.URL:
			r.urls = append(r.urls, e.Name())
		case contract.Socket:
			r.groups = append(r.groups, c.Group)
		}
		if c.ProviderAccount != "" {
			r.accounts[e.Name()] = c.ProviderAccount
		}
		if c.IsCore() {
			r.core = append(r.core, e.Name())
		}
	}
	return r
}

// agentsProvider: service name of m runs as the agents and provides such a contract: a system unit, not a user unit.
func (m *Manifest) agentsProvider(name string) bool {
	if m.Services[name].Account() != AsAgents {
		return false
	}
	for _, k := range m.ProvidedBy(name) {
		if ProviderAccounts[k] == AsAgents {
			return true
		}
	}
	return false
}

// HasAgentsProvider: one of m's services is an agents' provider.
func (m *Manifest) HasAgentsProvider() bool {
	return slices.ContainsFunc(m.ServiceNames(), m.agentsProvider)
}

// AgentsProvider: service name of m is an agents' provider (a system unit run as the agents).
func (m *Manifest) AgentsProvider(name string) bool { return m.agentsProvider(name) }

// userService: service name of m is an agents' user unit (as agents, providing no contract).
func (m *Manifest) userService(name string) bool {
	return m.Services[name].Account() == AsAgents && !m.agentsProvider(name)
}

// SvcFolder: /run/abox-svc/SLUG.
func SvcFolder(name string) string { return SvcRoot + "/" + contractSlug(name) }

// SvcSocket: /run/abox-svc/SLUG/ID.sock, what the core and root dial.
func SvcSocket(provider, name string) string { return SvcFolder(name) + "/" + provider + ".sock" }

// SvcGroup: abox-SLUG.
func SvcGroup(name string) string { return SvcGroupPrefix + contractSlug(name) }

// SocketUnit: abox-ID-SLUG.socket.
func SocketUnit(id, name string) string {
	return unitNamespace(id) + "-" + contractSlug(name) + ".socket"
}

// Endpoint: /run/P/contracts/SLUG.sock ({{provides.K}}).
func Endpoint(provider, name string) string {
	return ContractsDir(provider) + "/" + contractSlug(name) + ".sock"
}

// ContractsDir: /run/P/contracts.
func ContractsDir(provider string) string { return "/run/" + provider + "/" + ContractsFolder }

// ProvideEnv: the variable giving a providing service its endpoint of contract name.
func ProvideEnv(name string) string {
	return ProvideEnvPrefix + strings.ToUpper(strings.ReplaceAll(contractSlug(name), "-", "_"))
}

func contractSlug(name string) string {
	n, err := contract.ParseName(name)
	if err != nil {
		return strings.ReplaceAll(name, "@", "-")
	}
	return n.Slug()
}

// ProvidedBy: the contracts service name of m provides, sorted.
func (m *Manifest) ProvidedBy(name string) []string {
	var out []string
	for _, k := range sortedKeys(m.Provides) {
		if m.Provides[k].Service == name {
			out = append(out, k)
		}
	}
	return out
}

// ProviderUnit: the unit of p's service that serves k ("" when p does not provide k).
func (m *Manifest) ProviderUnit(k string) string {
	if m == nil {
		return ""
	}
	pr, ok := m.Provides[k]
	if !ok {
		return ""
	}
	return m.UnitBase(pr.Service) + ".service"
}

// HealthWait: seconds the converge waits for k's /health: the providing service's timeout, 0 for the engine's default.
func (m *Manifest) HealthWait(k string) Seconds {
	if m == nil {
		return 0
	}
	return m.Services[m.Provides[k].Service].Timeout
}

// Socketed: m serves k on a socket systemd holds (false for a URL provider).
func (m *Manifest) Socketed(k string) bool {
	pr, ok := m.Provides[k]
	return ok && pr.URL == ""
}

// SocketUnits: the socket units of m's provided contracts, sorted.
func (m *Manifest) SocketUnits() []string {
	var out []string
	for _, k := range sortedKeys(m.Provides) {
		if m.Socketed(k) {
			out = append(out, SocketUnit(m.ID, k))
		}
	}
	return out
}

// SocketService: the providing service unit hands its descriptor to; false when unit is none of m's.
func (m *Manifest) SocketService(unit string) (string, bool) {
	for _, k := range sortedKeys(m.Provides) {
		if m.Socketed(k) && SocketUnit(m.ID, k) == unit {
			return m.ProviderUnit(k), true
		}
	}
	return "", false
}

// ProvideURL: a URL provider's URL for k, options filled and held to the loopback (ProbeURL); "" for a socket contract.
func (m *Manifest) ProvideURL(k string, options map[string]any) (string, error) {
	pr, ok := m.Provides[k]
	if !ok || pr.URL == "" {
		return "", nil
	}
	return ProbeURL(pr.URL, options)
}

// ProvideLines: each contract m provides with its provide risk ("trigger@1: can start agent runs"), for the consent;
// contracts nil: the names alone.
func (m *Manifest) ProvideLines(contracts ContractLookup) []string {
	var out []string
	for _, k := range sortedKeys(m.Provides) {
		line := k
		if contracts != nil {
			if c, err := contracts(k); err == nil {
				line += ": " + c.Risk.Text
			}
		}
		out = append(out, line)
	}
	return out
}

// RegistryOf: the first-party contracts' folder of tree (/opt/abox/contracts on a box).
func RegistryOf(tree string) string { return filepath.Join(tree, contract.RegistryDir) }

// ProvidesEnv: ABOX_PROVIDE_SLUG=ENDPOINT per socket contract of m, sorted (for hooks and Compose files).
func ProvidesEnv(m *Manifest, root string) []string {
	var out []string
	for _, k := range sortedKeys(m.Provides) {
		if !m.Socketed(k) {
			continue
		}
		out = append(out, ProvideEnv(k)+"="+root+Endpoint(m.ID, k))
	}
	return out
}

// SingleProblems: a single contract (repo-host@1, memory@1) has one provider per box: each one that two or more of
// wanted provide is a problem naming them; a multi one (trigger@1, agent-harness@1) takes all.
func SingleProblems(cat Catalog, wanted []string, lookup ContractLookup) []string {
	var out []string
	providers := map[string][]string{}
	for _, id := range wanted {
		if m := cat[id]; m != nil {
			for k := range m.Provides {
				providers[k] = append(providers[k], id)
			}
		}
	}
	for _, k := range sortedKeys(providers) {
		ids := providers[k]
		if len(ids) < 2 {
			continue
		}
		if c, err := lookup(k); err != nil || c.Binding != contract.Single {
			continue
		}
		slices.Sort(ids)
		out = append(out, fmt.Sprintf("%s can have only one provider on a box, but %s provide it. Remove one of them first", k, strings.Join(ids, " and ")))
	}
	return out
}

func (r renderer) renderProvided(provided []string) map[string]string {
	out := map[string]string{}
	for _, k := range provided {
		socket := SocketUnit(r.m.ID, k)
		out[socket] = joinSections([][]string{
			{"# Written by abox from extension " + r.m.ID + "'s manifest (provides." + k + "): edit the manifest.", "[Unit]",
				"Description=" + r.m.ID + ": " + k + " (its socket)"},
			{"[Socket]", "ListenStream=" + r.in.Root + SvcSocket(r.m.ID, k), "SocketUser=root", "SocketGroup=" + SvcGroup(k),
				"SocketMode=0660", "DirectoryMode=0750", "Service=" + r.base() + ".service", "FileDescriptorName=" + contractSlug(k),
				"RemoveOnStop=yes"},
			{"[Install]", "WantedBy=sockets.target"},
		})
	}
	return out
}

// CoreLossLines: what the core loses when removing extension removed leaves a contract it provided with no provider
// among stays, said before the plan: agentd's line, then the chassis's commands'. A loss that changes nothing
// (memory@1) says nothing.
func CoreLossLines(doing string, removed *Manifest, cat Catalog, stays []string) []string {
	lost := func(k string) bool {
		if _, ok := removed.Provides[k]; !ok {
			return false
		}
		for _, id := range stays {
			if m := cat[id]; m != nil && id != removed.ID {
				if _, ok := m.Provides[k]; ok {
					return false
				}
			}
		}
		return true
	}
	var agentd []string
	if lost("repo-host@1") {
		agentd = append(agentd, "agentd waits for repo-host@1")
	}
	if lost("trigger@1") {
		agentd = append(agentd, "no event source remains")
	}
	var out []string
	if len(agentd) > 0 {
		out = append(out, doing+": "+strings.Join(agentd, "; "))
	}
	if lost("repo-host@1") {
		out = append(out, doing+": abox doctor and abox repos have no repo host to read (repo-host@1)")
	}
	return out
}
