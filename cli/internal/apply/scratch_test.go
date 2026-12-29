package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

func TestTheScratchCleanupConvergesInThePersonsAccountThenStays(t *testing.T) {
	g := newGatewayWorld(t)
	if err := g.b.ConvergeScratch(); err != nil {
		t.Fatalf("%v %s", err, g.err.String())
	}
	var both strings.Builder
	for _, name := range []string{box.ScratchServiceUnit, box.ScratchTimerUnit} {
		data, err := os.ReadFile(filepath.Join(g.b.P.Systemd, name))
		if err != nil {
			t.Fatal(err)
		}
		both.WriteString("## " + name + "\n" + strings.ReplaceAll(string(data), g.root, "<ROOT>"))
	}
	text := both.String()
	clitest.Golden(t, "scratch-units.txt", text)
	for _, want := range []string{"\nUser=abox-dev\n", "\nGroup=abox-dev\n", "\nType=oneshot\n", " -mmin +10080 ", " -xdev ",
		" -type d -empty -mmin +10080 -delete", "/project.*/scratch;", "exit $$rc'", "\nReadWritePaths=-<ROOT>/home/abox-dev/work\n", "\nPrivateNetwork=yes\n",
		"\nProtectSystem=strict\n", "\nProtectHome=tmpfs\n", "\nCapabilityBoundingSet=\n", "\nNoNewPrivileges=yes\n",
		"\nOnCalendar=daily\n", "\nRandomizedDelaySec=1h\n", "\nPersistent=true\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the units have no %q", want)
		}
	}
	for _, banned := range []string{"__ABOX_", "\nUser=root", "\nUser=" + g.b.P.User + "\n"} {
		if strings.Contains(text, banned) {
			t.Errorf("the units hold %q", banned)
		}
	}
	if !g.r.did("systemctl enable --now " + box.ScratchTimerUnit) {
		t.Errorf("the timer is not started: %v", g.r.calls)
	}
	in, _ := box.LoadInstance(g.b.S.FS, g.b.P.Instance)
	for _, name := range box.ScratchUnits() {
		if !slices.Contains(in.Units, name) {
			t.Errorf("%s is not recorded: %v", name, in.Units)
		}
	}
	g.r.active = true
	g.r.calls = nil
	if err := g.b.ConvergeScratch(); err != nil {
		t.Fatal(err)
	}
	if g.r.did("systemctl enable") || g.r.did("systemctl daemon-reload") {
		t.Errorf("a second run changed something: %v", g.r.calls)
	}
}

func TestATestRootWithoutThePersonsHomeGetsNoScratchCleanup(t *testing.T) {
	g := newGatewayWorld(t)
	if err := os.RemoveAll(g.home); err != nil {
		t.Fatal(err)
	}
	if err := g.b.ConvergeScratch(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.err.String(), "so abox did not install the scratch cleanup. Run sudo abox upgrade") {
		t.Errorf("no warning: %q", g.err.String())
	}
	for _, name := range box.ScratchUnits() {
		if _, err := os.Lstat(filepath.Join(g.b.P.Systemd, name)); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	if g.r.did("systemctl") {
		t.Errorf("systemctl ran: %v", g.r.calls)
	}
}
