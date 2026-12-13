//go:build !windows

// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.

package cliconfig

import (
	"os"
	"path/filepath"
)

func createConfigTemp(path string, _ os.FileMode) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-")
}
