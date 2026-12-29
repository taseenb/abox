package ext

import (
	"slices"
	"strings"
)

// A consumed contract: a core contract (provided_by core, run-state@1) that one of the extension's services reads.
//
//	"consumes": { "run-state@1": { "service": "watch" } },
//
// The core provides it on a socket systemd holds, /run/abox-svc/SLUG/core.sock (root:abox-SLUG 0660, folder 0750 from
// the core's tmpfiles.d). The consuming service, a long-running one of the extension's own account or root, gets the
// contract's group (SupplementaryGroups=, its own account's only: root needs none), the folder bound read-only into its
// sandbox (the folder, not the socket: the socket is made again each time agentd restarts, a bound file would stay the
// old one) and ABOX_CONSUME_SLUG, the socket's path. No other service, hook or op of the extension gets them.

// Consume: a core contract one of the extension's services reads.
type Consume struct {
	Service string `json:"service" schema:"required"`
}

const (
	// ConsumeEnvPrefix: ABOX_CONSUME_SLUG (run-state-1: ABOX_CONSUME_RUN_STATE_1), a consumed contract's socket.
	ConsumeEnvPrefix = "ABOX_CONSUME_"
	// CoreProvider: the core's socket in a contract's folder, /run/abox-svc/SLUG/core.sock.
	CoreProvider = "core"
)

// CoreSocket: /run/abox-svc/SLUG/core.sock, where the core serves core contract name.
func CoreSocket(name string) string { return SvcSocket(CoreProvider, name) }

// IsCoreFolder: slug is a core contract's (run-state-1): its folder under /run/abox-svc holds the core's socket alone.
func IsCoreFolder(slug string) bool {
	return slices.ContainsFunc(CoreContracts, func(k string) bool { return contractSlug(k) == slug })
}

// ConsumeEnv: the variable giving a consuming service the socket of contract name.
func ConsumeEnv(name string) string {
	return ConsumeEnvPrefix + strings.ToUpper(strings.ReplaceAll(contractSlug(name), "-", "_"))
}

// ConsumedBy: the contracts service name of m consumes, sorted.
func (m *Manifest) ConsumedBy(name string) []string {
	var out []string
	for _, k := range sortedKeys(m.Consumes) {
		if m.Consumes[k].Service == name {
			out = append(out, k)
		}
	}
	return out
}

func (m *Manifest) checkConsumes(p *problems) {
	for _, k := range sortedKeys(m.Consumes) {
		if err := knownContract(k); err != nil {
			p.add("consumes: %v", err)
			continue
		}
		if !slices.Contains(CoreContracts, k) {
			p.add("consumes.%s: an extension provides %s, for the core to use. An extension consumes only the core's own contracts: %s", k, k, strings.Join(CoreContracts, ", "))
			continue
		}
		at, name := "consumes."+k, m.Consumes[k].Service
		switch s, ok := m.Services[name]; {
		case name == "":
			p.add("%s.service is empty. Name the extension's service that reads it", at)
		case !ok:
			p.add("%s.service %q is not one of the extension's services", at, name)
		// the agents' account is in no group: nothing it runs reaches a core socket
		case s.Account() == AsAgents:
			p.add("%s.service: %s is an agents' service, which never joins the contract's group. Name a system service of the extension", at, name)
		case s.Kind() == ServiceOneshot:
			p.add("%s.service: %s is a oneshot service, gone once it has started. Name a long-running service, which reads %s while it runs", at, name, k)
		}
	}
}

// consumed: the contracts r's service consumes (none for an agents' service, which checkConsumes refuses).
func (r renderer) consumed() []string {
	if r.agents() || r.agentsProvider() {
		return nil
	}
	return r.m.ConsumedBy(r.name)
}

// consumedGroups: the groups of the contracts r's service consumes (SupplementaryGroups=, for its own account only).
func (r renderer) consumedGroups() []string {
	var out []string
	for _, k := range r.consumed() {
		out = append(out, SvcGroup(k))
	}
	return out
}

// consumedEnv: ABOX_CONSUME_SLUG="SOCKET" per contract r's service consumes.
func (r renderer) consumedEnv() []string {
	var out []string
	for _, k := range r.consumed() {
		out = append(out, `Environment="`+envEscaper.Replace(ConsumeEnv(k)+"="+r.in.Root+CoreSocket(k))+`"`)
	}
	return out
}

// sandbox: the extension's sandbox with the folders of the contracts r's service consumes.
func (r renderer) sandbox() Sandbox {
	s := *r.in.Sandbox
	s.Consumed = r.consumed()
	return s
}

// ConsumeLines: each contract m consumes with its consume risk ("run-state@1: reads the box's runs ..."), for the
// consent; contracts nil: the names alone.
func (m *Manifest) ConsumeLines(contracts ContractLookup) []string {
	var out []string
	for _, k := range sortedKeys(m.Consumes) {
		line := k
		if contracts != nil {
			if c, err := contracts(k); err == nil {
				line += ": " + c.ConsumeRisk.Text
			}
		}
		out = append(out, line)
	}
	return out
}
