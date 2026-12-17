package decision

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	maxMessageBytes = 4096
	maxFieldBytes   = 128
	maxImageBytes   = 256

	kindHealth = "health"
	kindDecide = "decide"
)

var (
	ErrClosed       = errors.New("decision client closed")
	ErrInvalidInput = errors.New("invalid decision input")
	ErrProtocol     = errors.New("authorizer protocol error")
	ErrHelperExited = errors.New("authorizer helper exited")
)

type wireRequest struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Subject   string `json:"subject,omitempty"`
	Vault     string `json:"vault,omitempty"`
	Operation string `json:"operation,omitempty"`
}

type wireResponse struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	OK        *bool  `json:"ok,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Vault     string `json:"vault,omitempty"`
	Operation string `json:"operation,omitempty"`
	Allow     *bool  `json:"allow,omitempty"`
}

func newRequestID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate request id: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func validToken(s string) bool {
	if len(s) == 0 || len(s) > maxFieldBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == ':' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return false
		}
	}
	return true
}

func validImageRef(image string) bool {
	if len(image) == 0 || len(image) > maxImageBytes || image[0] == '-' {
		return false
	}
	for i := 0; i < len(image); i++ {
		c := image[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func encodeRequest(req wireRequest) ([]byte, error) {
	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	encoded = append(encoded, '\n')
	if len(encoded) > maxMessageBytes {
		return nil, fmt.Errorf("%w: request exceeds %d bytes", ErrInvalidInput, maxMessageBytes)
	}
	return encoded, nil
}

func readBoundedLine(reader *bufio.Reader) ([]byte, error) {
	raw, err := reader.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, fmt.Errorf("%w: reply exceeds %d bytes", ErrProtocol, maxMessageBytes)
		}
		if errors.Is(err, io.EOF) {
			return nil, ErrHelperExited
		}
		return nil, fmt.Errorf("%w: %v", ErrHelperExited, err)
	}
	trimmed := bytes.TrimSuffix(raw, []byte{'\n'})
	trimmed = bytes.TrimSuffix(trimmed, []byte{'\r'})
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%w: empty reply", ErrProtocol)
	}
	return append([]byte(nil), trimmed...), nil
}

func decodeStrictResponse(raw []byte) (wireResponse, error) {
	var resp wireResponse
	// Both ends emit compact struct JSON. A round trip rejects duplicate
	// fields and case aliases that encoding/json otherwise silently merges.
	if json.Unmarshal(raw, &resp) != nil {
		return wireResponse{}, ErrProtocol
	}
	encoded, err := json.Marshal(resp)
	if err != nil || !bytes.Equal(encoded, raw) {
		return wireResponse{}, fmt.Errorf("%w: noncanonical response", ErrProtocol)
	}
	return resp, nil
}

func decodeHealthResponse(raw []byte, expectedID string) error {
	resp, err := decodeStrictResponse(raw)
	if err != nil {
		return err
	}
	if resp.Kind != kindHealth || resp.ID != expectedID || resp.OK == nil || !*resp.OK {
		return fmt.Errorf("%w: health response mismatch", ErrProtocol)
	}
	if resp.Subject != "" || resp.Vault != "" || resp.Operation != "" || resp.Allow != nil {
		return fmt.Errorf("%w: unexpected fields in health response", ErrProtocol)
	}
	return nil
}

func decodeDecideResponse(raw []byte, req wireRequest) (bool, error) {
	resp, err := decodeStrictResponse(raw)
	if err != nil {
		return false, err
	}
	if resp.Kind != kindDecide || resp.ID != req.ID {
		return false, fmt.Errorf("%w: decision correlation mismatch", ErrProtocol)
	}
	if resp.Subject != req.Subject || resp.Vault != req.Vault || resp.Operation != req.Operation {
		return false, fmt.Errorf("%w: decision subject, vault, or operation mismatch", ErrProtocol)
	}
	if resp.Allow == nil || resp.OK != nil {
		return false, fmt.Errorf("%w: invalid decision fields", ErrProtocol)
	}
	return *resp.Allow, nil
}
