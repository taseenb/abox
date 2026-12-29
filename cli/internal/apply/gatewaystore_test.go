package apply

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The person's other stored credential, put first by git's store, does not make a new secret; a rotation then
// replaces only the gateway's line and keeps the other byte for byte.
func TestThePersonsOtherCredentialsAreKept(t *testing.T) {
	other := []byte("https://someone:tok3n@github.example\n")
	g := newGatewayWorld(t)
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	first := g.person(t)
	path := filepath.Join(g.home, box.GatewayCredentialsFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(bytes.Clone(other), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	g.r.calls = nil
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	if again := g.person(t); !bytes.Equal(again, first) || g.r.did("systemd-creds encrypt") {
		t.Fatalf("another line in the person's file made a new secret: %v", g.r.calls)
	}
	if err := os.Remove(box.GatewayFingerprintFile(g.b.P)); err != nil {
		t.Fatal(err)
	}
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	second := g.person(t)
	got, _ := os.ReadFile(path)
	if bytes.Equal(first, second) || !bytes.Equal(got, append(bytes.Clone(other), box.GatewayStoreLine("abox-dev", second)...)) {
		t.Fatalf("the rotation did not keep the person's other line (%d bytes)", len(got))
	}
	g.noLeak(t, second)
}

// A person's file without the gateway's line gets it first, before the person's lines.
func TestTheGatewaysLineGoesFirstInThePersonsFile(t *testing.T) {
	other := []byte("https://someone:tok3n@github.example")
	g := newGatewayWorld(t)
	path := filepath.Join(g.home, box.GatewayCredentialsFile)
	if err := os.WriteFile(path, other, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.b.ConvergeGateway(); err != nil {
		t.Fatal(err)
	}
	sec := g.person(t)
	if got, _ := os.ReadFile(path); !bytes.Equal(got, append(box.GatewayStoreLine("abox-dev", sec), other...)) {
		t.Fatalf("the person's file: %d bytes", len(got))
	}
}

// A person's file too large to read whole is left as it is: the gateway's secret is not written (an error says so),
// so none of the person's lines is lost.
func TestAPersonsFileTooLargeToKeepIsLeftAsItIs(t *testing.T) {
	line := []byte("https://someone:tok3n@github.example\n")
	big := bytes.Repeat(line, box.GatewayCredentialsMax/len(line)+1)
	g := newGatewayWorld(t)
	path := filepath.Join(g.home, box.GatewayCredentialsFile)
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.b.ConvergeGateway(); err == nil {
		t.Fatal("the gateway converged over a person's file too large to keep")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, big) {
		t.Fatalf("the person's file changed: %d bytes, want %d", len(got), len(big))
	}
}
