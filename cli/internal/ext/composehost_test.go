package ext

import (
	"slices"
	"strings"
	"testing"
)

// What makes the engine itself reach an address or a host path is refused: a variable that holds a whole volume, a log
// driver, an image's registry, a path that a container can turn into a link.
func TestTheComposeScanHoldsTheEngine(t *testing.T) {
	svc := func(lines ...string) string { return "services:\n  a:\n" + strings.Join(lines, "\n") + "\n" }
	vol := func(v string) string { return svc("    volumes:", "      - "+v) }
	logs := func(lines ...string) string { return svc(append([]string{"    logging:"}, lines...)...) }
	const variable = " holds a variable, whose value is known only when Compose runs"
	const flow = "a flow mapping or sequence ({…} or […]) holding or under"
	const inside = "whose container can put a link to any path of the host there"
	digest := "@sha256:" + strings.Repeat("a", 64)
	for _, c := range []struct{ name, text, want string }{ // want "": accepted
		// a volume
		{"a variable with the whole volume", vol("${V:-/:/host}"), `line 4: a bind mount of "${V:-/:/host}"` + variable},
		{"the same, quoted", vol(`"${V:-/:/host}"`), `a bind mount of "${V:-/:/host}"` + variable},
		{"a bare variable", vol("$V"), `a bind mount of "$V"` + variable},
		{"a braced variable", vol("${V}"), `a bind mount of "${V}"` + variable},
		{"a variable that ends the source", vol("${V:-/etc:}/host"), `a bind mount of "${V:-/etc:}/host"` + variable},
		{"a path and a variable", vol("/etc${V}"), `a bind mount of "/etc${V}"` + variable},
		{"a job's", "jobs:\n  a:\n    volumes:\n      - ${V}\n", `line 4: a bind mount of "${V}"` + variable},
		{"long, a variable source", svc("    volumes:", "      - type: bind", "        source: ${V}"), `line 5: a bind mount of "${V}"` + variable},
		{"long, a variable type", svc("    volumes:", "      - type: ${T}", "        source: /"), `line 4: type: "${T}" holds a variable`},
		{"named and anonymous volumes", svc("    volumes:", "      - d:/x", "      - /x", "      - d${X:-}:/y", "      - e:${T}"), ""},

		// the log driver
		{"journald", logs("      driver: journald"), ""},
		{"json-file, with options", logs("      options:", "        max-size: 10m", "      driver: \"json-file\" # kept"), ""},
		{"local and none", logs("      driver: local", "  b:", "    logging:", "      driver: 'none'"), ""},
		{"names of the author's", "services:\n  logging:\n    command: [\"x\"]\n    environment:\n      logging: gelf\n", ""},
		{"gelf", logs("      driver: gelf", "      options:", "        gelf-address: udp://192.168.1.5:12201"), "line 4: logging: the driver gelf " + composeLogRule},
		{"syslog, a pre_start step's", svc("    pre_start:", "      - logging:", "          driver: syslog"), "line 5: logging: the driver syslog "},
		{"another case", logs("      driver: GELF"), "the driver GELF "},
		{"no driver", logs("      options:", "        gelf-address: udp://1.1.1.1:1"), "line 3: logging " + composeLogRule},
		{"nothing", logs(), "line 3: logging " + composeLogRule},
		{"an empty flow", svc("    logging: {}"), "line 3: logging " + composeLogRule},
		{"a flow", svc("    logging: {driver: gelf}"), "line 3: logging " + composeLogRule},
		{"a flow of a service", "services:\n  a: {logging: {driver: gelf}}\n", "line 2: " + flow},
		{"a variable driver", logs("      driver: ${D:-journald}"), `line 4: driver: "${D:-journald}" holds a variable`},
		{"a driver on the next line", logs("      driver:", "        gelf"), "line 4: driver: give its value on its line"},

		// an image's registry
		{"images of the internet", svc("    image: redis:8", "  b:", "    image: ghcr.io/x/y:1"+digest, "  c:", "    image: \"library/redis:${TAG:-8}\"",
			"  d:", "    image: registry.example.com:5000/x"), ""},
		{"an image that abox gives", svc("    image: ${ABOX_IMAGE_REDIS:?the image missing}", "  b:", "    image: \"${ABOX_IMAGE_REDIS}\""), ""},
		{"a registry on the local network", svc("    image: 192.168.1.1:5000/x"), "line 3: image: 192.168.1.1:5000/x comes from 192.168.1.1, on the box or its local network"},
		{"a registry on the box", svc("    image: localhost/x"), "image: localhost/x comes from localhost,"},
		{"IPv6", svc("    image: \"[fd00::1]:5000/x\""), "comes from [fd00::1],"},
		{"a local name", svc("    image: nas.lan/x"), "comes from nas.lan,"},
		{"a name with no dot", svc("    image: nas:5000/x"), "comes from nas,"},
		{"a variable registry", svc("    image: ${R:-192.168.1.1:5000/x}"), `line 3: image: "${R:-192.168.1.1:5000/x}" may take its registry from a variable`},
		{"abox's with a default", svc("    image: ${ABOX_IMAGE_X:-192.168.1.1/x}"), "may take its registry from a variable"},
		{"a mounted image", svc("    volumes:", "      - type: image", "        source: 10.0.0.1/x"), "line 5: image: 10.0.0.1/x comes from 10.0.0.1,"},
		{"credential_spec", svc("    credential_spec:", "      file: x.json"), "line 3: credential_spec makes the engine read"},

		// a path that another container can turn into a link
		{"folders beside each other", svc("    volumes:", "      - /var/lib/x/a:/a", "      - /var/lib/x/ab:/b", "    env_file: /var/lib/x/x.env", "  b:", "    env_file: /var/lib/x/x.env"), ""},
		{"a bind below another", svc("    volumes:", "      - /var/lib/x/a:/d", "  b:", "    volumes:", "      - /var/lib/x/a/link:/host"),
			"line 7: /var/lib/x/a/link is below the bind mount of /var/lib/x/a (line 4), " + inside},
		{"the lower one first, long", svc("    volumes:", "      - type: bind", "        source: /var/lib/x/a/b", "      - /var/lib/x:/d"),
			"line 5: /var/lib/x/a/b is below the bind mount of /var/lib/x (line 6), " + inside},
		{"the same folder", svc("    volumes:", "      - /var/lib/x/a:/a", "  b:", "    volumes:", "      - /var/lib/x/a:/b"), ""},
		{"an env_file", svc("    env_file: /var/lib/x/a/x.env", "    volumes:", "      - /var/lib/x/a:/a"), "line 3: /var/lib/x/a/x.env is below"},
		{"a secret", svc("    volumes:", "      - /var/lib/x/a:/a") + "secrets:\n  s:\n    file: /var/lib/x/a/s\n", "line 7: /var/lib/x/a/s is below"},
	} {
		got := strings.Join(scanComposeText("x", nil, c.text), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// each says its problem once
	for _, text := range []string{svc("    logging: {}"), vol("${V}"), svc("    volumes:", "      - /var/lib/x/a:/a", "      - /var/lib/x/a/b:/b")} {
		if got := scanComposeText("x", nil, text); len(got) != 1 {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// The paths that must not be a link: from below the extension's data folder down to each host path, not the folder itself.
func TestAComposeFilesSteps(t *testing.T) {
	const text = "services:\n  a:\n    volumes:\n      - /var/lib/x/a/b:/b\n      - /var/backups/x:/k\n      - /srv/x/c:/c\n      - /run/x/contracts:/s\n    env_file: /var/lib/x/a/x.env\n"
	c := scanCompose("x", []string{"/srv/x", "/var/lib/x/a"}, text+ComposeNetworks)
	want := []string{"/var/lib/x/a", "/var/lib/x/a/b", "/srv/x/c", "/run/x/contracts", "/var/lib/x/a/x.env"}
	if got := c.steps(); c.out != nil || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Errorf("%q, want %q (%q)", got, want, c.out)
	}
}

// abox pulls the manifest's images itself: none from the box or its local network.
func TestAManifestsImageFromTheLocalNetwork(t *testing.T) {
	for ref, bad := range map[string]bool{"ghcr.io/x/y:1": false, "redis:8": false, "registry.example.com:5000/x:1": false,
		"192.168.1.1:5000/x:1": true, "localhost:5000/x:1": true, "nas.local/x:1": true} {
		ref += "@sha256:" + strings.Repeat("a", 64)
		m := &Manifest{ID: "x", Requires: []string{DockerExtension}, Capabilities: &Capabilities{Docker: &DockerAccess{Images: map[string]string{"i": ref}}}}
		got := strings.Contains(strings.Join(m.Check("x", func(string) bool { return true }), "\n"), "on the box or its local network")
		if got != bad {
			t.Errorf("%s: refused %v", ref, got)
		}
	}
}
