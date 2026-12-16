//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	nsmDevicePath = "/dev/nsm"
	// _IOWR(0x0A, 0x0, struct nsm_raw) from Linux include/uapi/linux/nsm.h.
	nsmIoctlRaw uintptr = 0xC0200A00
)

type nsmIovec struct {
	Addr uint64
	Len  uint64
}

type nsmRaw struct {
	Request  nsmIovec
	Response nsmIovec
}

var _ [32]byte = [unsafe.Sizeof(nsmRaw{})]byte{}

type linuxNSMAttester struct {
	file *os.File
}

func openNSM() (attester, error) {
	f, err := os.OpenFile(nsmDevicePath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &linuxNSMAttester{file: f}, nil
}

func (n *linuxNSMAttester) Close() error {
	if n.file == nil {
		return nil
	}
	err := n.file.Close()
	n.file = nil
	return err
}

func (n *linuxNSMAttester) Attest(nonce, publicKey []byte) ([]byte, error) {
	if n.file == nil {
		return nil, errors.New("nsm device is closed")
	}
	reqBuf, err := encodeAttestationRequest(nonce, publicKey)
	if err != nil {
		return nil, err
	}
	respBuf := make([]byte, nsmResponseMaxSize)

	msg := nsmRaw{
		Request: nsmIovec{
			Addr: uint64(uintptr(unsafe.Pointer(&reqBuf[0]))),
			Len:  uint64(len(reqBuf)),
		},
		Response: nsmIovec{
			Addr: uint64(uintptr(unsafe.Pointer(&respBuf[0]))),
			Len:  uint64(len(respBuf)),
		},
	}

	var errno syscall.Errno
	for {
		_, _, errno = syscall.Syscall(
			syscall.SYS_IOCTL,
			n.file.Fd(),
			nsmIoctlRaw,
			uintptr(unsafe.Pointer(&msg)),
		)
		if errno != syscall.EINTR {
			break
		}
	}
	runtime.KeepAlive(reqBuf)
	runtime.KeepAlive(respBuf)
	runtime.KeepAlive(&msg)
	runtime.KeepAlive(n.file)

	if errno != 0 {
		return nil, fmt.Errorf("nsm ioctl failed: %w", errno)
	}
	if msg.Response.Len == 0 || msg.Response.Len > uint64(len(respBuf)) {
		return nil, fmt.Errorf("nsm response length out of bounds: %d", msg.Response.Len)
	}
	return decodeAttestationResponse(respBuf[:msg.Response.Len])
}
