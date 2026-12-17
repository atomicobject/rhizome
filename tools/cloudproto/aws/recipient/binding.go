package main

import (
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	pooledPCRIndex     uint16 = 16
	pcrSHA384Bytes            = 48
	vaultBindingDomain        = "rhizome-cloudproto-pcr16-vault-binding-v2"
	maxOpaqueIDBytes          = 128
)

var zeroPCRDigest [pcrSHA384Bytes]byte

func validateOpaqueID(value, field string) error {
	if len(value) == 0 || len(value) > maxOpaqueIDBytes {
		return fmt.Errorf("%s must be 1..%d bytes", field, maxOpaqueIDBytes)
	}
	if value == "." || value == ".." {
		return fmt.Errorf("invalid %s", field)
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == ':' || c == '/' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return fmt.Errorf("invalid %s", field)
		}
	}
	return nil
}

func appendLPString(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

// encodeVaultBinding returns the canonical domain-separated PCR16 extension payload:
// LP(vaultBindingDomain) || LP(run) || LP(vault), where LP(x) = uint32_be(len(x)) || x.
func encodeVaultBinding(run, vault string) ([]byte, error) {
	if err := validateOpaqueID(run, "run"); err != nil {
		return nil, err
	}
	if err := validateOpaqueID(vault, "vault"); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 12+len(vaultBindingDomain)+len(run)+len(vault))
	out = appendLPString(out, vaultBindingDomain)
	out = appendLPString(out, run)
	out = appendLPString(out, vault)
	return out, nil
}

// computeExtendedPCR16 computes the expected SHA-384 PCR16 digest after extending
// an all-zero PCR16 with the canonical vault binding payload.
func computeExtendedPCR16(binding []byte) ([pcrSHA384Bytes]byte, error) {
	if len(binding) == 0 {
		return [pcrSHA384Bytes]byte{}, errors.New("empty vault binding")
	}
	h := sha512.New384()
	h.Write(zeroPCRDigest[:])
	h.Write(binding)
	var out [pcrSHA384Bytes]byte
	h.Sum(out[:0])
	return out, nil
}
