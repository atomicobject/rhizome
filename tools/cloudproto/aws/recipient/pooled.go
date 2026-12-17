package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type pooledState int

const (
	pooledStateInit pooledState = iota
	pooledStatePrepared
	pooledStateBound
	pooledStateFatal
)

var errRecipientTerminated = errors.New("recipient terminated after fatal error")

type rsaKeyGenerator func() (*rsa.PrivateKey, error)

func defaultRSAKeyGenerator() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, rsaKeyBits)
}

type pooledRequestMessage struct {
	Op       *string `json:"op"`
	Run      *string `json:"run"`
	Vault    *string `json:"vault"`
	Nonce    *string `json:"nonce"`
	Envelope *string `json:"envelope"`
}

type pooledRecipientService struct {
	nsm        nsmClient
	keygen     rsaKeyGenerator
	state      pooledState
	priv       *rsa.PrivateKey
	pubSPKI    []byte
	pubSPKIB64 string
	boundRun   string
	boundVault string
	boundPCR16 [pcrSHA384Bytes]byte
}

func newPooledRecipientService(nsm nsmClient, keygen rsaKeyGenerator) (*pooledRecipientService, error) {
	if nsm == nil {
		return nil, errors.New("missing nsm client")
	}
	if keygen == nil {
		keygen = defaultRSAKeyGenerator
	}
	return &pooledRecipientService{
		nsm:    nsm,
		keygen: keygen,
		state:  pooledStateInit,
	}, nil
}

func (s *pooledRecipientService) closeSecrets() {
	clearPrivateKey(s.priv)
	s.priv = nil
}

func (s *pooledRecipientService) failFatal(reason string) (responseMessage, error) {
	s.closeSecrets()
	s.state = pooledStateFatal
	return responseMessage{Error: reason}, errors.New(reason)
}

func decodePooledRequestLine(line []byte) (pooledRequestMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()

	var req pooledRequestMessage
	if err := dec.Decode(&req); err != nil {
		return pooledRequestMessage{}, errors.New("malformed json request")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return pooledRequestMessage{}, errors.New("unexpected trailing json data")
	}

	if req.Op != nil {
		if req.Nonce != nil || req.Envelope != nil {
			return pooledRequestMessage{}, errors.New("control op must not include nonce or envelope")
		}
		switch *req.Op {
		case "prepare":
			if req.Run != nil || req.Vault != nil {
				return pooledRequestMessage{}, errors.New("prepare op must not include run or vault")
			}
			return req, nil
		case "bind":
			if req.Run == nil || req.Vault == nil {
				return pooledRequestMessage{}, errors.New("bind op requires run and vault")
			}
			return req, nil
		default:
			return pooledRequestMessage{}, errors.New("unsupported op")
		}
	}

	if req.Run != nil || req.Vault != nil {
		return pooledRequestMessage{}, errors.New("run and vault are only valid for bind op")
	}
	hasNonce := req.Nonce != nil
	hasEnvelope := req.Envelope != nil
	if hasNonce == hasEnvelope {
		return pooledRequestMessage{}, errors.New("request must specify op, nonce, or envelope")
	}
	return req, nil
}

func (s *pooledRecipientService) handleLine(line []byte) (responseMessage, error) {
	if s.state == pooledStateFatal {
		return responseMessage{Error: errRecipientTerminated.Error()}, errRecipientTerminated
	}

	req, err := decodePooledRequestLine(line)
	if err != nil {
		return responseMessage{Error: err.Error()}, nil
	}

	if req.Op != nil {
		switch *req.Op {
		case "prepare":
			return s.handlePrepare()
		case "bind":
			return s.handleBind(*req.Run, *req.Vault)
		}
	}

	if req.Nonce != nil {
		if s.state != pooledStateBound {
			return responseMessage{Error: "recipient must be bound and locked before attestation"}, nil
		}
		nonce, err := decodeStrictBase64(*req.Nonce)
		if err != nil {
			return responseMessage{Error: "invalid nonce base64"}, nil
		}
		if len(nonce) == 0 || len(nonce) > maxNSMNonceBytes {
			return responseMessage{Error: fmt.Sprintf("nonce must be 1..%d bytes", maxNSMNonceBytes)}, nil
		}
		doc, err := s.nsm.Attest(nonce, s.pubSPKI)
		if err != nil {
			return responseMessage{Error: fmt.Sprintf("attestation failed: %v", err)}, nil
		}
		return responseMessage{
			Document:  base64.StdEncoding.EncodeToString(doc),
			PublicKey: s.pubSPKIB64,
		}, nil
	}

	if s.state != pooledStateBound {
		return responseMessage{Error: "recipient must be bound and locked before unwrap"}, nil
	}
	envelope, err := decodeStrictBase64(*req.Envelope)
	if err != nil {
		return responseMessage{Error: "invalid envelope base64"}, nil
	}
	if len(envelope) == 0 || len(envelope) > maxCMSEnvelopeBytes {
		return responseMessage{Error: fmt.Sprintf("envelope must be 1..%d bytes", maxCMSEnvelopeBytes)}, nil
	}
	secret, err := decryptCMSEnvelope(s.priv, envelope)
	if err != nil {
		return responseMessage{Error: fmt.Sprintf("decrypt failed: %v", err)}, nil
	}
	encodedSecret := base64.StdEncoding.EncodeToString(secret)
	clear(secret)
	return responseMessage{Secret: encodedSecret}, nil
}

