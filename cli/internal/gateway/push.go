package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const (
	// commandsMax bounds a push's commands (decoded), read before anything is sent upstream.
	commandsMax = 1 << 20
	// drainMax bounds what is read of a refused push before its report.
	drainMax = 1 << 30
	// The refusals' words, as git shows them after the ref.
	whyTag     = "abox pushes no tag"
	whyBranch  = "abox pushes only branches (refs/heads/)"
	whyDefault = "the default branch takes changes only through a pull request"
	whyRest    = "refused with the rest of the push"
)

// command is one ref update of a push: old and new object ids and the ref.
type command struct{ old, new, ref string }

// push reads the push's commands, refuses the whole push when any ref is refused (git's own report, nothing sent
// upstream), else sends the bytes already read and the rest to the remote unchanged.
func (s *Server) push(w http.ResponseWriter, r *http.Request, slug string) {
	gzipped, ok := pushEncoding(r.Header.Values("Content-Encoding"))
	if !ok {
		s.audit(auditLine{Op: "push", Repository: slug, Outcome: "refused", Reason: whyEncoding})
		w.Header().Set("Cache-Control", "no-cache")
		http.Error(w, whyEncoding, http.StatusUnsupportedMediaType)
		return
	}
	var raw bytes.Buffer
	tee := io.TeeReader(r.Body, &raw)
	var decoded io.Reader = tee
	if gzipped {
		z, err := gzip.NewReader(tee)
		if err != nil {
			http.Error(w, "the push's commands could not be read", http.StatusBadRequest)
			return
		}
		decoded = z
	}
	cmds, caps, err := readCommands(io.LimitReader(decoded, commandsMax))
	if err != nil {
		http.Error(w, "the push's commands could not be read. "+err.Error(), http.StatusBadRequest)
		return
	}
	refs := make([]string, len(cmds))
	for i, c := range cmds {
		refs[i] = c.ref
	}
	repo, err := s.cfg.Host.Repo(r.Context(), slug)
	if err == nil && repo.DefaultBranch == "" {
		err = fmt.Errorf("the repository host names no default branch of %s", slug)
	}
	if err != nil {
		s.audit(auditLine{Op: "push", Repository: slug, Refs: refs, Outcome: "failed", Reason: "the default branch could not be read"})
		s.hostFailed(w, r, slug, err)
		return
	}
	why := make([]string, len(cmds))
	var reasons []string
	for i, c := range cmds {
		if why[i] = refusal(c, repo.DefaultBranch); why[i] != "" && !slices.Contains(reasons, why[i]) {
			reasons = append(reasons, why[i])
		}
	}
	if len(reasons) > 0 {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, drainMax))
		s.audit(auditLine{Op: "push", Repository: slug, Refs: refs, Outcome: "refused", Reason: strings.Join(reasons, "; ")})
		w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		band := sideband(caps)
		var lines []string
		if band != 0 {
			lines = s.refusalLines(r.Context(), slug, repo.DefaultBranch, reasons)
		}
		_, _ = w.Write(report(cmds, why, band, lines))
		return
	}
	status := s.forward(w, r, slug, "/git-receive-pack", "push", io.MultiReader(&raw, r.Body))
	line := auditLine{Op: "push", Repository: slug, Refs: refs, Outcome: "sent"}
	switch {
	case status == 0:
		line.Outcome, line.Reason = "failed", "the repository host could not be reached"
	case status != http.StatusOK:
		line.Outcome, line.Reason = "failed", "the repository host answered "+strconv.Itoa(status)
	}
	s.audit(line)
}

// refusal: why the ref may not be pushed ("" when it may).
func refusal(c command, defaultBranch string) string {
	branch, ok := strings.CutPrefix(c.ref, "refs/heads/")
	switch {
	case strings.HasPrefix(c.ref, "refs/tags/"):
		return whyTag
	case !ok || branch == "":
		return whyBranch
	case !validRef(c.ref):
		return whyName
	case strings.EqualFold(branch, defaultBranch):
		// any case: a host may read refs/heads/Main as main
		return whyDefault
	}
	return ""
}

