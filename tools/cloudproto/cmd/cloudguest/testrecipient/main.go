//go:build cloudproto_test_recipient

package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	maxLineBytes  = 256 << 10
	maxLabelBytes = 64
	envelopeLabel = "rhizome-cloudproto-test-envelope-v1"
	pcr16Domain   = "rhizome-cloudproto-pcr16-vault-binding-v2"
)

type v1HelperRequest struct {
	Nonce    string `json:"nonce,omitempty"`
	Envelope string `json:"envelope,omitempty"`
}

type pooledHelperRequest struct {
	Op       string `json:"op,omitempty"`
	Run      string `json:"run,omitempty"`
	Vault    string `json:"vault,omitempty"`
	Nonce    string `json:"nonce,omitempty"`
	Envelope string `json:"envelope,omitempty"`
}

type prepareReply struct {
	OK        bool   `json:"ok"`
	PublicKey string `json:"public_key"`
}

type bindReply struct {
	OK bool `json:"ok"`
}

type attestReply struct {
	Document  string `json:"document"`
	PublicKey string `json:"public_key"`
}

type unwrapReply struct {
	Secret string `json:"secret"`
}

type errorReply struct {
	Error string `json:"error"`
}

type testRecipientState struct {
	pooled      bool
	key         *rsa.PrivateKey
	pubDER      []byte
	prepared    bool
	bound       bool
	pcr16       [48]byte
	pcr16Locked bool
	boundRun    string
	boundVault  string
}

func main() {
	pooled := false
	switch len(os.Args) {
	case 1:
	case 2:
		if os.Args[1] != "--pooled" {
			fmt.Fprintln(os.Stderr, "unexpected arguments")
			os.Exit(2)
		}
		pooled = true
	default:
		fmt.Fprintln(os.Stderr, "unexpected arguments")
		os.Exit(2)
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		fmt.Fprintln(os.Stderr, "keygen failed")
		os.Exit(1)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "marshal public key failed")
		os.Exit(1)
	}

	st := &testRecipientState{
		pooled: pooled,
		key:    key,
		pubDER: pubDER,
	}

	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		line, eof, err := readLine(reader)
		if err != nil {
			os.Exit(1)
		}
		if eof {
			return
		}
		resp, err := st.handle(line)
		if err != nil {
			resp, _ = json.Marshal(errorReply{Error: err.Error()})
		}
		resp = append(resp, '\n')
		if _, err := os.Stdout.Write(resp); err != nil {
			os.Exit(1)
		}
	}
}

func (s *testRecipientState) handle(line []byte) ([]byte, error) {
	if !s.pooled {
		return s.handleV1(line)
	}
	return s.handlePooled(line)
}

func (s *testRecipientState) handleV1(line []byte) ([]byte, error) {
	var req v1HelperRequest
	if err := decodeStrict(line, &req); err != nil {
		return nil, err
	}
	hasNonce := req.Nonce != ""
	hasEnv := req.Envelope != ""
	if hasNonce == hasEnv {
		return nil, errors.New("request must specify exactly one of nonce or envelope")
	}
	if hasNonce {
		nonce, err := decodeB64(req.Nonce)
		if err != nil || len(nonce) != 32 {
			return nil, errors.New("invalid nonce")
		}
		doc, err := json.Marshal(map[string]any{
			"test_only":  true,
			"nonce":      base64.StdEncoding.EncodeToString(nonce),
			"public_key": base64.StdEncoding.EncodeToString(s.pubDER),
		})
		if err != nil {
			return nil, errors.New("encode document failed")
		}
		return json.Marshal(attestReply{
			Document:  base64.StdEncoding.EncodeToString(doc),
			PublicKey: base64.StdEncoding.EncodeToString(s.pubDER),
		})
	}
	return s.unwrap(req.Envelope)
}

