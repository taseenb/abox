package remote

import (
	"fmt"
	"regexp"
	"strings"
)

// explained: explain has words of its own for this end (ssh's, sudo's, a missing abox), not the generic line.
func explained(code int, diag string) bool {
	return code == 255 || code == exitNoSudo || (code == 127 || code == 1) && aboxNotFound.MatchString(diag)
}

func explain(box Box, dest Dest, code int, diag string) string {
	where := fmt.Sprintf("%s (ssh %s)", box.Name, dest.Target)
	switch {
	case code == 255:
		last := strings.TrimSpace(diag)
		if last == "" {
			// a terminal session: ssh's message went straight to the terminal. A Ctrl-C on the box ends this way too.
			return fmt.Sprintf("ssh ended with status 255 on %s. If ssh printed a message, it is above. A Ctrl-C at a prompt on the box also ends a session this way", where)
		}
		if i := strings.LastIndexByte(last, '\n'); i >= 0 {
			last = strings.TrimSpace(last[i+1:])
		}
		hint := ""
		switch {
		case strings.Contains(diag, "REMOTE HOST IDENTIFICATION HAS CHANGED"), strings.Contains(diag, "Host key verification failed"):
			hint = ". If the box was reinstalled, remove its old key with ssh-keygen -R " + hostKeyName(dest) + " and connect again. For an alias, use the host name that ssh printed. If the box was not reinstalled, stop: someone may be impersonating the box"
		case strings.Contains(diag, "Permission denied"):
			hint = ". Check the user and the key. ssh -v " + dest.Target + " shows which keys ssh offered"
		case strings.Contains(diag, "UNKNOWN port 65535"), strings.Contains(diag, "stdio forwarding failed"):
			// ProxyJump: the jump host answered, the box behind it did not
			hint = ". The jump host could not reach the box. Is the box on?"
		case strings.Contains(diag, "Could not resolve"), strings.Contains(diag, "timed out"), strings.Contains(diag, "refused"):
			hint = ". Is the box on and reachable from this machine?"
		}
		if hint != "" {
			last = strings.TrimRight(last, ".")
		}
		return fmt.Sprintf("could not reach %s: %s%s", where, last, hint)
	case code == exitNoSudo:
		return fmt.Sprintf("sudo is not installed on %s, and this command needs root there", where)
	case (code == 127 || code == 1) && aboxNotFound.MatchString(diag):
		// 127 from the login shell; 1 from sudo ("sudo: abox: command not found")
		return fmt.Sprintf("abox is not installed on %s, or it is not on the PATH. For root, sudo's secure_path must include /usr/local/bin", where)
	}
	return fmt.Sprintf("the command failed on %s (exit %d)", where, code)
}

// aboxNotFound: a shell's or sudo's words for a missing abox, not abox's own "not found" messages.
var aboxNotFound = regexp.MustCompile(`'?abox'?: (command )?not found`)

func hostKeyName(dest Dest) string {
	host := dest.Target
	if i := strings.LastIndexByte(host, '@'); i >= 0 {
		host = host[i+1:]
	}
	if dest.Port != 0 && dest.Port != 22 {
		return fmt.Sprintf(`"[%s]:%d"`, host, dest.Port)
	}
	return host
}
