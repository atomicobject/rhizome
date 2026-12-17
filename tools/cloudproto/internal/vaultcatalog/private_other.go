//go:build !unix

package vaultcatalog

import "os"

func private(os.FileInfo) bool { return false }
