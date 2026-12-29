package box

import "fmt"

// A box's own loopback ports are one block: the agents' harness (HarnessPort, 49380), the web (WebPort, 49381), the
// secrets proxy (SecretsProxyPort), the gateway (GatewayPort), the person's harness server (DevHarnessPort) and the
// harness's ask server (49385: a second server of the agents' harness service, which answers `abox ask` alone), the
// rest kept for later ones. A VM on a client's machine (Lima) forwards its loopback ports to the client's 127.0.0.1, so
// a client never gives a box's tunnel a port inside the block (remote.FirstWebPort is above it).
const (
	PortBlockFirst = 49380
	PortBlockLast  = 49389
)

// The ports of a person's computer where the web UI of their first ten boxes opens (remote.FirstWebPort). No program of
// the agents or the sessions answers on them (config/firewall.nft), as a VM's tool would forward it to the same ports.
const (
	PageBlockFirst = PortBlockLast + 1
	PageBlockLast  = PageBlockFirst + 9
)

// InPortBlock: port is one of a box's own ports.
func InPortBlock(port int) bool { return port >= PortBlockFirst && port <= PortBlockLast }

// PortBlockWords names the block for a person: "49380-49389".
func PortBlockWords() string { return fmt.Sprintf("%d-%d", PortBlockFirst, PortBlockLast) }
