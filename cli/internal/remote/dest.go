// Package remote is the client half of the CLI: the box registry, SSH destinations, remote commands and the web
// tunnel. The only package that starts `ssh`; it holds no credential beyond a sudo password in memory.
package remote

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Dest is an SSH destination (alias, host or user@host, optional port); the system ssh does the rest.
type Dest struct {
	Target string
	Port   int
}

// destChars is the whole alphabet of a destination: nothing a shell or an option parser could find meaning in.
var destChars = regexp.MustCompile(`^[A-Za-z0-9._@:%+\[\]-]+$`)

// ParseDest refuses what ssh could read as an option (a leading "-") or as anything but a place to connect to.
func ParseDest(s string) (Dest, error) {
	orig := s
	s = strings.TrimPrefix(s, "ssh://")
	if s == "" {
		return Dest{}, fmt.Errorf("the destination is empty. Use user@host, a host name, or an alias from ~/.ssh/config")
	}
	if strings.HasPrefix(s, "-") {
		return Dest{}, fmt.Errorf("destination %q starts with a dash, and ssh would read it as an option", orig)
	}
	if !destChars.MatchString(s) {
		return Dest{}, fmt.Errorf("destination %q has characters that are not allowed in a host name. Use user@host[:port] or an alias", orig)
	}
	user, hostPort := "", s
	if at := strings.LastIndexByte(s, '@'); at >= 0 {
		user, hostPort = s[:at+1], s[at+1:]
		if user == "@" {
			return Dest{}, fmt.Errorf("destination %q has no user before the @", orig)
		}
	}
	host, port := hostPort, 0
	switch {
	case strings.HasPrefix(hostPort, "["): // [ipv6] or [ipv6]:port
		end := strings.IndexByte(hostPort, ']')
		if end < 0 {
			return Dest{}, fmt.Errorf("destination %q has a [ that is not closed", orig)
		}
		host = hostPort[1:end]
		switch rest := hostPort[end+1:]; {
		case rest == "":
		case strings.HasPrefix(rest, ":"):
			p, err := parsePort(rest[1:])
			if err != nil {
				return Dest{}, fmt.Errorf("destination %q: %w", orig, err)
			}
			port = p
		default:
			return Dest{}, fmt.Errorf("destination %q has unexpected text after the ]", orig)
		}
	case strings.Count(hostPort, ":") == 1:
		h, p, _ := strings.Cut(hostPort, ":")
		n, err := parsePort(p)
		if err != nil {
			return Dest{}, fmt.Errorf("destination %q: %w", orig, err)
		}
		host, port = h, n
	case strings.Count(hostPort, ":") > 1:
		return Dest{}, fmt.Errorf("destination %q is an IPv6 address without brackets. Put the address in brackets, for example [::1] or user@[::1]:2222", orig)
	}
	if host == "" {
		return Dest{}, fmt.Errorf("destination %q has no host", orig)
	}
	return Dest{Target: user + host, Port: port}, nil
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%q is not a port (1 to 65535)", s)
	}
	return n, nil
}

func (d Dest) Args() []string {
	args := []string{}
	if d.Port != 0 {
		args = append(args, "-p", strconv.Itoa(d.Port))
	}
	return append(args, "--", d.Target)
}
