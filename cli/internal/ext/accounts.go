package ext

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// An outside extension's units run as accounts named after its id; systemd would run one as an existing static account
// of that name, exposing that account's processes. Staging and every apply refuse an account not in
// Installed.Accounts().

type NamespaceAccount struct {
	Name  string
	Group bool
	ID    int
}

func NamespaceAccounts(read func(string) ([]byte, error), root, id string) []NamespaceAccount {
	var out []NamespaceAccount
	for _, f := range []struct {
		file  string
		group bool
	}{{"/etc/passwd", false}, {"/etc/group", true}} {
		data, _ := read(root + f.file)
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Split(line, ":")
			if len(fields) < 3 || (fields[0] != id && !strings.HasPrefix(fields[0], id+"-")) {
				continue
			}
			if n, err := strconv.Atoi(fields[2]); err == nil {
				out = append(out, NamespaceAccount{Name: fields[0], Group: f.group, ID: n})
			}
		}
	}
	return out
}

func AccountNames(accounts []NamespaceAccount) []string {
	names := []string{}
	for _, a := range accounts {
		names = Add(names, a.Name)
	}
	return names
}

// AccountsOwned: the names in the namespace that the installed and kept records own.
func AccountsOwned(installed, kept *Installed) []string {
	var own []string
	for _, r := range []*Installed{installed, kept} {
		if r != nil {
			for _, n := range r.Accounts() {
				own = Add(own, n)
			}
		}
	}
	return own
}

func AccountProblems(id string, present []NamespaceAccount, own []string) []string {
	var problems []string
	for _, a := range present {
		what, num := "account", "uid"
		if a.Group {
			what, num = "group", "gid"
		}
		switch {
		case a.ID != 0 && slices.Contains(own, a.Name):
		case a.ID == 0 || a.ID >= 1000 && a.ID != 65534:
			problems = append(problems, fmt.Sprintf("%s is a person's %s or root's on this box (%s %d): an outside extension's units run as its own accounts, %s or %s-NAME (choose another id)", a.Name, what, num, a.ID, id, id))
		default:
			article := "an "
			if a.Group {
				article = "a "
			}
			problems = append(problems, fmt.Sprintf("%s is %s%s of this box (%s %d) that %s did not make: its units would run as it, in view of its processes (choose another id, or remove the %s)", a.Name, article, what, num, a.ID, id, what))
		}
	}
	return problems
}
