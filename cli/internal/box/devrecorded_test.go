package box

import "testing"

// The recorded person's account wins over the default name, the environment and the lookup; without a record, the
// default stays.
func TestDevAccountRecordedIsTheRecordElseTheDefault(t *testing.T) {
	p := Paths{Root: "/r", User: "abox"}
	lookup := func(name string) (Account, bool) {
		return Account{Group: name + "-g", UID: "1003", Home: "/home/" + name}, true
	}
	if got := DevAccountRecorded(nil, p, nil, lookup); got != (DevAccount{User: "abox-dev", Group: "abox-dev-g", UID: "1003", Home: "/home/abox-dev"}) {
		t.Errorf("no manifest: %+v", got)
	}
	if got := DevAccountRecorded(&Instance{}, p, nil, nil); got != (DevAccount{User: "abox-dev", Group: "abox-dev", Home: "/r/home/abox-dev"}) {
		t.Errorf("no record: %+v", got)
	}
	in := &Instance{DevAccount: InstanceAccount{Name: "pat", UID: 2001, Group: "staff", Home: "/srv/pat"}}
	if got := DevAccountRecorded(in, p, nil, lookup); got != (DevAccount{User: "pat", Group: "staff", UID: "2001", Home: "/srv/pat"}) {
		t.Errorf("the record: %+v", got)
	}
	in.DevAccount = InstanceAccount{Name: "pat"}
	if got := DevAccountRecorded(in, p, nil, lookup); got != (DevAccount{User: "pat", Group: "pat-g", UID: "1003", Home: "/home/pat"}) {
		t.Errorf("a name alone: %+v", got)
	}
}
