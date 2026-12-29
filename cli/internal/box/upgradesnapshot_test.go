package box

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Frozen vectors (cli/testdata/upgrade-vectors.json); a failed edit leaves the file as it was.
func TestUpgradeSnapshotDocIsTheRecorded(t *testing.T) {
	const at, dir0 = "2026-11-14T01:02:03Z", "<BOX>/var/lib/abox/upgrades/20261114T010203Z"
	for _, v := range loadUpgradeVectors(t, "snapshot-doc") {
		var a struct {
			Name, To, Active, Enabled, Suffix string
			Admin, State, Dump                bool
		}
		if err := json.Unmarshal(v.Args, &a); err != nil {
			t.Fatal(err)
		}
		// the box's backup timer
		a.Active = strings.ReplaceAll(a.Active, "abox-hindsight-backup.timer", "abox-backup.timer")
		a.Enabled = strings.ReplaceAll(a.Enabled, "abox-hindsight-backup.timer", "abox-backup.timer")
		dir := dir0 + a.Suffix
		s := UpgradeSnapshot{At: at, From: "0.5.8-dev", To: a.To, Source: "<BOX>/src" + a.Suffix, Dir: dir}
		if s.To == "" {
			s.To = "unknown"
		}
		if a.Admin {
			s.AdminConfig = dir + "/admin-config.json"
		}
		if a.State {
			s.State = dir + "/state.json"
		}
		// Memory's unit is an extension's (the upgrade adds those from their records)
		want := strings.ReplaceAll(*v.Output, `"abox-hindsight-backup.timer"`, `"abox-backup.timer"`)
		want = strings.ReplaceAll(strings.ReplaceAll(want, `"abox-hindsight.service",`+"\n    ", ""), `,`+"\n    "+`"abox-hindsight.service"`, "")
		// the old poll timer: no unit of the box's
		want = strings.ReplaceAll(strings.ReplaceAll(want, `"abox-agentd.timer",`+"\n    ", ""), `,`+"\n    "+`"abox-agentd.timer"`, "")
		if a.Dump {
			s.Dumps = map[string]string{"hindsight": dir + "/data/hindsight"}
			want = strings.Replace(want, `"data_dump": "`+dir+`/backup/hindsight-20261114-010203.dump"`,
				`"data_dumps": {`+"\n"+`    "hindsight": "`+dir+`/data/hindsight"`+"\n"+`  }`, 1)
		} else {
			want = strings.Replace(want, `"data_dump": null`, `"data_dumps": {}`, 1)
		}
		for _, u := range UpgradeUnits("abox-opencode.service") {
			if strings.Contains(" "+a.Active+" ", " "+u+" ") {
				s.Active = append(s.Active, u)
			}
			if strings.Contains(" "+a.Enabled+" ", " "+u+" ") {
				s.Enabled = append(s.Enabled, u)
			}
		}
		if v.Output == nil || v.Status != 0 {
			t.Fatalf("%s: no record in the vectors (%d): %s", a.Name, v.Status, v.Stdout)
		}
		if got := string(Format(s.Doc())); got != want {
			t.Errorf("%s:\n got %s\nwant %s", a.Name, got, want)
		}
	}
}

func TestUpgradeSnapshotEditsAreTheRecorded(t *testing.T) {
	for _, class := range []string{"snapshot-status", "snapshot-field"} {
		for _, v := range loadUpgradeVectors(t, class) {
			var a struct {
				Name string   `json:"name"`
				Args []string `json:"args"`
			}
			if err := json.Unmarshal(v.Args, &a); err != nil {
				t.Fatal(err)
			}
			if v.Input == nil {
				if v.Output != nil {
					t.Errorf("%s %s: a record made from nothing", class, a.Name)
				}
				continue // no record, nothing done
			}
			var out []byte
			var write bool
			if class == "snapshot-status" {
				out, write = SnapshotSetStatus([]byte(*v.Input), a.Args[0], "2026-11-14T01:02:03Z")
			} else {
				out, write = SnapshotSetField([]byte(*v.Input), a.Args[0], a.Args[1])
			}
			got := *v.Input
			if write {
				got = string(out)
			}
			if got != *v.Output {
				t.Errorf("%s %s:\n got %q\nwant %q", class, a.Name, got, *v.Output)
			}
		}
	}
}

// The sockets that hold a service's port are the upgrade's units too: a snapshot records them, and a rollback starts each
// before its service.
func TestTheUpgradesUnitsHoldThePortsSockets(t *testing.T) {
	units := UpgradeUnits("")
	for _, u := range [][2]string{{GatewaySocketUnit, GatewayUnit}, {SecretsProxySocketUnit, SecretsProxyUnit}} {
		socket, service := slices.Index(units, u[0]), slices.Index(units, u[1])
		if socket < 0 || service < socket {
			t.Errorf("not %s, then %s: %v", u[0], u[1], units)
		}
	}
}

// A rollback stops every unit of abox's and starts the recorded ones: without this one, an owed restart never runs.
func TestTheUpgradesUnitsHoldTheOwedRestarts(t *testing.T) {
	if units := UpgradeUnits(""); !slices.Contains(units, RestartOwedPathUnit) {
		t.Errorf("no %s: %v", RestartOwedPathUnit, units)
	}
}
