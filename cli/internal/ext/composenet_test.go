package ext

import (
	"strings"
	"testing"
)

// An extension's bridge: a name that the kernel takes (15 characters at most), always the same, and its own.
func TestAnExtensionsBridge(t *testing.T) {
	if got := Bridge("hindsight"); got != "abx-aa475625981" {
		t.Errorf("Memory's bridge %q", got)
	}
	seen := map[string]string{}
	for _, id := range []string{"a", "b", "redis-cache", "redis-cach", strings.Repeat("x", 32), strings.Repeat("x", 31) + "y"} {
		name := Bridge(id)
		if len(name) > 15 || !strings.HasPrefix(name, BridgePrefix) || name != Bridge(id) || seen[name] != "" {
			t.Errorf("%s: %q (also %q's)", id, name, seen[name])
		}
		seen[name] = id
	}
	if got := (&Manifest{ID: "a"}).ComposeBridge(); got != "" {
		t.Errorf("no Compose file: %q", got)
	}
}

// The file holds the one networks block: no other network, no other key in it, no service on another.
func TestTheComposeScanTakesOneNetwork(t *testing.T) {
	const svc = "services:\n  a:\n    image: x\n"
	const missing = "must hold this networks block and no other network, so that abox keeps the containers off the local network:\n\n" + ComposeNetworks
	const other = " is not in the one networks block that abox takes"
	const option = "networks:\n  default:\n    driver_opts:\n      com.docker.network.bridge.name: "
	service := func(lines string) string { return svc + lines + ComposeNetworks }
	for _, c := range []struct{ name, text, want string }{ // want "": accepted
		{"the block", svc + ComposeNetworks, ""},
		{"the block first", ComposeNetworks + "\n" + svc, ""},
		{"quoted, another message", svc + option + "\"${ABOX_BRIDGE:?no bridge}\"\n", ""},
		{"quoted keys", svc + "\"networks\":\n  'default':\n    \"driver_opts\":\n      \"com.docker.network.bridge.name\": ${ABOX_BRIDGE:?x} # abox's\n", ""},
		{"a service that names default", service("    networks:\n      - default\n"), ""},
		{"a service's settings on default", service("    networks:\n      default:\n        aliases:\n          - db\n"), ""},
		{"no network", service("    network_mode: none\n"), ""},
		{"a service, a volume or a variable called networks", "services:\n  networks:\n    image: x\n    environment:\n      networks: y\nvolumes:\n  networks: {}\n" + ComposeNetworks, ""},

		{"none", svc, missing},
		{"none, and no service has a network", svc + "    network_mode: none\n", missing},
		{"an empty networks", svc + "networks:\n", missing},
		{"an empty default", svc + "networks:\n  default:\n", missing},
		{"no driver option", svc + "networks:\n  default:\n    driver_opts:\n", missing},
		{"a flow", svc + "networks: {default: {driver_opts: {com.docker.network.bridge.name: \"${ABOX_BRIDGE:?x}\"}}}\n", "line 4: "},
		{"a flow, default's", svc + "networks:\n  default: {}\n", "line 5: "},
		{"another network", svc + ComposeNetworks + "  back:\n    internal: true\n", "line 8: back" + other},
		{"another network, empty", svc + "networks:\n  back:\n" + strings.TrimPrefix(ComposeNetworks, "networks:\n"), "line 5: back" + other},
		{"external", svc + ComposeNetworks + "    external: true\n", "line 8: external" + other},
		{"name", svc + ComposeNetworks + "    name: bridge\n", "line 8: name" + other},
		{"driver", svc + ComposeNetworks + "    driver: host\n", "line 8: driver" + other},
		{"attachable", svc + ComposeNetworks + "    attachable: true\n", "line 8: attachable" + other},
		{"ipam", svc + ComposeNetworks + "    ipam:\n      config:\n        - subnet: 10.0.0.0/8\n", "line 8: ipam" + other},
		{"enable_ipv6", svc + ComposeNetworks + "    enable_ipv6: true\n", "line 8: enable_ipv6" + other},
		{"another driver option", svc + ComposeNetworks + "      com.docker.network.bridge.gateway_mode_ipv4: routed\n", "line 8: com.docker.network.bridge.gateway_mode_ipv4" + other},
		{"another bridge", svc + option + "docker0\n", "line 7: com.docker.network.bridge.name: docker0" + other},
		{"the variable, not required", svc + option + "${ABOX_BRIDGE}\n", "line 7: com.docker.network.bridge.name: ${ABOX_BRIDGE}" + other},
		{"the variable, a default", svc + option + "${ABOX_BRIDGE:-docker0}\n", "line 7: com.docker.network.bridge.name"},
		{"the variable, unset only", svc + option + "${ABOX_BRIDGE?x}\n", "line 7: com.docker.network.bridge.name"},
		{"the variable, and more", svc + option + "${ABOX_BRIDGE:?x}0\n", "line 7: com.docker.network.bridge.name"},
		{"another variable", svc + option + "${BRIDGE:?x}\n", "line 7: com.docker.network.bridge.name"},
		{"a service on another", service("    networks:\n      - back\n"), "line 5: networks: back: a service is on the project's default network, and on no other"},
		{"a service on another, a key", service("    networks:\n      back:\n"), "line 5: networks: back: a service is on"},
		{"a service on another beside default", service("    networks:\n      - default\n      - back\n"), "line 6: networks: back: a service is on"},
		{"a service on a variable", service("    networks:\n      - ${NET:-default}\n"), "line 5: networks: ${NET:-default}: a service is on"},
		{"a service's flow", service("    networks: [back]\n"), "line 4: "},
	} {
		got := strings.Join(scanCompose("x", nil, c.text).out, "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// NoNetwork: Compose makes the project's network only when a service is on it, itself or through another service.
func TestAComposeFileWithNoNetwork(t *testing.T) {
	for text, want := range map[string]bool{
		"services:\n  a:\n    network_mode: none\n  b:\n    network_mode: service:a\n": true,
		"services:\n  a:\n    network_mode: none\n  b:\n    image: x\n":                false,
		"services:\n  a:\n    image: x\n  b:\n    network_mode: service:a\n":           false,
	} {
		c := scanCompose("x", nil, text+ComposeNetworks)
		if c.out != nil || c.apart() != want {
			t.Errorf("%q: apart %v, problems %q", text, c.apart(), c.out)
		}
	}
}
