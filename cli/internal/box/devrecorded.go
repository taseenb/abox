package box

import "strconv"

// DevAccountRecorded is the one lookup of the person's account: the instance manifest's dev_account when it is
// recorded (its group, uid and home over the lookup's), else DevAccountOf's default. in may be nil (no manifest yet).
func DevAccountRecorded(in *Instance, p Paths, getenv func(string) string, lookup AccountLookup) DevAccount {
	if in == nil || in.DevAccount.Name == "" {
		return DevAccountOf(p, getenv, lookup)
	}
	r := in.DevAccount
	a := DevAccountNamed(p, r.Name, getenv, lookup)
	if r.Group != "" {
		a.Group = r.Group
	}
	if r.UID != 0 {
		a.UID = strconv.FormatUint(uint64(r.UID), 10)
	}
	if r.Home != "" {
		a.Home = r.Home
	}
	return a
}
