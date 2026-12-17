package snapshot

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
)

const (
	minNotePathBytes     = 4
	minNotePathBytesV2   = len("notes/") + 3
	minNoteRecordBytes   = 4 + minNotePathBytes + 4 + sha256.Size
	minNoteRecordBytesV2 = stableIDSize + 4 + minNotePathBytesV2 + 4 + sha256.Size
)

type decodedPayload struct {
	version byte
	dbBytes []byte
	notes   []decodedNote
}

type decodedNote struct {
	path     string
	body     []byte
	sha256   [32]byte
	stableID [stableIDSize]byte
}

func buildAAD(vault, revision string) []byte {
	aad := make([]byte, 0, len(envelopeMagic)+1+4+len(vault)+4+len(revision))
	aad = append(aad, envelopeMagic...)
	aad = append(aad, envelopeVersion)
	aad = binary.BigEndian.AppendUint32(aad, uint32(len(vault)))
	aad = append(aad, vault...)
	aad = binary.BigEndian.AppendUint32(aad, uint32(len(revision)))
	aad = append(aad, revision...)
	return aad
}

func encodedPayloadSize(vault, revision string, dbLen int, notes []sourceNote) (int, error) {
	if err := validateLabel(vault); err != nil {
		return 0, err
	}
	if err := validateLabel(revision); err != nil {
		return 0, err
	}
	if dbLen < sqliteHeaderSize {
		return 0, fmt.Errorf("%w: database shorter than SQLite header", ErrInvalidPayload)
	}
	if len(notes) == 0 || len(notes) > maxNoteCount {
		return 0, fmt.Errorf("%w: note count out of bounds", ErrInvalidPayload)
	}

	total := uint64(len(payloadMagic) + 1 + 4 + len(vault) + 4 + len(revision) + 4 + sha256.Size)
	total += uint64(dbLen) + 4
	for _, n := range notes {
		if err := validateNotePath(n.path); err != nil {
			return 0, err
		}
		if len(n.body) > maxNoteBodyBytes {
			return 0, fmt.Errorf("%w: note body exceeds limit", ErrInvalidPayload)
		}
		total += 4 + uint64(len(n.path)) + 4 + sha256.Size + uint64(len(n.body))
		if total > maxPlaintextBytes {
			return 0, ErrOversizedCiphertext
		}
	}
	if total > maxPlaintextBytes {
		return 0, ErrOversizedCiphertext
	}
	return int(total), nil
}

func encodePayload(vault, revision string, dbBytes []byte, notes []sourceNote) ([]byte, error) {
	totalSize, err := encodedPayloadSize(vault, revision, len(dbBytes), notes)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(notes))
	for _, n := range notes {
		lower := strings.ToLower(n.path)
		if _, dup := seen[lower]; dup {
			return nil, fmt.Errorf("%w: duplicate note path", ErrInvalidPayload)
		}
		seen[lower] = struct{}{}
	}

	dbSum := sha256.Sum256(dbBytes)
	out := make([]byte, 0, totalSize)
	out = append(out, payloadMagic...)
	out = append(out, payloadVersion)
	out = binary.BigEndian.AppendUint32(out, uint32(len(vault)))
	out = append(out, vault...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(revision)))
	out = append(out, revision...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(dbBytes)))
	out = append(out, dbSum[:]...)
	out = append(out, dbBytes...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(notes)))
	for _, n := range notes {
		out = binary.BigEndian.AppendUint32(out, uint32(len(n.path)))
		out = append(out, n.path...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(n.body)))
		out = append(out, n.sha256[:]...)
		out = append(out, n.body...)
	}
	return out, nil
}

func sealPayload(vault, revision string, dbBytes []byte, notes []sourceNote) (Key, []byte, error) {
	var key Key
	if _, err := rand.Read(key[:]); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: generate key: %w", err)
	}
	plaintext, err := encodePayload(vault, revision, dbBytes, notes)
	if err != nil {
		return Key{}, nil, err
	}
	ciphertext, err := encryptPlaintext(vault, revision, key, plaintext)
	if err != nil {
		return Key{}, nil, err
	}
	return key, ciphertext, nil
}

func encodedPayloadV2Size(vault, revision string, dbLen int, notes []sourceNote) (int, error) {
	if err := validateLabel(vault); err != nil {
		return 0, err
	}
	if err := validateLabel(revision); err != nil {
		return 0, err
	}
	if dbLen < sqliteHeaderSize {
		return 0, fmt.Errorf("%w: database shorter than SQLite header", ErrInvalidPayload)
	}
	if len(notes) > maxNoteCount {
		return 0, fmt.Errorf("%w: note count out of bounds", ErrInvalidPayload)
	}

	total := uint64(len(payloadMagic) + 1 + 4 + len(vault) + 4 + len(revision) + 4 + sha256.Size)
	total += uint64(dbLen) + 4
	for _, n := range notes {
		if err := validateProjectionNotePath(n.path); err != nil {
			return 0, err
		}
		if len(n.body) > maxNoteBodyBytes {
			return 0, fmt.Errorf("%w: note body exceeds limit", ErrInvalidPayload)
		}
		total += stableIDSize + 4 + uint64(len(n.path)) + 4 + sha256.Size + uint64(len(n.body))
		if total > maxPlaintextBytes {
			return 0, ErrOversizedCiphertext
		}
	}
	if total > maxPlaintextBytes {
		return 0, ErrOversizedCiphertext
	}
	return int(total), nil
}

