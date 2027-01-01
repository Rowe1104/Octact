//go:build octact_native && octact_ice_lab

package p3field

import (
	"testing"

	"golang.org/x/sys/windows"
)

// Pure descriptor fixtures. No ACL is applied to an existing object.
func TestPrivateDescriptor(t *testing.T) {
	sid, err := windows.StringToSid("S-1-5-21-100-200-300-1001")
	if err != nil {
		t.Fatal("fixture SID")
	}
	me := sid.String()
	makeSD := func(raw string) *windows.SECURITY_DESCRIPTOR {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString(raw)
		if err != nil {
			t.Fatal("fixture descriptor")
		}
		return sd
	}
	owner := "O:" + me
	ace := "(A;OICI;FA;;;" + me + ")"
	if checkACL(makeSD(owner+"D:P"+ace), sid, true, true) != nil ||
		checkACL(makeSD(owner+"D:(A;ID;FA;;;"+me+")"), sid, false, false) != nil {
		t.Fatal("private ACL refused")
	}
	for _, s := range []string{
		"O:SYD:P" + ace, owner + "D:" + ace, owner + "D:P", owner + "D:P" + ace + "(A;;FR;;;WD)",
		owner + "D:P(A;OICI;FA;;;WD)", owner + "D:P(A;OI;FA;;;" + me + ")",
		owner + "D:P(A;OICI;FR;;;" + me + ")", owner + "D:P(D;OICI;FA;;;" + me + ")",
	} {
		if checkACL(makeSD(s), sid, true, true) == nil {
			t.Fatal("unsafe root")
		}
	}
}
