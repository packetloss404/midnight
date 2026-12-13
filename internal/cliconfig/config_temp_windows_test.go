// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package cliconfig

import (
	"testing"

	"golang.org/x/sys/windows"
)

func assertPrivateConfigFile(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDACL(sd, user.User.Sid); err != nil {
		t.Fatalf("config file must grant access only to the current user and block inherited permissions: %v", err)
	}
}

// The check judges what a DACL allows, not its SDDL text, so a flag NTFS
// adds on its own (auto-inherited) passes while any wider grant fails.
func TestCheckPrivateDACL(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	cases := []struct {
		name string
		sddl string
		ok   bool
	}{
		{"protected, owner only", "D:P(A;;FA;;;" + me + ")", true},
		{"auto-inherited flag added by NTFS", "D:PAI(A;;FA;;;" + me + ")", true},
		{"inheritance not blocked", "D:(A;;FA;;;" + me + ")", false},
		{"everyone can read", "D:P(A;;FA;;;" + me + ")(A;;FR;;;WD)", false},
		{"unexpected deny entry", "D:P(D;;FA;;;WD)(A;;FA;;;" + me + ")", false},
		{"empty DACL", "D:P", false},
	}
	for _, tc := range cases {
		sd, err := windows.SecurityDescriptorFromString(tc.sddl)
		if err != nil {
			t.Fatalf("%s: parse %q: %v", tc.name, tc.sddl, err)
		}
		if err := checkPrivateDACL(sd, user.User.Sid); (err == nil) != tc.ok {
			t.Errorf("%s: checkPrivateDACL(%q) = %v, want ok=%v", tc.name, tc.sddl, err, tc.ok)
		}
	}
}
