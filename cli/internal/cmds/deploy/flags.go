package deploy

import (
	"fmt"
	"regexp"
	"strings"
)

// pairList is a repeatable NAME=VALUE flag, passed as given; the box's installer checks each.
type pairList []string

func (l *pairList) String() string { return strings.Join(*l, ",") }

func (l *pairList) Set(v string) error {
	name, value, ok := strings.Cut(v, "=")
	if !ok || name == "" || value == "" || strings.ContainsAny(v, "\x00\n") {
		return fmt.Errorf("%q is not NAME=VALUE", v)
	}
	*l = append(*l, v)
	return nil
}

type extList []string

func (l *extList) String() string { return strings.Join(*l, ",") }

func (l *extList) Set(id string) error {
	if !extID.MatchString(id) {
		return fmt.Errorf("%q is not an extension id (lowercase letters, digits and dashes)", id)
	}
	*l = append(*l, id)
	return nil
}

var extID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
