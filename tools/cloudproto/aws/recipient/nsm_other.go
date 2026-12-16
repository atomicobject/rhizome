//go:build !linux

package main

import "errors"

func openNSM() (attester, error) {
	return nil, errors.New("NSM device /dev/nsm is only available on Linux")
}
