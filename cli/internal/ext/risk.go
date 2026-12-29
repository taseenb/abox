package ext

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// An extension's risk level: the highest of its reasons, each a consent line. Only elevated and root-equivalent reasons
// are listed; everything else declared is low. A provided contract adds its own risk.provide line at its level, a
// consumed one its risk.consume line.

const (
	RiskLow      = "low"
	RiskElevated = "elevated"
	RiskRoot     = "root-equivalent"
)

type RiskReason struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type Risk struct {
	Level   string       `json:"level"`
	Reasons []RiskReason `json:"reasons"`
}

func riskRank(level string) int {
	return slices.Index([]string{RiskLow, RiskElevated, RiskRoot}, level)
}

// Risk: the level and reasons, root-equivalent first, each group in manifest order. A contract contracts cannot find
// adds nothing.
func (m *Manifest) Risk(contracts ContractLookup) Risk {
	var reasons []RiskReason
	add := func(level, format string, args ...any) {
		reasons = append(reasons, RiskReason{Level: level, Text: fmt.Sprintf(format, args...)})
	}
	if m.Capabilities != nil && m.Capabilities.Docker != nil {
		add(RiskRoot, "Docker engine access: its hooks and services drive the root Docker daemon, whose containers can mount the host")
	}
	if pk := m.Packages; pk != nil {
		switch {
		case pk.Repository != nil:
			add(RiskRoot, "an apt repository (%s): its packages' scripts run as root, now and at every upgrade", pk.Repository.where())
		case len(pk.Apt) > 0:
			add(RiskElevated, "apt packages from this box's sources (%d): their scripts run as root", len(pk.Apt))
		}
		if len(pk.Npm) > 0 {
			add(RiskElevated, "npm tarballs (%d) unpacked by root into /opt/abox/%s/, pinned by their integrity", len(pk.Npm), m.ID)
		}
		if len(pk.Units) > 0 {
			add(RiskElevated, "packaged units enabled: %s", strings.Join(pk.Units, ", "))
		}
	}
	for _, name := range m.ServiceNames() {
		if m.Services[name].Account() == AsRoot {
			add(RiskElevated, "service %s as root, in abox's sandbox: reads most of the system, writes only its own folders", name)
		}
	}
	for _, name := range m.ServiceNames() {
		if m.Services[name].Network {
			add(RiskElevated, "the network for its service %s", name)
		}
	}
	var netOps []string
	for _, name := range sortedKeys(m.Ops) {
		if m.Ops[name].Network {
			netOps = append(netOps, name)
		}
	}
	switch len(netOps) {
	case 0:
	case 1:
		add(RiskElevated, "the network for its op %s", netOps[0])
	default:
		add(RiskElevated, "the network for its ops %s", strings.Join(netOps, ", "))
	}
	for _, name := range sortedKeys(m.Models) {
		add(RiskElevated, "a provider key: model %s runs on one of the box's model providers, whose sealed API key %s", name, m.modelReaders(name))
	}
	for _, f := range m.Files {
		if len(f.URL) > 0 {
			add(RiskElevated, "a download: %s, pinned by its sha256", f.Target)
		}
	}
	for _, p := range m.AllPlugins() {
		add(RiskElevated, "the harness plugin %s for %s (%s, pinned by its sha256): code the harness runs, as the agents, "+
			"with what it holds, the model providers' keys included", p.Name, p.Harness, p.URL)
	}
	for _, name := range m.MCPServerNames() {
		add(RiskElevated, "an MCP server %s for the agents (%s): code the agents' harness runs, as the agents, with what "+
			"they hold but the model providers' keys", name, m.Agents.MCPServers[name].Run)
	}
	var reads []string
	for _, c := range m.Checks {
		for _, r := range c.Reads {
			reads = Add(reads, r)
		}
	}
	if len(reads) > 0 {
		add(RiskElevated, "a check reads files of the agents' home: %s", strings.Join(reads, ", "))
	}
	if writes := m.PageWrites(); len(writes) > 0 {
		add(RiskElevated, "a web page that may ask the admin helper: %s", strings.Join(writes, ", "))
	}
	for _, r := range m.contractRisks(contracts) {
		if r.Level != RiskLow {
			reasons = append(reasons, r)
		}
	}
	slices.SortStableFunc(reasons, func(a, b RiskReason) int { return riskRank(b.Level) - riskRank(a.Level) })
	r := Risk{Level: RiskLow, Reasons: reasons}
	if len(reasons) > 0 {
		r.Level = reasons[0].Level
	}
	if r.Reasons == nil {
		r.Reasons = []RiskReason{}
	}
	return r
}

func (m *Manifest) contractRisks(contracts ContractLookup) []RiskReason {
	if contracts == nil {
		return nil
	}
	var out []RiskReason
	for _, k := range sortedKeys(m.Provides) {
		if c, err := contracts(k); err == nil {
			out = append(out, RiskReason(c.Risk))
		}
	}
	for _, k := range sortedKeys(m.Consumes) {
		if c, err := contracts(k); err == nil {
			out = append(out, RiskReason(c.ConsumeRisk))
		}
	}
	return out
}

func (r *AptRepository) where() string {
	src, err1 := url.Parse(r.URL)
	key, err2 := url.Parse(r.Key)
	if err1 != nil || err2 != nil || key.Host == "" || key.Host == src.Host {
		return r.URL
	}
	return r.URL + ", with its key from " + key.Host
}
