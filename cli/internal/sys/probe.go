package sys

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const ProbeTimeout = 10 * time.Minute

// ProbeRequest is one functional test of a sealed credential: a transient unit that can decrypt only it runs a
// program; the credential is never in this process, an argument or an environment variable of ours.
type ProbeRequest struct {
	Credential     string
	File           string
	Setenv         []string
	Exec           []string
	Stdout, Stderr io.Writer
	Timeout        time.Duration
}

func ProbeUnitArgs(req ProbeRequest, pid int, suffix uint32) []string {
	return TransientArgs(Transient{
		Unit: probeUnitName(req.Credential, pid, suffix),
		Properties: []string{
			"LoadCredentialEncrypted=" + req.Credential + ":" + req.File,
			"NoNewPrivileges=yes",
			"PrivateTmp=yes",
			"ProtectSystem=strict",
			"ProtectHome=read-only",
		},
		Setenv: append([]string{"HOME=/tmp", "NO_COLOR=1"}, req.Setenv...),
		Exec:   req.Exec,
	})
}

// RunProbe: no sealed file fails unrun; a non-zero exit is the verdict, never the output; err: systemd-run broke.
func RunProbe(ctx context.Context, r Runner, files FS, req ProbeRequest) (Result, error) {
	for _, kv := range req.Setenv {
		if k, _, ok := strings.Cut(kv, "="); !ok || k == "" {
			return Result{}, fmt.Errorf("probe of %s: a unit environment entry is not KEY=VALUE", req.Credential)
		}
	}
	if len(req.Exec) == 0 {
		return Result{}, fmt.Errorf("probe of %s: no program to run", req.Credential)
	}
	if info, err := files.Stat(req.File); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		msg := []byte("probe: missing credential " + req.Credential + "\n")
		res := Result{ExitCode: 1}
		if req.Stderr != nil {
			if _, err := req.Stderr.Write(msg); err != nil {
				return res, err
			}
		} else {
			res.Stderr = msg
		}
		return res, nil
	}
	timeout := req.Timeout
	if timeout == 0 {
		timeout = ProbeTimeout
	}
	pid, suffix := os.Getpid(), probeSuffix()
	res, err := r.Run(ctx, Cmd{
		Name:    "systemd-run",
		Args:    ProbeUnitArgs(req, pid, suffix),
		Stdout:  req.Stdout,
		Stderr:  req.Stderr,
		Timeout: timeout,
	})
	if err != nil {
		// systemd-run stopped or never ran: its unit, holding the decrypted credential, does not stop with it (best effort)
		stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = Systemctl(stop, r, "stop", probeUnitName(req.Credential, pid, suffix))
	}
	return res, err
}

func probeUnitName(credential string, pid int, suffix uint32) string {
	return fmt.Sprintf("abox-probe-%s-%d-%d", strings.ReplaceAll(credential, "_", "-"), pid, suffix)
}

func probeSuffix() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uint32(time.Now().UnixNano()) % 32768
	}
	return binary.BigEndian.Uint32(b[:]) % 32768
}