// sideband: the band the client asked its report in (0: none).
func sideband(caps []string) int {
	switch {
	case slices.Contains(caps, "side-band-64k"):
		return 65520
	case slices.Contains(caps, "side-band"):
		return 1000
	}
	return 0
}

// refusalLines: the lines git shows as remote: for the refusals' reasons, each naming the fix.
func (s *Server) refusalLines(ctx context.Context, slug, defaultBranch string, reasons []string) []string {
	title, change := s.names(ctx)
	var lines []string
	if slices.Contains(reasons, whyDefault) {
		lines = append(lines, "abox: "+defaultBranch+" is the default branch of "+slug+", so the gateway refuses this push.",
			`abox: run abox push --pr -m "TITLE" in this folder. It moves the work to a new branch, pushes it and opens a draft `+change+".")
	}
	if slices.Contains(reasons, whyTag) {
		lines = append(lines, "abox: the gateway pushes no tags. Make the tag on "+title+", with a release.")
	}
	return lines
}

// report is receive-pack's report-status refusing every command, in sideband 1 when the client asked one; lines go
// first in sideband 2 (git shows each as remote: LINE), only when the client asked a sideband.
func report(cmds []command, why []string, band int, lines []string) []byte {
	var inner bytes.Buffer
	pkt(&inner, []byte("unpack ok\n"))
	for i, c := range cmds {
		reason := why[i]
		if reason == "" {
			reason = whyRest
		}
		pkt(&inner, []byte("ng "+c.ref+" "+reason+"\n"))
	}
	inner.WriteString("0000")
	if band == 0 {
		return inner.Bytes()
	}
	var out bytes.Buffer
	for _, line := range lines {
		pkt(&out, []byte("\x02"+line+"\n"))
	}
	for data := inner.Bytes(); len(data) > 0; {
		n := min(len(data), band-5)
		pkt(&out, append([]byte{1}, data[:n]...))
		data = data[n:]
	}
	out.WriteString("0000")
	return out.Bytes()
}

func pkt(b *bytes.Buffer, payload []byte) {
	fmt.Fprintf(b, "%04x", len(payload)+4)
	b.Write(payload)
}

// readCommands reads a push's pkt-lines up to the flush (shallow lines skipped), then its push options when asked.
// Every command line ends at its first NUL, as git's receive-pack reads it; the capabilities come from the first.
func readCommands(rd io.Reader) ([]command, []string, error) {
	var cmds []command
	var caps []string
	for {
		line, err := readPkt(rd)
		if err != nil {
			return nil, nil, err
		}
		if line == nil {
			break
		}
		text := strings.TrimSuffix(string(line), "\n")
		if strings.HasPrefix(text, "shallow ") {
			continue
		}
		if i := strings.IndexByte(text, 0); i >= 0 {
			if len(cmds) == 0 {
				caps = strings.Fields(text[i+1:])
			}
			text = text[:i]
		}
		f := strings.Split(text, " ")
		if len(f) != 3 || f[2] == "" || !objectID(f[0]) || !objectID(f[1]) {
			return nil, nil, errors.New("a line is not a ref's update (abox takes no signed push)")
		}
		cmds = append(cmds, command{old: f[0], new: f[1], ref: f[2]})
	}
	if slices.Contains(caps, "push-options") {
		for {
			line, err := readPkt(rd)
			if err != nil {
				return nil, nil, err
			}
			if line == nil {
				break
			}
		}
	}
	return cmds, caps, nil
}

// objectID: id is a SHA-1 or SHA-256 object id in hex.
func objectID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// readPkt reads one pkt-line: its payload, nil for a flush.
func readPkt(rd io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(rd, head[:]); err != nil {
		return nil, errors.New("the commands end before their flush")
	}
	n, err := strconv.ParseUint(string(head[:]), 16, 16)
	switch {
	case err != nil:
		return nil, errors.New("a pkt-line's length is not hexadecimal")
	case n == 0:
		return nil, nil
	case n < 4:
		return nil, errors.New("a pkt-line is a delimiter, not a push command")
	}
	line := make([]byte, n-4)
	if _, err := io.ReadFull(rd, line); err != nil {
		return nil, errors.New("the commands end inside a pkt-line")
	}
	return line, nil
}
