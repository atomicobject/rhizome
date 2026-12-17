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

func openNSM() (nsmClient, error) {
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

func (n *linuxNSMAttester) roundTrip(reqBuf []byte) ([]byte, error) {
	if n.file == nil {
		return nil, errors.New("nsm device is closed")
	}
	if len(reqBuf) == 0 || len(reqBuf) > nsmRequestMaxSize {
		return nil, fmt.Errorf("nsm request length out of bounds: %d", len(reqBuf))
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
	out := make([]byte, msg.Response.Len)
	copy(out, respBuf[:msg.Response.Len])
	return out, nil
}

func (n *linuxNSMAttester) Attest(nonce, publicKey []byte) ([]byte, error) {
	reqBuf, err := encodeAttestationRequest(nonce, publicKey)
	if err != nil {
		return nil, err
	}
	raw, err := n.roundTrip(reqBuf)
	if err != nil {
		return nil, err
	}
	return decodeAttestationResponse(raw)
}

func (n *linuxNSMAttester) DescribePCR(index uint16) (bool, []byte, error) {
	reqBuf, err := encodeDescribePCRRequest(index)
	if err != nil {
		return false, nil, err
	}
	raw, err := n.roundTrip(reqBuf)
	if err != nil {
		return false, nil, err
	}
	return decodeDescribePCRResponse(raw)
}

func (n *linuxNSMAttester) ExtendPCR(index uint16, data []byte) ([]byte, error) {
	reqBuf, err := encodeExtendPCRRequest(index, data)
	if err != nil {
		return nil, err
	}
	raw, err := n.roundTrip(reqBuf)
	if err != nil {
		return nil, err
	}
	return decodeExtendPCRResponse(raw)
}

func (n *linuxNSMAttester) LockPCR(index uint16) error {
	reqBuf, err := encodeLockPCRRequest(index)
	if err != nil {
		return err
	}
	raw, err := n.roundTrip(reqBuf)
	if err != nil {
		return err
	}
	return decodeLockPCRResponse(raw)
}
