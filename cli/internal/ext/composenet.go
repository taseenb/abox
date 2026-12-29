package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
)

// An extension's containers are on one network, their project's default one, whose bridge has a name of abox's: the
// firewall's table (config/firewall.nft) closes the box and the local network to every bridge that begins with
// BridgePrefix. The name is in the author's own Compose file, as ${ABOX_BRIDGE}: a command that reads the file keeps
// it, and Compose stops when the variable is not set.

const (
	// BridgePrefix begins the name of each extension's bridge, and of no other.
	BridgePrefix = "abx-"
	// BridgeEnv: the bridge's variable, given beside COMPOSE_PROJECT_NAME.
	BridgeEnv = "ABOX_BRIDGE"
	// BridgeOption: the network's driver option that names its bridge.
	BridgeOption = "com.docker.network.bridge.name"
	// ComposeNetworks: the one networks block that a Compose file holds.
	ComposeNetworks = "networks:\n  default:\n    driver_opts:\n      " + BridgeOption + ": ${" + BridgeEnv + ":?abox sets it}\n"
)

// Bridge: the bridge of extension id's network. A bridge's name has at most 15 characters and an id up to 32, so the
// name holds a part of the id's hash.
func Bridge(id string) string {
	sum := sha256.Sum256([]byte(id))
	return BridgePrefix + hex.EncodeToString(sum[:])[:11]
}

// ComposeBridge: the bridge of m's network; "" without a Compose file.
func (m *Manifest) ComposeBridge() string {
	if m.ComposeProject() == "" {
		return ""
	}
	return Bridge(m.ID)
}

// NoNetwork: no service of m's Compose file is on the project's network (each has network_mode: none, or shares such a
// service's), so Compose makes none.
func (m *Manifest) NoNetwork() bool { return m.composeApart }

var (
	// the keys from the file's top to the bridge's name
	composeNetworkPath = []string{"networks", "default", "driver_opts", BridgeOption}
	// ${ABOX_BRIDGE:?MESSAGE}: without :? an unset or empty variable would leave the name out
	composeBridgeVar = regexp.MustCompile(`^\$\{` + BridgeEnv + `:\?[^${}]*\}$`)
)

// networkKey reads a key of the top-level networks (true: it was one): each is ComposeNetworks's or refused.
func (c *composeScan) networkKey(n int, parent *composeFrame, key, value string) bool {
	if parent == nil && key != composeNetworkPath[0] || parent != nil && !c.underNetworks() {
		return false
	}
	depth := len(c.stack)
	for i, f := range c.stack {
		if f.item || i >= len(composeNetworkPath) || f.key != composeNetworkPath[i] {
			return true // under a key that was refused
		}
	}
	v, ok := unquoteCompose(value)
	switch {
	case depth >= len(composeNetworkPath) || key != composeNetworkPath[depth]:
		c.networkProblem(n, "%s", key)
	case depth < len(composeNetworkPath)-1 && value != "":
		c.networkProblem(n, "%s: %s", key, value)
	case depth == len(composeNetworkPath)-1 && (!ok || !composeBridgeVar.MatchString(v)):
		c.networkProblem(n, "%s: %s", key, value)
	case depth == len(composeNetworkPath)-1:
		c.checked, c.bridged = n, true
	}
	return true
}

func (c *composeScan) networkProblem(n int, what string, args ...any) {
	c.unbridged = true
	c.add(n, what+" is not in the one networks block that abox takes", args...)
}

// underNetworks: inside the file's top-level networks.
func (c *composeScan) underNetworks() bool {
	return len(c.stack) > 0 && c.parentKey(c.stack[0]) == composeNetworkPath[0]
}

// serviceNetworks: f is a service's networks, or an item of theirs.
func (c *composeScan) serviceNetworks(f *composeFrame) bool {
	if f == nil {
		return false
	}
	i := slices.Index(c.stack, f)
	if f.item {
		i--
	}
	return i > 0 && c.parentKey(c.stack[i]) == "networks" && c.composePlace(c.stack[i-1]) == "container"
}

func (c *composeScan) serviceNetwork(n int, value string) {
	if v, ok := unquoteCompose(value); !ok || v != "default" {
		c.add(n, "networks: %s: a service is on the project's default network, and on no other. Leave networks out of the service", value)
	}
}

// closeNetworks, at the file's end: the block is there, with nothing else beside it. The message prints it.
func (c *composeScan) closeNetworks() {
	if c.bridged && !c.unbridged {
		return
	}
	c.out = append(c.out, "must hold this networks block and no other network, so that abox keeps the containers off the local network:\n\n"+
		ComposeNetworks)
}

// apart: no service is on the project's network (Manifest.NoNetwork).
func (c *composeScan) apart() bool {
	return len(c.services) > 0 && !slices.ContainsFunc(c.services, func(s string) bool { return !slices.Contains(c.modes, s) })
}

// networkMode notes a service with a network_mode. Each mode that passes (none, service:NAME) leaves the project's
// network: a service whose network is shared is itself on it, or not.
func (c *composeScan) networkMode(key string) {
	if key == "network_mode" && len(c.stack) == 2 && c.parentKey(c.stack[0]) == "services" {
		c.modes = append(c.modes, c.stack[1].key)
	}
}
