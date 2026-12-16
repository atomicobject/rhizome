package main

import (
	"errors"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

const (
	nsmRequestMaxSize    = 0x1000
	nsmResponseMaxSize   = 0x3000
	maxNSMNonceBytes     = 512
	maxNSMPublicKeyBytes = 1024
)

type attester interface {
	Attest(nonce, publicKey []byte) ([]byte, error)
	Close() error
}

type nsmAttestationRequest struct {
	UserData  []byte `cbor:"user_data"`
	Nonce     []byte `cbor:"nonce"`
	PublicKey []byte `cbor:"public_key"`
}

type nsmRequestEnvelope struct {
	Attestation *nsmAttestationRequest `cbor:"Attestation"`
}

type nsmAttestationResponse struct {
	Document []byte `cbor:"document"`
}

type nsmResponseEnvelope struct {
	Attestation *nsmAttestationResponse `cbor:"Attestation"`
	Error       string                  `cbor:"Error"`
}

func encodeAttestationRequest(nonce, publicKey []byte) ([]byte, error) {
	if len(nonce) == 0 || len(nonce) > maxNSMNonceBytes {
		return nil, fmt.Errorf("nonce length must be between 1 and %d bytes", maxNSMNonceBytes)
	}
	if len(publicKey) == 0 || len(publicKey) > maxNSMPublicKeyBytes {
		return nil, fmt.Errorf("public_key length must be between 1 and %d bytes", maxNSMPublicKeyBytes)
	}
	encoded, err := cbor.Marshal(nsmRequestEnvelope{
		Attestation: &nsmAttestationRequest{
			UserData:  nil,
			Nonce:     nonce,
			PublicKey: publicKey,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("encode nsm request: %w", err)
	}
	if len(encoded) > nsmRequestMaxSize {
		return nil, fmt.Errorf("nsm request exceeds %d bytes", nsmRequestMaxSize)
	}
	return encoded, nil
}

func decodeAttestationResponse(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty nsm response")
	}
	var resp nsmResponseEnvelope
	rest, err := cbor.UnmarshalFirst(raw, &resp)
	if err != nil {
		return nil, fmt.Errorf("decode nsm response: %w", err)
	}
	if len(rest) != 0 {
		return nil, errors.New("unexpected trailing bytes in nsm response")
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("nsm error: %s", resp.Error)
	}
	if resp.Attestation == nil || len(resp.Attestation.Document) == 0 {
		return nil, errors.New("nsm response missing attestation document")
	}
	doc := make([]byte, len(resp.Attestation.Document))
	copy(doc, resp.Attestation.Document)
	return doc, nil
}
