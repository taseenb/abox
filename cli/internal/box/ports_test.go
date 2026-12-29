package box

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Every port a box listens on is inside its block, which a client's local ports stay out of.
func TestEveryBoxPortIsInTheBlock(t *testing.T) {
	p := resolve(t, nil, nil)
	for name, port := range map[string]int{
		"HarnessPort": p.HarnessPort, "WebPort": p.WebPort, "SecretsProxyPort": SecretsProxyPort,
		"GatewayPort": GatewayPort, "DevHarnessPort": DevHarnessPort,
	} {
		if !InPortBlock(port) {
			t.Errorf("%s %d is outside a box's own ports %s", name, port, PortBlockWords())
		}
	}
	if InPortBlock(PortBlockFirst-1) || InPortBlock(PortBlockLast+1) || PortBlockWords() != "49380-49389" {
		t.Errorf("the block is %s", PortBlockWords())
	}
}

// The firewall closes the pages' ports to the held accounts, and its unit keeps the kernel from giving one by chance.
func TestTheFirewallHoldsThePagesPorts(t *testing.T) {
	block := fmt.Sprintf("%d-%d", PageBlockFirst, PageBlockLast)
	for file, wants := range map[string][]string{
		FirewallFile("../../.."): {"    tcp sport " + block + " tcp flags & (syn | ack) == (syn | ack) goto pages ", "    meta skuid != $held accept\n    drop "},
		"../../../systemd/" + FirewallUnit: {"\nExecStart=-/bin/sh -c 'f=/proc/sys/net/ipv4/ip_local_reserved_ports; ", "\nExecReload=-/bin/sh -c 'f=/proc/sys/net/ipv4/ip_local_reserved_ports; ",
			"own=$$(cat ", "$$own,}" + block + `" > "$$f"'`},
	} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s has no %q", file, want)
			}
		}
	}
}
