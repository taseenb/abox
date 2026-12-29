package ext

import "testing"

// No manifest is trusted or a harness, an outside manifest that provides
// agent-harness@1 is neither (validate refuses it too: this is the second line), and Harnesses lists only the
// release's own.
func TestTrustedAndIsHarnessAreTheReleasesOwn(t *testing.T) {
	if Trusted(nil) || IsHarness(nil) {
		t.Error("no manifest is trusted or a harness")
	}
	provides := map[string]Provide{HarnessContract: {Service: "harness"}}
	outside := &Manifest{ID: "out", Origin: OriginOutside, Provides: provides}
	unset := &Manifest{ID: "unset", Provides: provides}
	own := &Manifest{ID: "own", Origin: OriginAbox, Provides: provides}
	plain := &Manifest{ID: "plain", Origin: OriginAbox}
	for _, m := range []*Manifest{outside, unset} {
		if Trusted(m) || IsHarness(m) {
			t.Errorf("%s (origin %q) is trusted or a harness", m.ID, m.Origin)
		}
	}
	if !Trusted(own) || !IsHarness(own) || !Trusted(plain) || IsHarness(plain) {
		t.Error("the release's own: trusted; a harness only with the contract")
	}
	if got := (Catalog{"out": outside, "unset": unset, "own": own, "plain": plain}).Harnesses(); len(got) != 1 || got[0] != "own" {
		t.Errorf("Harnesses: %v", got)
	}
}
