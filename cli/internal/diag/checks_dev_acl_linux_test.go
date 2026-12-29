package diag

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

// an extended access ACL (user::rwx, user:65534:r, group::r-x, mask::r-x, other::---), as setfacl writes it
func extendedACL() []byte {
	const none = 0xffffffff
	b := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range []struct {
		tag, perm uint16
		id        uint32
	}{{0x01, 7, none}, {0x02, 4, 65534}, {0x04, 5, none}, {0x10, 5, none}, {0x20, 0, none}} {
		b = binary.LittleEndian.AppendUint16(b, e.tag)
		b = binary.LittleEndian.AppendUint16(b, e.perm)
		b = binary.LittleEndian.AppendUint32(b, e.id)
	}
	return b
}

func TestCheckDevAccountACL(t *testing.T) {
	w := newDoctorWorld(t)
	if err := unix.Setxattr(w.devHome(), "system.posix_acl_access", extendedACL(), 0); err != nil {
		t.Skipf("no ACLs here: %v", err)
	}
	w.env["ABOX_TEST"] = ""
	w.groups = "abox-dev"
	checks := w.checkup((*Doctor).checkDevAccount).Checks
	want := w.devHome() + " has an ACL. Run sudo setfacl -b " + w.devHome() + " to remove it"
	if len(checks) != 1 || checks[0].Status != StatusFail || checks[0].Detail != want {
		t.Fatalf("an ACL on the home: %+v, want its failure", checks)
	}
}
