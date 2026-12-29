package sys

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// LookupAccount reads the service account through getent (a static binary cannot ask NSS); ok false when absent.
func LookupAccount(ctx context.Context, r Runner, name string) (box.Account, bool) {
	if r == nil || name == "" {
		return box.Account{}, false
	}
	row, ok := getent(ctx, r, "passwd", name)
	if !ok || len(row) < 7 {
		return box.Account{}, false
	}
	acct := box.Account{UID: row[2], Home: row[5]}
	if group, ok := getent(ctx, r, "group", row[3]); ok && len(group) >= 3 {
		acct.Group = group[0]
	}
	return acct, true
}

// Admin is the box's admin account and its ~/.abox/config.json.
type Admin struct {
	User, Home, File string
}

// AdminOf finds the admin: root asks the sudo user and the box's records, another caller is the admin itself.
func AdminOf(ctx context.Context, s Session, p box.Paths, root bool) (Admin, error) {
	deployed := func() []byte { data, _ := s.FS.ReadFile(p.ConfigDeployed); return data }
	manifest := func() []byte { data, _ := s.FS.ReadFile(p.Instance); return data }
	user := box.AdminUser(s.Getenv, root, manifest, deployed, func() string {
		res, err := s.Runner.Run(ctx, Cmd{Name: "id", Args: []string{"-un"}})
		if err != nil || !res.OK() {
			return ""
		}
		return strings.TrimSpace(string(res.Stdout))
	})
	if user == "" {
		return Admin{}, errors.New("cannot find the admin account. Run the command with sudo from the admin account")
	}
	acct, ok := LookupAccount(ctx, s.Runner, user)
	if !ok || acct.Home == "" {
		return Admin{}, fmt.Errorf("cannot find the home directory of %s", user)
	}
	return Admin{User: user, Home: acct.Home, File: box.AdminConfigPath(acct.Home)}, nil
}

type PasswdEntry struct {
	Name  string
	UID   string
	GID   string
	GECOS string
	Home  string
	Shell string
}

func LookupPasswd(ctx context.Context, r Runner, name string) (PasswdEntry, bool) {
	if r == nil || name == "" {
		return PasswdEntry{}, false
	}
	row, ok := getent(ctx, r, "passwd", name)
	if !ok || len(row) < 7 {
		return PasswdEntry{}, false
	}
	return PasswdEntry{Name: row[0], UID: row[2], GID: row[3], GECOS: row[4], Home: row[5], Shell: row[6]}, true
}

func SupplementaryGroups(ctx context.Context, r Runner, name string) ([]string, bool) {
	if r == nil || name == "" {
		return nil, false
	}
	res, err := r.Run(ctx, Cmd{Name: "id", Args: []string{"-nG", name}})
	if err != nil || !res.OK() {
		return nil, false
	}
	return strings.Fields(string(res.Stdout)), true
}

func UserName(ctx context.Context, r Runner, uid string) (string, bool) {
	return getentFirstName(ctx, r, "passwd", uid)
}

func GroupName(ctx context.Context, r Runner, gid string) (string, bool) {
	return getentFirstName(ctx, r, "group", gid)
}

func getentFirstName(ctx context.Context, r Runner, db, key string) (string, bool) {
	row, ok := getent(ctx, r, db, key)
	if !ok || len(row) == 0 || row[0] == "" {
		return "", false
	}
	return row[0], true
}

func LookupGroupID(ctx context.Context, r Runner, group string) (string, bool) {
	gid, _, ok := LookupGroup(ctx, r, group)
	return gid, ok
}

// LookupGroup: the group's gid and its members (the group database's list), from its one getent row.
func LookupGroup(ctx context.Context, r Runner, group string) (gid string, members []string, ok bool) {
	row, ok := getent(ctx, r, "group", group)
	if !ok || len(row) < 3 || row[2] == "" {
		return "", nil, false
	}
	if len(row) > 3 {
		for _, m := range strings.Split(row[3], ",") {
			if m != "" {
				members = append(members, m)
			}
		}
	}
	return row[2], members, true
}

// OtherMembers: the members that are none of ours (the names that are "" aside).
func OtherMembers(members []string, ours ...string) []string {
	var out []string
	for _, m := range members {
		if !slices.Contains(ours, m) {
			out = append(out, m)
		}
	}
	return out
}

func getent(ctx context.Context, r Runner, db, key string) ([]string, bool) {
	res, err := r.Run(ctx, Cmd{Name: "getent", Args: []string{db, key}})
	if err != nil || !res.OK() {
		return nil, false
	}
	line, _, _ := strings.Cut(string(res.Stdout), "\n")
	if line == "" {
		return nil, false
	}
	return strings.Split(line, ":"), true
}
