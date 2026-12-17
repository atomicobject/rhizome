package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
)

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
