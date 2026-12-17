package eif

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	elfClass64     = 2
	elfData2LSB    = 1
	emAArch64      = 183
	ptInterp       = 3
	peMachineARM64 = 0xAA64
)

var elfMagic = []byte{0x7f, 'E', 'L', 'F'}

func SHA256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ValidateStaticARM64ELF(path, label string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s missing at %s", ErrFormat, label, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: read %s: %v", ErrFormat, label, err)
	}
	if len(data) < 64 {
		return fmt.Errorf("%w: %s is too small to be a 64-bit ELF binary", ErrFormat, label)
	}
	if !bytes.Equal(data[:4], elfMagic) {
		return fmt.Errorf("%w: %s is not an ELF binary", ErrFormat, label)
	}
	if data[4] != elfClass64 || data[5] != elfData2LSB {
		return fmt.Errorf("%w: %s must be 64-bit little-endian ELF", ErrFormat, label)
	}
	eType := binary.LittleEndian.Uint16(data[16:18])
	eMachine := binary.LittleEndian.Uint16(data[18:20])
	if eType != 2 && eType != 3 {
		return fmt.Errorf("%w: %s must be an ELF executable (got e_type=%d)", ErrFormat, label, eType)
	}
	if eMachine != emAArch64 {
		return fmt.Errorf("%w: %s must target Linux ARM64 (EM_AARCH64=183, got %d)", ErrFormat, label, eMachine)
	}
	ePhoff := binary.LittleEndian.Uint64(data[32:40])
	ePhentsize := uint64(binary.LittleEndian.Uint16(data[54:56]))
	ePhnum := uint64(binary.LittleEndian.Uint16(data[56:58]))
	if ePhnum == 0 || ePhentsize < 4 {
		return nil
	}
	totalLen := uint64(len(data))
	if ePhoff > totalLen || ePhentsize > (totalLen-ePhoff)/ePhnum {
		return fmt.Errorf("%w: %s has truncated ELF program headers", ErrFormat, label)
	}
	for idx := uint64(0); idx < ePhnum; idx++ {
		off := ePhoff + idx*ePhentsize
		pType := binary.LittleEndian.Uint32(data[off : off+4])
		if pType == ptInterp {
			return fmt.Errorf("%w: %s must be statically linked (found PT_INTERP)", ErrFormat, label)
		}
	}
	return nil
}

func ValidateARM64EFIKernel(data []byte) error {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return fmt.Errorf("%w: guest kernel must be an EFI-stub PE32+ image (missing MZ header)", ErrFormat)
	}
	peOffset := uint64(binary.LittleEndian.Uint32(data[0x3c:0x40]))
	if peOffset > uint64(len(data)) || uint64(len(data))-peOffset < 6 || !bytes.Equal(data[peOffset:peOffset+4], []byte{'P', 'E', 0, 0}) {
		return fmt.Errorf("%w: guest kernel missing PE32+ header", ErrFormat)
	}
	machine := binary.LittleEndian.Uint16(data[peOffset+4 : peOffset+6])
	if machine != peMachineARM64 {
		return fmt.Errorf("%w: guest kernel must target ARM64 EFI (0xAA64), got 0x%04x", ErrFormat, machine)
	}
	return nil
}

func ValidateGuestKernelAssets(assets GuestKernelAssets) error {
	info, err := os.Stat(assets.KernelPath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: guest kernel image missing at %s", ErrFormat, assets.KernelPath)
	}
	kBytes, err := os.ReadFile(assets.KernelPath)
	if err != nil {
		return fmt.Errorf("%w: read guest kernel: %v", ErrFormat, err)
	}
	if err := ValidateARM64EFIKernel(kBytes); err != nil {
		return err
	}

	var missing []string
	for _, spec := range RequiredGuestModules {
		if _, ok := assets.Modules[spec.Name]; !ok {
			missing = append(missing, spec.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: guest kernel modules missing: %s", ErrFormat, strings.Join(missing, ", "))
	}

	for _, spec := range RequiredGuestModules {
		modPath := assets.Modules[spec.Name]
		st, err := os.Stat(modPath)
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("%w: guest kernel module %s missing at %s", ErrFormat, spec.Name, modPath)
		}
		modBytes, err := os.ReadFile(modPath)
		if err != nil {
			return fmt.Errorf("%w: read module %s: %v", ErrFormat, spec.Name, err)
		}
		if len(modBytes) < 64 || !bytes.Equal(modBytes[:4], elfMagic) {
			return fmt.Errorf("%w: guest kernel module %s is not an uncompressed ELF .ko", ErrFormat, spec.Name)
		}
		eMachine := binary.LittleEndian.Uint16(modBytes[18:20])
		if eMachine != emAArch64 {
			return fmt.Errorf("%w: guest kernel module %s is not ARM64", ErrFormat, spec.Name)
		}
		if spec.Name == "virtio_pci.ko" && !bytes.Contains(modBytes, []byte("Virtio DMB")) {
			return fmt.Errorf("%w: guest kernel virtio_pci.ko lacks AWS Device Memory Buffer (DMB) support", ErrFormat)
		}
	}
	return nil
}
