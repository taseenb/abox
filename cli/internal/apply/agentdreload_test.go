package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// agentd's reload: abox's digest of the four files equals agentd's, and abox waits for the answer to its own signal.

type reloadVector struct {
	Name   string            `json:"name"`
	Files  map[string]string `json:"files"`
	Digest string            `json:"digest"`
}

func reloadVectors(t *testing.T) []reloadVector {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo(t), "cli", "testdata", "reload-digest-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []reloadVector `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Cases) < 6 {
		t.Fatalf("the vectors: %v (%d cases)", err, len(doc.Cases))
	}
	return doc.Cases
}

func vectorFiles(v reloadVector) map[string][]byte {
	files := map[string][]byte{}
	for k, text := range v.Files {
		files[k] = []byte(text)
	}
	return files
}

// The runner's vectors (runner/test/reload.test.ts) give the same digests here; the box's digest reads agentd's unit
// paths and socket listing.
func TestTheReloadDigestIsAgentds(t *testing.T) {
	for _, v := range reloadVectors(t) {
		if got := ReloadDigest(vectorFiles(v)); got != v.Digest {
			t.Errorf("%s: %s, agentd's %s", v.Name, got, v.Digest)
		}
	}
	every := reloadVectors(t)[0]
	if len(every.Files) != len(ReloadInputs) {
		t.Fatalf("the first vector is not every input: %q", every.Name)
	}
	w, _ := coreWorld(t)
	for input, path := range map[string]string{"config": w.b.P.ConfigDeployed, "capacity": box.CapacityFile(w.b.P),
		"provider-env": box.ProviderEnvFile(w.b.P)} {
		writeFile(t, path, every.Files[input])
	}
	for _, line := range strings.Fields(every.Files["providers"]) {
		writeFile(t, filepath.Join(w.b.P.Root+ext.SvcRoot, filepath.FromSlash(line)), "")
	}
	if got, want := w.b.agentdReloadDigests(), []string{every.Digest}; !slices.Equal(got, want) {
		t.Errorf("the box's digests %q, want %q", got, want)
	}
}

// reloadWorld: coreWorld whose agentd answers reloads, on a clock the wait's sleep moves; answer may write agentd's status.
func reloadWorld(t *testing.T, answer func(w *world, sleeps int, at time.Time)) (*world, func() []string, *int) {
	t.Helper()
	w, f := coreWorld(t)
	w.env["ABOX_TEST_AGENTD_RELOAD"] = "1"
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	w.b.S.Now = func() time.Time { return now }
	sleeps := 0
	old := sleep
	sleep = func(d time.Duration) {
		now = now.Add(d)
		sleeps++
		answer(w, sleeps, now)
	}
	t.Cleanup(func() { sleep = old })
	provide(t, w, "trigger-1", "github")
	provide(t, w, "repo-host-1", "github")
	w.b.RecordCoreUnit(agentUnit)
	writeFile(t, box.CapacityFile(w.b.P), `{"slots": 3, "computed": 2, "limited_by": "cores", "override": 3}`+"\n")
	mark := len(f.Calls())
	run := func() []string {
		now = now.Add(time.Second)
		w.out.Reset()
		w.err.Reset()
		_, err := w.b.SettleCore(CoreSettle{Before: w.b.CoreBefore()})
		got := actions(f, mark)
		if err != nil {
			got = append(got, "error: "+err.Error())
		}
		return got
	}
	return w, run, &sleeps
}

func reloadStatus(t *testing.T, w *world, at time.Time, digest, refused string) {
	t.Helper()
	r := map[string]string{"at": at.UTC().Format("2006-01-02T15:04:05.000Z07:00"), "digest": digest}
	if refused != "" {
		r["error"] = refused
	}
	data, _ := json.Marshal(map[string]any{"state": "idle", "runs": []any{}, "reload": r})
	writeStatus(t, w, string(data))
}

