package readerclient

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const (
	MaxControlFrameBytes = readerwire.MaxV2RequestFrameBytes
	MaxReplyFrameBytes   = readerwire.MaxV2ReplyFrameBytes
	MaxRelayControlBytes = 10 << 20
	MaxObjectBytes       = 128 << 20
	MaxReadBodyBytes     = 4 << 20
	MaxAckCiphertext     = 64 << 10

	ObjectRefHeader    = uint32(0xFFFFFFFF)
	ObjectRefWireBytes = 44

	writeChunkBytes = 256 << 10
)

var objectRefMagic = [4]byte{'R', 'Z', 'O', 0x01}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		chunk := data
		if len(chunk) > writeChunkBytes {
			chunk = chunk[:writeChunkBytes]
		}
		n, err := w.Write(chunk)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(chunk) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func EncodeFrame(payload []byte, maxBytes int) ([]byte, error) {
	if maxBytes < 1 || maxBytes > MaxObjectBytes {
		return nil, fmt.Errorf("%w: max_bytes out of bounds", ErrRelayValidation)
	}
	if len(payload) < 1 || len(payload) > maxBytes {
		return nil, fmt.Errorf("%w: frame payload length %d outside [1, %d]", ErrRelayValidation, len(payload), maxBytes)
	}
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	return out, nil
}

func EncodeObjectRef(sha256Hex string, size uint32) ([]byte, error) {
	digest, err := readerwire.DecodeHex32(sha256Hex)
	if err != nil {
		return nil, fmt.Errorf("%w: sha256 must be 64 lowercase hex characters", ErrRelayValidation)
	}
	if size < 1 || size > MaxObjectBytes {
		return nil, fmt.Errorf("%w: object size must be in [1, %d]", ErrRelayValidation, MaxObjectBytes)
	}
	out := make([]byte, ObjectRefWireBytes)
	binary.BigEndian.PutUint32(out[0:4], ObjectRefHeader)
	copy(out[4:8], objectRefMagic[:])
	binary.BigEndian.PutUint32(out[8:12], size)
	copy(out[12:44], digest[:])
	return out, nil
}

func writeFrame(w io.Writer, payload []byte) error {
	if len(payload) == 0 || uint64(len(payload)) > uint64(^uint32(0)) {
		return fmt.Errorf("%w: frame payload length out of bounds", ErrInvalidInput)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if err := writeAll(w, hdr[:]); err != nil {
		return fmt.Errorf("%w: write frame failed: %v", ErrProtocol, err)
	}
	if err := writeAll(w, payload); err != nil {
		return fmt.Errorf("%w: write frame failed: %v", ErrProtocol, err)
	}
	return nil
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func encodeJSONFrame(v any) ([]byte, error) {
	encoded, err := marshalCompactJSON(v)
	if err != nil {
		return nil, fmt.Errorf("%w: encode JSON frame: %v", ErrProtocol, err)
	}
	if len(encoded) > MaxControlFrameBytes {
		return nil, fmt.Errorf("%w: control frame exceeds maximum size", ErrInvalidInput)
	}
	return encoded, nil
}

func writeJSONFrame(w io.Writer, v any) error {
	encoded, err := encodeJSONFrame(v)
	if err != nil {
		return err
	}
	return writeFrame(w, encoded)
}

func readFrame(r io.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("%w: max_bytes must be positive", ErrInvalidInput)
	}
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, protocolErr("unexpected EOF on guest stream")
		}
		return nil, fmt.Errorf("%w: read frame failed: %v", ErrProtocol, err)
	}
	length := binary.BigEndian.Uint32(hdr[:])
	if length == 0 {
		return nil, protocolErr("empty frame on guest stream")
	}
	if uint64(length) > uint64(maxBytes) {
		return nil, fmt.Errorf("%w: frame length %d exceeds maximum %d", ErrProtocol, length, maxBytes)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, protocolErr("unexpected EOF on guest stream")
		}
		return nil, fmt.Errorf("%w: read frame failed: %v", ErrProtocol, err)
	}
	return payload, nil
}

// ReadFrame reads one bounded u32-BE framed payload, returning (nil, nil) on clean EOF.
func ReadFrame(r io.Reader, maxBytes int) ([]byte, error) {
	if maxBytes < 1 || maxBytes > MaxObjectBytes {
		return nil, fmt.Errorf("%w: max_bytes out of bounds", ErrRelayValidation)
	}
	var hdr [4]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: truncated frame header from relay", ErrRelay)
	}
	length := binary.BigEndian.Uint32(hdr[:])
	if length == 0 || uint64(length) > uint64(maxBytes) {
		return nil, fmt.Errorf("%w: frame length %d outside [1, %d]", ErrRelay, length, maxBytes)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("%w: truncated frame payload from relay", ErrRelay)
	}
	return payload, nil
}

func issuerPublicKeyHex(signer []byte) string {
	return hex.EncodeToString(signer[32:])
}
