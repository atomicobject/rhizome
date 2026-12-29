package main

import (
	"bufio"
	"bytes"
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
	Ok        bool   `json:"ok,omitempty"`
	Document  string `json:"document,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	Secret    string `json:"secret,omitempty"`
	Error     string `json:"error,omitempty"`
}

type lineHandler interface {
	handleLine(line []byte) (responseMessage, error)
	closeSecrets()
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

func (s *recipientService) closeSecrets() {
	clearPrivateKey(s.priv)
	s.priv = nil
}

func (s *recipientService) handleLine(line []byte) (responseMessage, error) {
	req, err := decodeRequestLine(line)
	if err != nil {
		return responseMessage{Error: err.Error()}, nil
	}

	if req.Nonce != nil {
		return attestResponse(*req.Nonce, s.attester, s.pubSPKI, s.pubSPKIB64), nil
	}
	return unwrapResponse(*req.Envelope, s.priv), nil
}

func attestResponse(encodedNonce string, att attester, pubSPKI []byte, pubSPKIB64 string) responseMessage {
	nonce, err := decodeStrictBase64(encodedNonce)
	if err != nil {
		return responseMessage{Error: "invalid nonce base64"}
	}
	if len(nonce) == 0 || len(nonce) > maxNSMNonceBytes {
		return responseMessage{Error: fmt.Sprintf("nonce must be 1..%d bytes", maxNSMNonceBytes)}
	}
	doc, err := att.Attest(nonce, pubSPKI)
	if err != nil {
		return responseMessage{Error: fmt.Sprintf("attestation failed: %v", err)}
	}
	return responseMessage{
		Document:  base64.StdEncoding.EncodeToString(doc),
		PublicKey: pubSPKIB64,
	}
}

func unwrapResponse(encodedEnvelope string, priv *rsa.PrivateKey) responseMessage {
	envelope, err := decodeStrictBase64(encodedEnvelope)
	if err != nil {
		return responseMessage{Error: "invalid envelope base64"}
	}
	if len(envelope) == 0 || len(envelope) > maxCMSEnvelopeBytes {
		return responseMessage{Error: fmt.Sprintf("envelope must be 1..%d bytes", maxCMSEnvelopeBytes)}
	}
	secret, err := decryptCMSEnvelope(priv, envelope)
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

func serve(in io.Reader, out io.Writer, svc lineHandler) error {
	defer svc.closeSecrets()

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
		resp, fatalErr := svc.handleLine(line)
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
		if fatalErr != nil {
			return fatalErr
		}
	}
}

func parseCLIArgs(args []string) (bool, error) {
	switch len(args) {
	case 1:
		return false, nil
	case 2:
		if args[1] == "--pooled" {
			return true, nil
		}
		return false, fmt.Errorf("unsupported argument %q; expected no arguments or --pooled", args[1])
	default:
		return false, errors.New("recipient accepts no arguments or --pooled")
	}
}

func main() {
	pooled, err := parseCLIArgs(os.Args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(2)
	}

	att, err := openNSM()
	if err != nil {
		fmt.Fprintf(os.Stderr, "recipient failed to open nsm: %v\n", err)
		os.Exit(1)
	}
	defer att.Close()

	var svc lineHandler
	if pooled {
		svc, err = newPooledRecipientService(att, defaultRSAKeyGenerator)
		if err != nil {
			fmt.Fprintf(os.Stderr, "recipient init failed: %v\n", err)
			os.Exit(1)
		}
	} else {
		priv, err := defaultRSAKeyGenerator()
		if err != nil {
			fmt.Fprintf(os.Stderr, "recipient failed to generate key: %v\n", err)
			os.Exit(1)
		}
		svc, err = newRecipientService(att, priv)
		if err != nil {
			clearPrivateKey(priv)
			fmt.Fprintf(os.Stderr, "recipient init failed: %v\n", err)
			os.Exit(1)
		}
	}

	if err := serve(os.Stdin, os.Stdout, svc); err != nil {
		fmt.Fprintf(os.Stderr, "recipient stopped: %v\n", err)
		os.Exit(1)
	}
}
