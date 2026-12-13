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
	if err != nil || actual.String() == "" || actual.String() != sd.String() {
		_ = file.Close()
		_ = os.Remove(name)
		return nil, errors.New("cannot verify private config file permissions")
	}
	return file, nil
}