func TestAgentdsReloadIsDoneWhenItSaysSo(t *testing.T) {
	const reload, restart = "reload " + agentUnit, "restart " + agentUnit
	const why = "reload refused: /etc/abox/config.json: limits.max_parallel_runs must be \"auto\" or a whole number from 1 to 16"
	own := func(w *world) string { return w.b.agentdReloadDigests()[0] }
	for _, c := range []struct {
		name   string
		before string
		answer func(w *world, sleeps int, at time.Time)
		want   []string
		said   string
		owed   string
		slept  int // at least
	}{
		{"applied at its next tick", "", func(w *world, n int, at time.Time) {
			if n == 2 {
				reloadStatus(t, w, at, own(w), "")
			}
		}, []string{reload}, "   abox-agentd.service reloaded\n", "", 2},
		{"an earlier reload's answer is not this one's", "applied", func(w *world, n int, at time.Time) {
			if n == 3 {
				reloadStatus(t, w, at, own(w), "")
			}
		}, []string{reload}, "   abox-agentd.service reloaded\n", "", 3},
		{"an earlier refusal is not this one's", "refused", func(w *world, n int, at time.Time) {
			if n == 2 {
				reloadStatus(t, w, at, own(w), "")
			}
		}, []string{reload}, "   abox-agentd.service reloaded\n", "", 2},
		{"refused: the apply fails with agentd's words, the reload owed, no restart", "", func(w *world, n int, at time.Time) {
			if n == 1 {
				// the digest of the very files abox wrote: the error is read first
				reloadStatus(t, w, at, own(w), why)
			}
		}, []string{reload, "error: agentd refused the reload: /etc/abox/config.json: limits.max_parallel_runs must be \"auto\" or a whole " +
			"number from 1 to 16. The values in force stay"}, "", ext.OweReload, 1},
		{"no answer in 30 s: one restart, said", "", func(*world, int, time.Time) {}, []string{reload, restart},
			"abox: warning: abox-agentd.service did not answer the reload within 30 s. Restarting it\n", "", 120},
		{"an answer from other files: the same", "", func(w *world, n int, at time.Time) {
			reloadStatus(t, w, at, "sha256:"+strings.Repeat("1", 64), "")
		}, []string{reload, restart}, "abox: warning: abox-agentd.service did not answer the reload within 30 s. Restarting it\n", "", 120},
		{"an agentd that lists no provider while the box has one: not this reload's answer, restarted", "", func(w *world, n int, at time.Time) {
			files := map[string][]byte{"config": w.b.reloadInput(w.b.P.ConfigDeployed), "capacity": w.b.reloadInput(box.CapacityFile(w.b.P)),
				"provider-env": w.b.reloadInput(box.ProviderEnvFile(w.b.P))}
			reloadStatus(t, w, at, ReloadDigest(files), "")
		}, []string{reload, restart}, "abox: warning: abox-agentd.service did not answer the reload within 30 s. Restarting it\n", "", 120},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, run, sleeps := reloadWorld(t, c.answer)
			earlier := w.b.now().Add(-time.Minute)
			switch c.before {
			case "applied":
				reloadStatus(t, w, earlier, own(w), "")
			case "refused":
				reloadStatus(t, w, earlier, own(w), why)
			}
			if got := run(); !slices.Equal(got, c.want) {
				t.Errorf("did %q, want %q\n%s%s", got, c.want, w.out.String(), w.err.String())
			}
			if said := w.out.String() + w.err.String(); !strings.Contains(said, c.said) {
				t.Errorf("not said %q:\n%s", c.said, said)
			}
			if *sleeps < c.slept {
				t.Errorf("waited %d polls, at least %d", *sleeps, c.slept)
			}
			if *sleeps > int(AgentdReloadWait/reloadPoll)+1 {
				t.Errorf("waited %d polls: past the 30 s", *sleeps)
			}
			if rec := coreRecord(t, w, agentUnit); rec.Owed != c.owed {
				t.Errorf("owed %q, want %q", rec.Owed, c.owed)
			}
			if c.owed == "" && !w.b.CoreUnitSettled(agentUnit) {
				t.Error("agentd's record is not what it runs with")
			}
		})
	}
}

// A refusal fails the apply after every unit is settled; the next apply reloads again (the reload is owed).
func TestARefusedReloadFailsTheApplyAndIsOwed(t *testing.T) {
	refuse := true
	w, run, _ := reloadWorld(t, func(w *world, n int, at time.Time) {
		if refuse {
			reloadStatus(t, w, at, "sha256:"+strings.Repeat("0", 64), "reload refused: /etc/abox/capacity.json is not valid JSON")
		} else {
			reloadStatus(t, w, at, w.b.agentdReloadDigests()[0], "")
		}
	})
	if got := run(); len(got) != 2 || got[1] != "error: agentd refused the reload: /etc/abox/capacity.json is not valid JSON. The values in force stay" {
		t.Fatalf("%q", got)
	}
	refuse = false
	got := run()
	if want := []string{"reload " + agentUnit, "reload " + agentUnit}; !slices.Equal(got, want) {
		t.Errorf("the next apply: %q, want %q", got, want)
	}
	if !strings.Contains(w.out.String(), "   abox-agentd.service: reload (capacity, owed by an earlier apply)\n") {
		t.Errorf("%s", w.out.String())
	}
	if !w.b.CoreUnitSettled(agentUnit) {
		t.Errorf("not settled: %+v", coreRecord(t, w, agentUnit))
	}
}
