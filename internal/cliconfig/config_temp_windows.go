// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package cliconfig

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows ignores POSIX owner-only mode bits. Supply a protected DACL at
// creation so no inherited access can expose a temporary credential file.
func createConfigTemp(path string, mode os.FileMode) (*os.File, error) {
	if mode.Perm()&0o077 != 0 {
		// Project links contain no credentials and may be shared.
		return os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	name := path + ".tmp-" + rand.Text()
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, &attrs, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), name)
	// Some filesystems ignore the descriptor. Fail before writing any data.
	actual, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err == nil {
		err = checkPrivateDACL(actual, user.User.Sid)
	}
	if err != nil {
		_ = file.Close()
		_ = os.Remove(name)
		return nil, errors.New("cannot verify private config file permissions")
	}
	return file, nil
}

// checkPrivateDACL reports whether sd grants access to user and nobody else
// and blocks inheritance. It checks what the DACL allows rather than its
// SDDL text: NTFS may add control flags such as auto-inherited ("D:PAI")
// that change the string without granting anyone else access.
func checkPrivateDACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID) error {
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("DACL is not protected from inheritance")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil || dacl.AceCount == 0 {
		// A missing DACL grants everyone full access; an empty one locks
		// out the owner as well.
		return errors.New("DACL is missing or empty")
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("DACL contains an unexpected entry type")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(user) {
			return errors.New("DACL grants access to another principal")
		}
	}
	return nil
}
