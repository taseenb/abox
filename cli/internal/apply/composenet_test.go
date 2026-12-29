package apply

import (
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

var composed = &ext.Manifest{ID: "x", Name: "X", Compose: ext.ComposeFile}

func TestDocker28IsTheLeastForAComposeFile(t *testing.T) {
	for out, version := range map[string]string{ // the version that the refusal names; "": not refused
		"install ok installed\t5:27.5.1-1~ubuntu.24.04~noble\n": "27.5.1",
		"install ok installed\t20.10.24-3\n":                    "20.10.24",
		"hold ok installed\t5:27.5.1-1\n":                       "27.5.1",
		"hold ok installed\t5:28.0.1-1\n":                       "",
		"install ok installed\t5:28.0.0-1~debian.12~bookworm\n": "",
		"install ok installed\t5:29.1.3-1~ubuntu.26.04\n":       "",
		"deinstall ok config-files\t5:27.5.1-1\n":               "",
		"docker-ce\tinstall ok installed\n":                     "",
	} {
		run := &systest.FakeRunner{}
		run.On("dpkg-query").Prints(out)
		got := OldDocker(context.Background(), run, composed)
		if version == "" && got != "" || version != "" && (!strings.Contains(got, "X runs containers, which needs Docker 28 or later, and this box has Docker "+version+
			". Run sudo apt-get update, then sudo apt-get install --only-upgrade docker-ce ")) {
			t.Errorf("%q: %q", out, got)
		}
		if got = OldDocker(context.Background(), run, &ext.Manifest{ID: "x", Name: "X"}); got != "" {
			t.Errorf("no Compose file: %q", got)
		}
	}
	run := &systest.FakeRunner{}
	run.On("dpkg-query").Exits(1) // not installed: the docker extension installs the newest
	if got := OldDocker(context.Background(), run, composed); got != "" {
		t.Errorf("no Docker: %q", got)
	}
}

// A model's server that the firewall closes: an address, a local name, or a name that resolves to such an address.
func TestAModelsServerOnTheLocalNetwork(t *testing.T) {
	run := &systest.FakeRunner{}
	run.On("getent", "ahosts", "llm.corp.test").Prints("203.0.113.7 STREAM x\n10.1.2.3      STREAM\n")
	run.On("getent", "ahosts", "api.vendor.test").Prints("203.0.113.7     STREAM x\n2001:db8::7 STREAM\n")
	run.On("getent", "ahosts", "gone.test").Exits(2)
	for base, host := range map[string]string{
		"http://127.0.0.1:11434/v1":     "127.0.0.1",
		"http://192.168.1.20:11434/v1":  "192.168.1.20",
		"http://172.17.0.1:11434":       "172.17.0.1",
		"http://169.254.1.1/v1":         "169.254.1.1",
		"http://100.64.0.9/v1":          "100.64.0.9",
		"http://0.0.0.0:1/v1":           "0.0.0.0",
		"http://[::1]:11434/v1":         "::1",
		"http://[fd00::5]/v1":           "fd00::5",
		"http://[fe80::1%25eth0]/v1":    "fe80::1%eth0",
		"http://[::ffff:10.0.0.1]/v1":   "::ffff:10.0.0.1",
		"http://localhost:11434/v1":     "localhost",
		"http://host.docker.internal/":  "host.docker.internal",
		"http://NAS.local./v1":          "nas.local",
		"http://ollama:11434/v1":        "ollama",
		"https://llm.corp.test/v1":      "llm.corp.test (10.1.2.3)",
		"https://api.vendor.test/v1":    "",
		"https://gone.test/v1":          "",
		"https://203.0.113.7/v1":        "",
		"https://[2606:4700::1111]/v1/": "",
		"":                              "",
	} {
		if got := localHost(context.Background(), run, base); got != host {
			t.Errorf("%q: %q, want %q", base, got, host)
		}
	}
}