func (s *testRecipientState) handlePooled(line []byte) ([]byte, error) {
	var req pooledHelperRequest
	if err := decodeStrict(line, &req); err != nil {
		return nil, err
	}

	hasOp := req.Op != ""
	hasNonce := req.Nonce != ""
	hasEnv := req.Envelope != ""
	count := 0
	if hasOp {
		count++
	}
	if hasNonce {
		count++
	}
	if hasEnv {
		count++
	}
	if count != 1 {
		return nil, errors.New("request must specify exactly one of op, nonce, or envelope")
	}

	if hasOp {
		switch req.Op {
		case "prepare":
			if req.Run != "" || req.Vault != "" {
				return nil, errors.New("prepare accepts no run or vault")
			}
			if s.prepared || s.bound || s.pcr16Locked || !isZeroPCR16(s.pcr16) {
				return nil, errors.New("recipient already prepared or bound")
			}
			s.prepared = true
			return json.Marshal(prepareReply{
				OK:        true,
				PublicKey: base64.StdEncoding.EncodeToString(s.pubDER),
			})

		case "bind":
			if !s.prepared || s.bound || s.pcr16Locked || !isZeroPCR16(s.pcr16) {
				return nil, errors.New("recipient not in bindable state")
			}
			if !isValidLabel(req.Run) || !isValidLabel(req.Vault) {
				return nil, errors.New("invalid run or vault label")
			}
			expected := extendPCR16(s.pcr16, req.Run, req.Vault)
			if isZeroPCR16(expected) {
				return nil, errors.New("invalid pcr16 extension")
			}
			s.pcr16 = expected
			s.pcr16Locked = true
			s.bound = true
			s.boundRun = req.Run
			s.boundVault = req.Vault
			return json.Marshal(bindReply{OK: true})

		default:
			return nil, errors.New("unknown pooled op")
		}
	}

	if req.Run != "" || req.Vault != "" {
		return nil, errors.New("unexpected run or vault field")
	}
	if !s.bound || !s.pcr16Locked || isZeroPCR16(s.pcr16) {
		return nil, errors.New("recipient must be bound before attest or unwrap")
	}

	if hasNonce {
		nonce, err := decodeB64(req.Nonce)
		if err != nil || len(nonce) != 32 {
			return nil, errors.New("invalid nonce")
		}
		doc, err := json.Marshal(map[string]any{
			"test_only":    true,
			"pooled":       true,
			"nonce":        base64.StdEncoding.EncodeToString(nonce),
			"public_key":   base64.StdEncoding.EncodeToString(s.pubDER),
			"run":          s.boundRun,
			"vault":        s.boundVault,
			"pcr16":        hex.EncodeToString(s.pcr16[:]),
			"pcr16_locked": true,
		})
		if err != nil {
			return nil, errors.New("encode document failed")
		}
		return json.Marshal(attestReply{
			Document:  base64.StdEncoding.EncodeToString(doc),
			PublicKey: base64.StdEncoding.EncodeToString(s.pubDER),
		})
	}

	return s.unwrap(req.Envelope)
}

func (s *testRecipientState) unwrap(envelopeB64 string) ([]byte, error) {
	envelope, err := decodeB64(envelopeB64)
	if err != nil || len(envelope) == 0 {
		return nil, errors.New("invalid envelope")
	}
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, s.key, envelope, []byte(envelopeLabel))
	if err != nil || len(plain) != 32 {
		return nil, errors.New("unwrap failed")
	}
	out, err := json.Marshal(unwrapReply{
		Secret: base64.StdEncoding.EncodeToString(plain),
	})
	clear(plain)
	return out, err
}

func extendPCR16(prev [48]byte, run, vault string) [48]byte {
	data := make([]byte, 0, len(pcr16Domain)+len(run)+len(vault)+12)
	data = appendLP(data, pcr16Domain)
	data = appendLP(data, run)
	data = appendLP(data, vault)
	h := sha512.New384()
	_, _ = h.Write(prev[:])
	_, _ = h.Write(data)
	var out [48]byte
	h.Sum(out[:0])
	return out
}

func appendLP(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func isZeroPCR16(p [48]byte) bool {
	var zero [48]byte
	return p == zero
}

func isValidLabel(value string) bool {
	if len(value) == 0 || len(value) > maxLabelBytes || value == "." || value == ".." {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

func decodeStrict(line []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("malformed request")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("trailing tokens")
	}
	return nil
}

func decodeB64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("invalid base64")
	}
	return base64.StdEncoding.DecodeString(s)
}

func readLine(r *bufio.Reader) ([]byte, bool, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(line)+len(frag) > maxLineBytes {
			return nil, false, errors.New("line too long")
		}
		if err == nil {
			line = append(line, frag...)
			line = bytes.TrimSuffix(line, []byte{'\n'})
			line = bytes.TrimSuffix(line, []byte{'\r'})
			if len(line) == 0 {
				return nil, false, errors.New("empty line")
			}
			return line, false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, frag...)
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 && len(frag) == 0 {
				return nil, true, nil
			}
			return nil, false, errors.New("unterminated line")
		}
		return nil, false, err
	}
}
