package self_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cmds/self"
)

func TestAnUpdateSaysWhichWayItWentAndTheUndo(t *testing.T) {
	for _, c := range []struct {
		u    self.Updated
		want []string
	}{
		{self.Updated{From: "0.11.0", To: "0.11.1", Kept: "abox.prev", Action: "updated"},
			[]string{"abox updated here from 0.11.0 to 0.11.1. Run abox update --rollback to put the previous binary back\n"}},
		{self.Updated{From: "0.11.1", To: "0.11.0", Kept: "abox.prev", Action: "updated"},
			[]string{"abox downgraded here from 0.11.1 to 0.11.0. Run abox update --rollback to put the previous binary back\n"}},
		{self.Updated{From: "0.11.1", To: "0.11.0", Action: "would update"},
			[]string{"abox would be downgraded here from 0.11.1 to 0.11.0 (--dry-run"}},
		{self.Updated{From: "0.11.1", To: "0.11.0", Kept: "abox.prev", Action: "rolled back"},
			[]string{"abox is back to 0.11.0. The binary it replaced is kept as ", ". Run abox update --rollback again to go back to it\n"}},
		{self.Updated{From: "dev", To: "0.11.0", Kept: "abox.prev", Action: "updated"},
			[]string{"abox updated here from dev to 0.11.0. Run abox update --rollback to put the previous binary back\n"}},
	} {
		var b strings.Builder
		c.u.Human(&b, nil)
		for _, w := range c.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%+v: %q has no %q", c.u, b.String(), w)
			}
		}
	}
}
