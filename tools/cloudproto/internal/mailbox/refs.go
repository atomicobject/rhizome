package mailbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

func sha256OfStandardBase64(raw []byte) string {
	// Multiple of 3 bytes ensures intermediate base64 chunks emit no padding.
	const rawChunk = 65532
	hasher := sha256.New()
	encBuf := make([]byte, base64.StdEncoding.EncodedLen(rawChunk))
	for off := 0; off < len(raw); off += rawChunk {
		end := min(off+rawChunk, len(raw))
		chunk := raw[off:end]
		n := base64.StdEncoding.EncodedLen(len(chunk))
		base64.StdEncoding.Encode(encBuf[:n], chunk)
		_, _ = hasher.Write(encBuf[:n])
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func matchPublishedBase64(s string, published map[string]PublishedObject) (PublishedObject, bool) {
	var scratch [65536]byte
	hasher := sha256.New()
	for off := 0; off < len(s); off += len(scratch) {
		n := copy(scratch[:], s[off:])
		for i := 0; i < n; i++ {
			if scratch[i] > 0x7f {
				return PublishedObject{}, false
			}
		}
		_, _ = hasher.Write(scratch[:n])
	}
	pub, ok := published[hex.EncodeToString(hasher.Sum(nil))]
	return pub, ok
}

func substituteFrameSnapshots(
	frameJSON []byte,
	publishedByB64SHA map[string]PublishedObject,
	b64Lens map[int]struct{},
	minRefBytes int64,
) ([]byte, []ObjectRef, error) {
	if len(bytes.TrimSpace(frameJSON)) == 0 {
		return nil, nil, fmt.Errorf("%w: frame must be a JSON object", ErrMailboxValidation)
	}
	dec := json.NewDecoder(bytes.NewReader(frameJSON))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: frame is not valid JSON", ErrMailboxValidation)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil, fmt.Errorf("%w: frame must be a JSON object", ErrMailboxValidation)
	}

	var out bytes.Buffer
	var refs []ObjectRef
	if err := walkJSONObject(dec, &out, nil, 0, publishedByB64SHA, b64Lens, minRefBytes, &refs); err != nil {
		return nil, nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("%w: frame contains trailing JSON tokens", ErrMailboxValidation)
	}
	return out.Bytes(), refs, nil
}

func walkJSONObject(
	dec *json.Decoder,
	out *bytes.Buffer,
	path []any,
	depth int,
	published map[string]PublishedObject,
	b64Lens map[int]struct{},
	minRefBytes int64,
	refs *[]ObjectRef,
) error {
	if depth > MaxJSONDepth {
		return fmt.Errorf("%w: frame JSON nesting exceeds depth limit", ErrMailboxValidation)
	}
	out.WriteByte('{')
	seen := make(map[string]struct{})
	first := true
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%w: malformed JSON object key", ErrMailboxValidation)
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("%w: frame object keys must be strings", ErrMailboxValidation)
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("%w: duplicate key in frame object", ErrMailboxValidation)
		}
		seen[key] = struct{}{}
		if !first {
			out.WriteByte(',')
		}
		first = false
		keyBytes, err := marshalCompactJSON(key)
		if err != nil {
			return fmt.Errorf("%w: encode object key failed", ErrMailboxValidation)
		}
		out.Write(keyBytes)
		out.WriteByte(':')
		if err := walkJSONValue(dec, out, append(path[:len(path):len(path)], key), depth+1, published, b64Lens, minRefBytes, refs); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil || endTok != json.Delim('}') {
		return fmt.Errorf("%w: unterminated JSON object", ErrMailboxValidation)
	}
	out.WriteByte('}')
	return nil
}

func walkJSONValue(
	dec *json.Decoder,
	out *bytes.Buffer,
	path []any,
	depth int,
	published map[string]PublishedObject,
	b64Lens map[int]struct{},
	minRefBytes int64,
	refs *[]ObjectRef,
) error {
	if depth > MaxJSONDepth {
		return fmt.Errorf("%w: frame JSON nesting exceeds depth limit", ErrMailboxValidation)
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: malformed JSON value", ErrMailboxValidation)
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			return walkJSONObject(dec, out, path, depth, published, b64Lens, minRefBytes, refs)
		case '[':
			out.WriteByte('[')
			for idx := 0; dec.More(); idx++ {
				if idx > 0 {
					out.WriteByte(',')
				}
				if err := walkJSONValue(dec, out, append(path[:len(path):len(path)], idx), depth+1, published, b64Lens, minRefBytes, refs); err != nil {
					return err
				}
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				return fmt.Errorf("%w: unterminated JSON array", ErrMailboxValidation)
			}
			out.WriteByte(']')
			return nil
		default:
			return fmt.Errorf("%w: unexpected JSON delimiter", ErrMailboxValidation)
		}
	case string:
		if len(b64Lens) > 0 {
			if _, ok := b64Lens[len(v)]; ok {
				if pub, matched := matchPublishedBase64(v, published); matched && pub.Size >= minRefBytes {
					if len(*refs) >= MaxRefsPerFrame {
						return fmt.Errorf("%w: frame exceeds maximum object reference count", ErrMailboxValidation)
					}
					pathCopy := make([]any, len(path))
					copy(pathCopy, path)
					*refs = append(*refs, ObjectRef{
						Path:   pathCopy,
						SHA256: pub.SHA256,
						Size:   pub.Size,
					})
					out.WriteString("null")
					return nil
				}
			}
		}
		enc, err := marshalCompactJSON(v)
		if err != nil {
			return fmt.Errorf("%w: encode string failed", ErrMailboxValidation)
		}
		out.Write(enc)
		return nil
	case json.Number:
		out.WriteString(v.String())
		return nil
	case bool:
		if v {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
		return nil
	case nil:
		out.WriteString("null")
		return nil
	default:
		return fmt.Errorf("%w: unsupported JSON value", ErrMailboxValidation)
	}
}
