//go:build !linux

package main

import "errors"

func openNSM() (nsmClient, error) {
	return nil, errors.New("NSM device /dev/nsm is only available on Linux")
}