func (s *pooledRecipientService) handlePrepare() (responseMessage, error) {
	if s.state != pooledStateInit {
		return s.failFatal("duplicate prepare")
	}
	priv, err := s.keygen()
	if err != nil {
		return s.failFatal(fmt.Sprintf("key generation failed: %v", err))
	}
	if priv == nil || priv.N == nil || priv.N.BitLen() < rsaKeyBits {
		clearPrivateKey(priv)
		return s.failFatal(fmt.Sprintf("recipient RSA key must be at least %d bits", rsaKeyBits))
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		clearPrivateKey(priv)
		return s.failFatal(fmt.Sprintf("marshal public key SPKI: %v", err))
	}
	s.priv = priv
	s.pubSPKI = pubDER
	s.pubSPKIB64 = base64.StdEncoding.EncodeToString(pubDER)
	s.state = pooledStatePrepared
	return responseMessage{
		Ok:        true,
		PublicKey: s.pubSPKIB64,
	}, nil
}

func (s *pooledRecipientService) handleBind(run, vault string) (responseMessage, error) {
	if s.state == pooledStateBound {
		return s.failFatal("duplicate bind")
	}
	if s.state != pooledStatePrepared {
		return responseMessage{Error: "recipient must be prepared before bind"}, nil
	}

	binding, err := encodeVaultBinding(run, vault)
	if err != nil {
		return responseMessage{Error: err.Error()}, nil
	}
	expected, err := computeExtendedPCR16(binding)
	if err != nil {
		return s.failFatal(err.Error())
	}

	// Step 1: Assert PCR16 is all-zero and unlocked before mutating hardware state.
	lockedBefore, current, err := s.nsm.DescribePCR(pooledPCRIndex)
	if err != nil {
		return s.failFatal(fmt.Sprintf("describe pcr16 failed: %v", err))
	}
	if lockedBefore {
		return s.failFatal("pcr16 is already locked")
	}
	if len(current) != pcrSHA384Bytes || !bytes.Equal(current, zeroPCRDigest[:]) {
		return s.failFatal("pcr16 is not zero")
	}

	// Step 2: Extend PCR16 with the canonical domain-separated vault binding.
	extended, err := s.nsm.ExtendPCR(pooledPCRIndex, binding)
	if err != nil {
		return s.failFatal(fmt.Sprintf("extend pcr16 failed: %v", err))
	}
	if len(extended) != pcrSHA384Bytes || subtle.ConstantTimeCompare(extended, expected[:]) != 1 {
		return s.failFatal("extended pcr16 digest mismatch")
	}

	// Step 3: Irreversibly lock PCR16 for the lifetime of this enclave.
	if err := s.nsm.LockPCR(pooledPCRIndex); err != nil {
		return s.failFatal(fmt.Sprintf("lock pcr16 failed: %v", err))
	}

	// Step 4: Re-read PCR16 and verify locked status and exact expected digest.
	lockedAfter, verified, err := s.nsm.DescribePCR(pooledPCRIndex)
	if err != nil {
		return s.failFatal(fmt.Sprintf("verify pcr16 failed: %v", err))
	}
	if !lockedAfter {
		return s.failFatal("pcr16 failed to lock")
	}
	if len(verified) != pcrSHA384Bytes || subtle.ConstantTimeCompare(verified, expected[:]) != 1 {
		return s.failFatal("locked pcr16 digest mismatch")
	}

	s.boundRun = run
	s.boundVault = vault
	s.boundPCR16 = expected
	s.state = pooledStateBound
	return responseMessage{Ok: true}, nil
}

func decodeStrictBase64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("base64 contains line break")
	}
	return base64.StdEncoding.DecodeString(s)
}

func clearPrivateKey(priv *rsa.PrivateKey) {
	if priv == nil {
		return
	}
	if priv.D != nil {
		clear(priv.D.Bits())
	}
	for _, p := range priv.Primes {
		if p != nil {
			clear(p.Bits())
		}
	}
	if priv.Precomputed.Dp != nil {
		clear(priv.Precomputed.Dp.Bits())
	}
	if priv.Precomputed.Dq != nil {
		clear(priv.Precomputed.Dq.Bits())
	}
	if priv.Precomputed.Qinv != nil {
		clear(priv.Precomputed.Qinv.Bits())
	}
}
