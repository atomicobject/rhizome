package readerwire

import (
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

func ValidateLabel(value string) error {
	if len(value) == 0 || len(value) > MaxLabelBytes {
		return ErrInvalidInput
	}
	if value == "." || value == ".." {
		return ErrInvalidInput
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return ErrInvalidInput
		}
	}
	return nil
}

func ValidateToken(value string) error {
	if len(value) == 0 || len(value) > MaxTokenBytes {
		return ErrInvalidInput
	}
	if value == "." || value == ".." || strings.Contains(value, "..") {
		return ErrInvalidInput
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '-' || c == '_' || c == '.' || c == ':' || c == '@'
		if !isAlpha && !isDigit && !isPunct {
			return ErrInvalidInput
		}
	}
	return nil
}

func ValidateOperationValue(operation, value string) error {
	if !utf8.ValidString(value) {
		return ErrInvalidInput
	}
	switch operation {
	case ActionBrowse:
		offset, err := strconv.ParseUint(value, 10, 31)
		if err != nil || strconv.FormatUint(offset, 10) != value {
			return ErrInvalidInput
		}
		return nil
	case ActionSearch:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" || len(trimmed) > MaxQueryBytes {
			return ErrInvalidInput
		}
		return nil
	case ActionRead:
		if len(value) == 0 || len(value) > MaxHandleBytes {
			return ErrInvalidInput
		}
		return nil
	default:
		return ErrInvalidInput
	}
}

func ParseIssuerPublicKeyHex(raw string) (ed25519.PublicKey, error) {
	if len(raw) != ed25519.PublicKeySize*2 {
		return nil, fmt.Errorf("%w: issuer public key must be %d hex characters", ErrInvalidInput, ed25519.PublicKeySize*2)
	}
	decoded, err := hex.DecodeString(raw)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key hex is invalid", ErrInvalidInput)
	}
	return ed25519.PublicKey(decoded), nil
}

func ValidateRSAPublicKeySPKI(der []byte) error {
	_, err := ParseRSAPublicKeySPKI(der)
	return err
}

// ParseRSAPublicKeySPKI returns the key after checking its encoding, type and minimum size.
func ParseRSAPublicKeySPKI(der []byte) (*rsa.PublicKey, error) {
	if len(der) == 0 || len(der) > MaxPublicKeyBytes {
		return nil, fmt.Errorf("%w: public key length out of bounds", ErrInvalidInput)
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid SPKI public key", ErrInvalidInput)
	}
	rsaPub, ok := parsed.(*rsa.PublicKey)
	if !ok || rsaPub.N == nil || rsaPub.N.BitLen() < MinRSABits {
		return nil, fmt.Errorf("%w: public key must be RSA-%d or larger", ErrInvalidInput, MinRSABits)
	}
	return rsaPub, nil
}

func DecodeBase64Strict(encoded string, maxBytes int) ([]byte, error) {
	if encoded == "" || strings.ContainsAny(encoded, "\r\n") {
		return nil, ErrInvalidInput
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxBytes+2 {
		return nil, ErrInvalidInput
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return nil, ErrInvalidInput
	}
	return raw, nil
}

func DecodeBase64Exact(encoded string, exactLen int) ([]byte, error) {
	raw, err := DecodeBase64Strict(encoded, exactLen)
	if err != nil || len(raw) != exactLen {
		return nil, ErrInvalidInput
	}
	return raw, nil
}

func DecodeHex32(s string) ([32]byte, error) {
	var out [32]byte
	if len(s) != 64 {
		return out, ErrInvalidInput
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return out, ErrInvalidInput
		}
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return out, ErrInvalidInput
	}
	copy(out[:], raw)
	return out, nil
}
