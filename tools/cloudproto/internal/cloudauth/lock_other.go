//go:build !unix

package cloudauth

import (
	"errors"
	"os"
)

func lock(*os.File) error { return errors.New("cloud authentication requires POSIX locking") }
