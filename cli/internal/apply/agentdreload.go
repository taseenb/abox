package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// agentd's reload: systemctl reload sends SIGHUP; at its next tick agentd re-reads its configuration, capacity and
// provider env, lists the providers' sockets (/run/abox-svc), applies them or refuses them all, and writes status.json's
// reload {at, digest, error?}. abox waits for the answer to its own signal: a reload at or after it whose digest matches
// abox's own of the same four inputs. A refusal fails the apply with agentd's words (values in force stay); no answer
// within AgentdReloadWait restarts agentd once.

// AgentdReloadWait is how long abox waits for agentd's answer: two 15 s ticks and a margin.
const AgentdReloadWait = 30 * time.Second

const reloadPoll = 250 * time.Millisecond

const reloadRefusedPrefix = "reload refused: "

// AgentdReload is status.json's reload: agentd's last reload, applied or refused.
type AgentdReload struct {
	At     string `json:"at"`
	Digest string `json:"digest"`
	// Error: "reload refused: WHY" when agentd refused (the values in force stay).
	Error string `json:"error,omitempty"`
}

// ReloadRefused is agentd's refusal of a reload; the apply fails with it.
type ReloadRefused struct{ Why string }

func (e *ReloadRefused) Error() string {
	return "agentd refused the reload: " + strings.TrimPrefix(e.Why, reloadRefusedPrefix) + ". The values in force stay"
}

// ReadAgentdReload reads status.json's reload since agentd's start, through the service account's home (never a link
// out of it, at most 1 MiB).
func ReadAgentdReload(p box.Paths) (AgentdReload, bool) {
	home, err := sys.OpenHome(p.Home, -1, -1)
	if err != nil {
		return AgentdReload{}, false
	}
	defer func() { _ = home.Close() }()
	data, err := home.ReadRegularLimit(box.AgentdStateFile(p, "status.json"), statusReadLimit)
	if err != nil {
		return AgentdReload{}, false
	}
	var doc struct {
		Reload *AgentdReload `json:"reload"`
	}
	if json.Unmarshal(data, &doc) != nil || doc.Reload == nil {
		return AgentdReload{}, false
	}
	return *doc.Reload, true
}

// ReloadInputs names agentd's reload inputs in digest order (runner/src/reloadinputs.ts).
var ReloadInputs = []string{"config", "capacity", "provider-env", "providers"}

// ReloadDigest is agentd's digest of its reload inputs: for each of ReloadInputs, its name and "\n", then its length in
// decimal, "\n", its bytes and "\n", or "-\n" when absent (providers: SLUG/ID.sock lines, sorted); "sha256:" and the
// lowercase hex of it all. Shared vectors: cli/testdata/reload-digest-vectors.json.
func ReloadDigest(files map[string][]byte) string {
	h := sha256.New()
	for _, name := range ReloadInputs {
		h.Write([]byte(name + "\n"))
		data, ok := files[name]
		if !ok || data == nil {
			h.Write([]byte("-\n"))
			continue
		}
		h.Write([]byte(strconv.Itoa(len(data)) + "\n"))
		h.Write(data)
		h.Write([]byte("\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// agentdReloadDigests: the digest of agentd's reload inputs as the box holds them at its unit's paths. An agentd
// answering another digest is restarted once.
func (b *Units) agentdReloadDigests() []string {
	files := map[string][]byte{
		"config":       b.reloadInput(b.P.ConfigDeployed),
		"capacity":     b.reloadInput(box.CapacityFile(b.P)),
		"provider-env": b.reloadInput(box.ProviderEnvFile(b.P)),
		"providers":    b.providerSockets(),
	}
	return []string{ReloadDigest(files)}
}

// reloadInput: a file's bytes, nil when absent or unreadable (agentd refuses the latter, and its error is read first).
func (b *Units) reloadInput(path string) []byte {
	data, err := b.S.FS.ReadFileLimit(path, 1<<20)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			b.Warn("could not read %s for agentd's reload: %v", path, err)
		}
		return nil
	}
	return data
}

// agentdAnswers: whether to wait for agentd's reload; a test box has none unless ABOX_TEST_AGENTD_RELOAD=1.
func (b *Units) agentdAnswers() bool {
	return !testhooks.Test(b.S.Getenv) || testhooks.Getenv(b.S.Getenv, "ABOX_TEST_AGENTD_RELOAD") == "1"
}

// awaitAgentdReload waits for agentd's answer to the SIGHUP sent at sent: applied (true), refused (ReloadRefused), or
// neither within AgentdReloadWait (false, nil). Only a reload at or after the signal counts; its error is read before
// its digest (an unreadable file digests as missing on agentd's side).
func (b *Units) awaitAgentdReload(sent time.Time) (bool, error) {
	want := b.agentdReloadDigests()
	from := sent.Truncate(time.Millisecond)
	deadline := sent.Add(AgentdReloadWait)
	for {
		if r, ok := ReadAgentdReload(b.P); ok {
			if at, err := time.Parse(time.RFC3339Nano, r.At); err == nil && !at.Before(from) {
				if r.Error != "" {
					return false, &ReloadRefused{Why: r.Error}
				}
				if slices.Contains(want, r.Digest) {
					return true, nil
				}
			}
		}
		if !b.now().Before(deadline) {
			return false, nil
		}
		sleep(reloadPoll)
	}
}
