//go:build cloudproto_test_recipient

package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	maxLineBytes  = 256 << 10
	envelopeLabel = "rhizome-cloudproto-test-envelope-v1"
)

type helperRequest struct {
	Nonce    string `json:"nonce,omitempty"`
	Envelope string `json:"envelope,omitempty"`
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

func main() {
	if len(os.Args) != 1 {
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

	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		line, eof, err := readLine(reader)
		if err != nil {
			os.Exit(1)
		}
		if eof {
			return
		}
		resp, err := handle(line, key, pubDER)
		if err != nil {
			resp, _ = json.Marshal(errorReply{Error: err.Error()})
		}
		resp = append(resp, '\n')
		if _, err := os.Stdout.Write(resp); err != nil {
			os.Exit(1)
		}
	}
}

func handle(line []byte, key *rsa.PrivateKey, pubDER []byte) ([]byte, error) {
	var req helperRequest
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, errors.New("malformed request")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing tokens")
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
			"public_key": base64.StdEncoding.EncodeToString(pubDER),
		})
		if err != nil {
			return nil, errors.New("encode document failed")
		}
		return json.Marshal(attestReply{
			Document:  base64.StdEncoding.EncodeToString(doc),
			PublicKey: base64.StdEncoding.EncodeToString(pubDER),
		})
	}

	envelope, err := decodeB64(req.Envelope)
	if err != nil || len(envelope) == 0 {
		return nil, errors.New("invalid envelope")
	}
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, envelope, []byte(envelopeLabel))
	if err != nil || len(plain) != 32 {
		return nil, errors.New("unwrap failed")
	}
	out, err := json.Marshal(unwrapReply{
		Secret: base64.StdEncoding.EncodeToString(plain),
	})
	clear(plain)
	return out, err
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
