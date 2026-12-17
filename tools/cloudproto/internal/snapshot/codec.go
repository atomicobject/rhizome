package snapshot

import (
	"bytes"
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

type byteCursor struct {
	data []byte
	pos  int
}

func (c *byteCursor) remaining() int {
	return len(c.data) - c.pos
}

func (c *byteCursor) readByte() (byte, error) {
	if c.remaining() < 1 {
		return 0, fmt.Errorf("%w: unexpected EOF", ErrInvalidPayload)
	}
	b := c.data[c.pos]
	c.pos++
	return b, nil
}

func (c *byteCursor) readUint32() (uint32, error) {
	if c.remaining() < 4 {
		return 0, fmt.Errorf("%w: unexpected EOF", ErrInvalidPayload)
	}
	v := binary.BigEndian.Uint32(c.data[c.pos : c.pos+4])
	c.pos += 4
	return v, nil
}

func (c *byteCursor) readSlice(n uint32) ([]byte, error) {
	if uint64(n) > uint64(c.remaining()) {
		return nil, fmt.Errorf("%w: length exceeds remaining payload", ErrInvalidPayload)
	}
	end := c.pos + int(n)
	s := c.data[c.pos:end]
	c.pos = end
	return s, nil
}

func decodePayload(expectedVault, expectedRevision string, plaintext []byte) (decodedPayload, error) {
	if len(plaintext) > maxPlaintextBytes {
		return decodedPayload{}, ErrOversizedCiphertext
	}
	c := byteCursor{data: plaintext}

	magic, err := c.readSlice(uint32(len(payloadMagic)))
	if err != nil || string(magic) != payloadMagic {
		return decodedPayload{}, fmt.Errorf("%w: bad payload magic", ErrInvalidPayload)
	}
	version, err := c.readByte()
	if err != nil || (version != payloadVersion && version != payloadVersionV2) {
		return decodedPayload{}, fmt.Errorf("%w: unsupported payload version", ErrInvalidPayload)
	}

	vaultLen, err := c.readUint32()
	if err != nil || vaultLen == 0 || vaultLen > maxLabelBytes {
		return decodedPayload{}, fmt.Errorf("%w: invalid vault length", ErrInvalidPayload)
	}
	vaultBytes, err := c.readSlice(vaultLen)
	if err != nil || string(vaultBytes) != expectedVault {
		return decodedPayload{}, fmt.Errorf("%w: vault mismatch", ErrInvalidPayload)
	}

	revLen, err := c.readUint32()
	if err != nil || revLen == 0 || revLen > maxLabelBytes {
		return decodedPayload{}, fmt.Errorf("%w: invalid revision length", ErrInvalidPayload)
	}
	revBytes, err := c.readSlice(revLen)
	if err != nil || string(revBytes) != expectedRevision {
		return decodedPayload{}, fmt.Errorf("%w: revision mismatch", ErrInvalidPayload)
	}

	dbLen, err := c.readUint32()
	if err != nil || dbLen < sqliteHeaderSize {
		return decodedPayload{}, fmt.Errorf("%w: invalid database length", ErrInvalidPayload)
	}
	dbSumBytes, err := c.readSlice(sha256.Size)
	if err != nil {
		return decodedPayload{}, err
	}
	dbBytes, err := c.readSlice(dbLen)
	if err != nil {
		return decodedPayload{}, err
	}
	if err := validateStandaloneSQLiteHeader(dbBytes); err != nil {
		return decodedPayload{}, err
	}
	gotDBSum := sha256.Sum256(dbBytes)
	if !bytes.Equal(gotDBSum[:], dbSumBytes) {
		return decodedPayload{}, fmt.Errorf("%w: database digest mismatch", ErrInvalidPayload)
	}

	noteCount, err := c.readUint32()
	if err != nil || noteCount > maxNoteCount || (version == payloadVersion && noteCount == 0) {
		return decodedPayload{}, fmt.Errorf("%w: note count out of bounds", ErrInvalidPayload)
	}
	minRecBytes := uint64(minNoteRecordBytes)
	if version == payloadVersionV2 {
		minRecBytes = uint64(minNoteRecordBytesV2)
	}
	if uint64(noteCount)*minRecBytes > uint64(c.remaining()) {
		return decodedPayload{}, fmt.Errorf("%w: note count exceeds payload bounds", ErrInvalidPayload)
	}

	// Copy note bodies into a standalone arena so the caller can release the
	// larger decrypted plaintext buffer (which includes dbBytes) after writing
	// index.sqlite to disk.
	arenaCap := c.remaining() - int(uint64(noteCount)*minRecBytes)
	arena := make([]byte, 0, arenaCap)
	notes := make([]decodedNote, 0, noteCount)
	seenPaths := make(map[string]struct{}, noteCount)
	var seenIDs map[[stableIDSize]byte]struct{}
	if version == payloadVersionV2 {
		seenIDs = make(map[[stableIDSize]byte]struct{}, noteCount)
	}

	for i := uint32(0); i < noteCount; i++ {
		var stableID [stableIDSize]byte
		if version == payloadVersionV2 {
			rawID, err := c.readSlice(stableIDSize)
			if err != nil {
				return decodedPayload{}, err
			}
			copy(stableID[:], rawID)
			if _, dup := seenIDs[stableID]; dup {
				return decodedPayload{}, fmt.Errorf("%w: duplicate stable note id", ErrInvalidPayload)
			}
			seenIDs[stableID] = struct{}{}
		}

		pathLen, err := c.readUint32()
		if err != nil || pathLen == 0 || pathLen > maxPathBytes {
			return decodedPayload{}, fmt.Errorf("%w: note path length out of bounds", ErrInvalidPayload)
		}
		rawPath, err := c.readSlice(pathLen)
		if err != nil {
			return decodedPayload{}, err
		}
		notePath := string(rawPath)
		if version == payloadVersionV2 {
			if err := validateProjectionNotePath(notePath); err != nil {
				return decodedPayload{}, err
			}
		} else if err := validateNotePath(notePath); err != nil {
			return decodedPayload{}, err
		}
		lowerPath := strings.ToLower(notePath)
		if _, dup := seenPaths[lowerPath]; dup {
			return decodedPayload{}, fmt.Errorf("%w: duplicate note path", ErrInvalidPayload)
		}
		seenPaths[lowerPath] = struct{}{}

		bodyLen, err := c.readUint32()
		if err != nil || bodyLen > maxNoteBodyBytes {
			return decodedPayload{}, fmt.Errorf("%w: note body length out of bounds", ErrInvalidPayload)
		}
		bodySumBytes, err := c.readSlice(sha256.Size)
		if err != nil {
			return decodedPayload{}, err
		}
		rawBody, err := c.readSlice(bodyLen)
		if err != nil {
			return decodedPayload{}, err
		}
		gotBodySum := sha256.Sum256(rawBody)
		if !bytes.Equal(gotBodySum[:], bodySumBytes) {
			return decodedPayload{}, fmt.Errorf("%w: note digest mismatch", ErrInvalidPayload)
		}

		start := len(arena)
		arena = append(arena, rawBody...)
		bodyCopy := arena[start:len(arena):len(arena)]
		notes = append(notes, decodedNote{
			path:     notePath,
			body:     bodyCopy,
			sha256:   gotBodySum,
			stableID: stableID,
		})
	}

	if c.remaining() != 0 {
		return decodedPayload{}, fmt.Errorf("%w: unexpected trailing bytes", ErrInvalidPayload)
	}

	return decodedPayload{
		version: version,
		dbBytes: dbBytes,
		notes:   notes,
	}, nil
}

func validateStandaloneSQLiteHeader(dbBytes []byte) error {
	if len(dbBytes) < sqliteHeaderSize {
		return fmt.Errorf("%w: database shorter than SQLite header", ErrInvalidPayload)
	}
	if string(dbBytes[:len(sqliteHeaderMagic)]) != sqliteHeaderMagic {
		return fmt.Errorf("%w: database lacks SQLite header magic", ErrInvalidPayload)
	}
	// Format bytes 18 and 19 equal 2 for WAL mode; a packaged standalone
	// database must have been checkpointed and switched out of WAL mode.
	if dbBytes[18] == 2 || dbBytes[19] == 2 {
		return fmt.Errorf("%w: database still in WAL format", ErrInvalidPayload)
	}
	return nil
}
