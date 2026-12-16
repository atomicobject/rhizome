package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	rsaKeyBits          = 2048
	maxRequestLineBytes = 256 * 1024
)

type requestMessage struct {
	Nonce    *string `json:"nonce"`
	Envelope *string `json:"envelope"`
}

type responseMessage struct {
	Document  string `json:"document,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	Secret    string `json:"secret,omitempty"`
	Error     string `json:"error,omitempty"`
}

type recipientService struct {
	priv       *rsa.PrivateKey
	pubSPKI    []byte
	pubSPKIB64 string
	attester   attester
}

func newRecipientService(att attester, priv *rsa.PrivateKey) (*recipientService, error) {
	if att == nil {
		return nil, errors.New("missing attester")
	}
	if priv == nil {
		return nil, errors.New("missing recipient private key")
	}
	if priv.N.BitLen() < rsaKeyBits {
		return nil, fmt.Errorf("recipient RSA key must be at least %d bits", rsaKeyBits)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("marshal public key SPKI: %w", err)
	}
	return &recipientService{
		priv:       priv,
		pubSPKI:    pubDER,
		pubSPKIB64: base64.StdEncoding.EncodeToString(pubDER),
		attester:   att,
	}, nil
}

func (s *recipientService) handleLine(line []byte) responseMessage {
	req, err := decodeRequestLine(line)
	if err != nil {
		return responseMessage{Error: err.Error()}
	}

	if req.Nonce != nil {
		nonce, err := base64.StdEncoding.DecodeString(*req.Nonce)
		if err != nil {
			return responseMessage{Error: "invalid nonce base64"}
		}
		if len(nonce) == 0 || len(nonce) > maxNSMNonceBytes {
			return responseMessage{Error: fmt.Sprintf("nonce must be 1..%d bytes", maxNSMNonceBytes)}
		}
		doc, err := s.attester.Attest(nonce, s.pubSPKI)
		if err != nil {
			return responseMessage{Error: fmt.Sprintf("attestation failed: %v", err)}
		}
		return responseMessage{
			Document:  base64.StdEncoding.EncodeToString(doc),
			PublicKey: s.pubSPKIB64,
		}
	}

	envelope, err := base64.StdEncoding.DecodeString(*req.Envelope)
	if err != nil {
		return responseMessage{Error: "invalid envelope base64"}
	}
	if len(envelope) == 0 || len(envelope) > maxCMSEnvelopeBytes {
		return responseMessage{Error: fmt.Sprintf("envelope must be 1..%d bytes", maxCMSEnvelopeBytes)}
	}
	secret, err := decryptCMSEnvelope(s.priv, envelope)
	if err != nil {
		return responseMessage{Error: fmt.Sprintf("decrypt failed: %v", err)}
	}
	encodedSecret := base64.StdEncoding.EncodeToString(secret)
	clear(secret)
	return responseMessage{Secret: encodedSecret}
}

func decodeRequestLine(line []byte) (requestMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()

	var req requestMessage
	if err := dec.Decode(&req); err != nil {
		return requestMessage{}, errors.New("malformed json request")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return requestMessage{}, errors.New("unexpected trailing json data")
	}

	hasNonce := req.Nonce != nil
	hasEnvelope := req.Envelope != nil
	if hasNonce == hasEnvelope {
		return requestMessage{}, errors.New("request must specify exactly one of nonce or envelope")
	}
	return req, nil
}

func readBoundedLine(r *bufio.Reader, limit int) ([]byte, bool, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(line)+len(frag) > limit {
			return nil, false, errors.New("request line exceeds limit")
		}
		line = append(line, frag...)
		if err == nil {
			line = bytes.TrimSuffix(line, []byte{'\n'})
			line = bytes.TrimSuffix(line, []byte{'\r'})
			return line, true, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 {
				return nil, false, nil
			}
			line = bytes.TrimSuffix(line, []byte{'\r'})
			return line, true, nil
		}
		return nil, false, err
	}
}

func serve(in io.Reader, out io.Writer, svc *recipientService) error {
	reader := bufio.NewReaderSize(in, 4096)
	writer := bufio.NewWriterSize(out, 4096)

	for {
		line, ok, err := readBoundedLine(reader, maxRequestLineBytes)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		resp := svc.handleLine(line)
		encoded, err := json.Marshal(resp)
		if err != nil {
			return fmt.Errorf("encode response: %w", err)
		}
		encoded = append(encoded, '\n')
		if _, err := writer.Write(encoded); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
}

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "recipient accepts no command-line arguments")
		os.Exit(2)
	}

	att, err := openNSM()
	if err != nil {
		fmt.Fprintf(os.Stderr, "recipient failed to open nsm: %v\n", err)
		os.Exit(1)
	}
	defer att.Close()

	priv, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "recipient failed to generate key: %v\n", err)
		os.Exit(1)
	}

	svc, err := newRecipientService(att, priv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "recipient init failed: %v\n", err)
		os.Exit(1)
	}

	if err := serve(os.Stdin, os.Stdout, svc); err != nil {
		fmt.Fprintf(os.Stderr, "recipient stopped: %v\n", err)
		os.Exit(1)
	}
}
