package contract

import (
	"slices"
	"strings"
)

// Core is provided_by's one value: the core provides the contract (run-state@1, agentd's), on a socket systemd holds,
// and an extension's service may consume it (the manifest's consumes). With no provided_by, an extension provides it
// and only the core uses it.
const Core = "core"

// IsCore: the core provides c, so an extension may consume it and never provide it.
func (c *Contract) IsCore() bool { return c.ProvidedBy == Core }

// checkRisks: an extension's contract has risk.provide (what providing it allows), a core contract risk.consume (what
// consuming it allows), never the other; a core contract is a socket contract with no provider_account.
func checkRisks(add func(string, ...any), f fileForm) (provide, consume Risk) {
	want, other, r, o := "provide", "consume", f.Risk.Provide, f.Risk.Consume
	switch f.ProvidedBy {
	case "":
	case Core:
		want, other, r, o = "consume", "provide", f.Risk.Consume, f.Risk.Provide
		if f.Transport != Socket {
			add("provided_by %q: a core contract's transport is %q", Core, Socket)
		}
		if f.ProviderAccount != "" {
			add("provided_by %q: a core contract has no provider_account", Core)
		}
	default:
		add("provided_by %q is not %q (or no key)", f.ProvidedBy, Core)
	}
	if o != nil {
		add("risk.%s: this contract's risk is risk.%s (risk.provide for an extension's contract, risk.consume for a core one)", other, want)
	}
	if r == nil {
		add("risk.%s is missing", want)
		return Risk{}, Risk{}
	}
	if !slices.Contains(RiskLevels, r.Level) {
		add("risk.%s.level %q is not %s", want, r.Level, strings.Join(RiskLevels, ", "))
	}
	if why := textProblem(r.Text); why != "" {
		add("risk.%s.text %s", want, why)
	}
	if f.ProvidedBy == Core {
		return Risk{}, Risk(*r)
	}
	return Risk(*r), Risk{}
}
