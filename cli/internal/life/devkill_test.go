package life

import (
	"strings"
	"testing"
)

func TestRemoveDevKillsThePersonsProcessesBeforeUserdel(t *testing.T) {
	w, dev, others := devWorld(t)
	if _, err := dev.EnsureDev(w.record, others...); err != nil {
		t.Fatal(err)
	}
	dev.Test = false
	if err := dev.RemoveDev("abox-dev"); err != nil {
		t.Fatal(err)
	}
	kill, del := -1, -1
	for i, c := range w.run.Calls() {
		switch {
		case c == "pkill -KILL -U 1003" && kill < 0:
			kill = i
		case strings.HasPrefix(c, "userdel --remove abox-dev") && del < 0:
			del = i
		}
	}
	if kill < 0 || del < 0 || kill > del {
		t.Errorf("pkill at %d, userdel at %d: %v", kill, del, w.run.Calls())
	}
}