func encodePayloadV2(vault, revision string, dbBytes []byte, notes []sourceNote) ([]byte, error) {
	totalSize, err := encodedPayloadV2Size(vault, revision, len(dbBytes), notes)
	if err != nil {
		return nil, err
	}

	seenPaths := make(map[string]struct{}, len(notes))
	seenIDs := make(map[[stableIDSize]byte]struct{}, len(notes))
	for _, n := range notes {
		lower := strings.ToLower(n.path)
		if _, dup := seenPaths[lower]; dup {
			return nil, fmt.Errorf("%w: duplicate note path", ErrInvalidPayload)
		}
		seenPaths[lower] = struct{}{}
		if _, dup := seenIDs[n.stableID]; dup {
			return nil, fmt.Errorf("%w: duplicate stable note id", ErrInvalidPayload)
		}
		seenIDs[n.stableID] = struct{}{}
	}

	dbSum := sha256.Sum256(dbBytes)
	out := make([]byte, 0, totalSize)
	out = append(out, payloadMagic...)
	out = append(out, payloadVersionV2)
	out = binary.BigEndian.AppendUint32(out, uint32(len(vault)))
	out = append(out, vault...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(revision)))
	out = append(out, revision...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(dbBytes)))
	out = append(out, dbSum[:]...)
	out = append(out, dbBytes...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(notes)))
	for _, n := range notes {
		out = append(out, n.stableID[:]...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(n.path)))
		out = append(out, n.path...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(n.body)))
		out = append(out, n.sha256[:]...)
		out = append(out, n.body...)
	}
	return out, nil
}

func sealPayloadV2(vault, revision string, dbBytes []byte, notes []sourceNote) (Key, []byte, error) {
	var key Key
	if _, err := rand.Read(key[:]); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: generate key: %w", err)
	}
	plaintext, err := encodePayloadV2(vault, revision, dbBytes, notes)
	if err != nil {
		return Key{}, nil, err
	}
	ciphertext, err := encryptPlaintext(vault, revision, key, plaintext)
	if err != nil {
		return Key{}, nil, err
	}
	return key, ciphertext, nil
}

func encryptPlaintext(vault, revision string, key Key, plaintext []byte) ([]byte, error) {
	if err := validateLabel(vault); err != nil {
		return nil, err
	}
	if err := validateLabel(revision); err != nil {
		return nil, err
	}
	if len(plaintext) > maxPlaintextBytes {
		return nil, ErrOversizedCiphertext
	}

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("snapshot: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("snapshot: init gcm: %w", err)
	}

	out := make([]byte, envelopeHeaderSize, envelopeHeaderSize+len(plaintext)+gcmTagSize)
	copy(out[:len(envelopeMagic)], envelopeMagic)
	out[len(envelopeMagic)] = envelopeVersion
	nonce := out[len(envelopeMagic)+1 : envelopeHeaderSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("snapshot: generate nonce: %w", err)
	}
	aad := buildAAD(vault, revision)
	out = gcm.Seal(out, nonce, plaintext, aad)
	if len(out) > MaxCiphertextBytes {
		return nil, ErrOversizedCiphertext
	}
	return out, nil
}

func decryptCiphertext(vault, revision string, key Key, ciphertext []byte) ([]byte, error) {
	if err := validateLabel(vault); err != nil {
		return nil, err
	}
	if err := validateLabel(revision); err != nil {
		return nil, err
	}
	if len(ciphertext) > MaxCiphertextBytes {
		return nil, ErrOversizedCiphertext
	}
	if len(ciphertext) < minCiphertextBytes {
		return nil, fmt.Errorf("%w: truncated ciphertext", ErrAuthenticationFailed)
	}
	if string(ciphertext[:len(envelopeMagic)]) != envelopeMagic {
		return nil, fmt.Errorf("%w: unknown envelope magic", ErrAuthenticationFailed)
	}
	if ciphertext[len(envelopeMagic)] != envelopeVersion {
		return nil, fmt.Errorf("%w: unsupported envelope version", ErrAuthenticationFailed)
	}

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("snapshot: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("snapshot: init gcm: %w", err)
	}

	nonce := ciphertext[len(envelopeMagic)+1 : envelopeHeaderSize]
	sealed := ciphertext[envelopeHeaderSize:]
	aad := buildAAD(vault, revision)
	plaintext, err := gcm.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, ErrAuthenticationFailed
	}
	return plaintext, nil
}
