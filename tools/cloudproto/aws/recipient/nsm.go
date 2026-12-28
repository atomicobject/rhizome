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
	maxNSMPCRCount       = 32
)

var strictCBORDecMode = mustStrictCBORDecMode()

func mustStrictCBORDecMode() cbor.DecMode {
	mode, err := cbor.DecOptions{
		ExtraReturnErrors: cbor.ExtraDecErrorUnknownField,
	}.DecMode()
	if err != nil {
		panic(fmt.Sprintf("init strict cbor dec mode: %v", err))
	}
	return mode
}

type attester interface {
	Attest(nonce, publicKey []byte) ([]byte, error)
	Close() error
}

type nsmClient interface {
	attester
	DescribePCR(index uint16) (locked bool, data []byte, err error)
	ExtendPCR(index uint16, data []byte) ([]byte, error)
	LockPCR(index uint16) error
}

type nsmAttestationRequest struct {
	UserData  []byte `cbor:"user_data"`
	Nonce     []byte `cbor:"nonce"`
	PublicKey []byte `cbor:"public_key"`
}

type nsmDescribePCRRequest struct {
	Index uint16 `cbor:"index"`
}

type nsmExtendPCRRequest struct {
	Index uint16 `cbor:"index"`
	Data  []byte `cbor:"data"`
}

type nsmLockPCRRequest struct {
	Index uint16 `cbor:"index"`
}

type nsmRequestEnvelope struct {
	Attestation *nsmAttestationRequest `cbor:"Attestation,omitempty"`
	DescribePCR *nsmDescribePCRRequest `cbor:"DescribePCR,omitempty"`
	ExtendPCR   *nsmExtendPCRRequest   `cbor:"ExtendPCR,omitempty"`
	LockPCR     *nsmLockPCRRequest     `cbor:"LockPCR,omitempty"`
}

type nsmAttestationResponse struct {
	Document []byte `cbor:"document"`
}

type nsmDescribePCRResponse struct {
	Lock *bool  `cbor:"lock"`
	Data []byte `cbor:"data"`
}

type nsmExtendPCRResponse struct {
	Data []byte `cbor:"data"`
}

func marshalNSMRequest(env nsmRequestEnvelope) ([]byte, error) {
	encoded, err := cbor.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("encode nsm request: %w", err)
	}
	if len(encoded) > nsmRequestMaxSize {
		return nil, fmt.Errorf("nsm request exceeds %d bytes", nsmRequestMaxSize)
	}
	return encoded, nil
}

func encodeAttestationRequest(nonce, publicKey []byte) ([]byte, error) {
	if len(nonce) == 0 || len(nonce) > maxNSMNonceBytes {
		return nil, fmt.Errorf("nonce length must be between 1 and %d bytes", maxNSMNonceBytes)
	}
	if len(publicKey) == 0 || len(publicKey) > maxNSMPublicKeyBytes {
		return nil, fmt.Errorf("public_key length must be between 1 and %d bytes", maxNSMPublicKeyBytes)
	}
	return marshalNSMRequest(nsmRequestEnvelope{
		Attestation: &nsmAttestationRequest{
			UserData:  nil,
			Nonce:     nonce,
			PublicKey: publicKey,
		},
	})
}

func encodeDescribePCRRequest(index uint16) ([]byte, error) {
	if index >= maxNSMPCRCount {
		return nil, fmt.Errorf("pcr index %d out of range 0..%d", index, maxNSMPCRCount-1)
	}
	return marshalNSMRequest(nsmRequestEnvelope{
		DescribePCR: &nsmDescribePCRRequest{Index: index},
	})
}

func encodeExtendPCRRequest(index uint16, data []byte) ([]byte, error) {
	if index >= maxNSMPCRCount {
		return nil, fmt.Errorf("pcr index %d out of range 0..%d", index, maxNSMPCRCount-1)
	}
	if len(data) == 0 {
		return nil, errors.New("pcr extend data must not be empty")
	}
	return marshalNSMRequest(nsmRequestEnvelope{
		ExtendPCR: &nsmExtendPCRRequest{Index: index, Data: data},
	})
}

func encodeLockPCRRequest(index uint16) ([]byte, error) {
	if index >= maxNSMPCRCount {
		return nil, fmt.Errorf("pcr index %d out of range 0..%d", index, maxNSMPCRCount-1)
	}
	return marshalNSMRequest(nsmRequestEnvelope{
		LockPCR: &nsmLockPCRRequest{Index: index},
	})
}

func decodeNSMResponseMap(raw []byte) (string, cbor.RawMessage, error) {
	if len(raw) == 0 {
		return "", nil, errors.New("empty nsm response")
	}
	var m map[string]cbor.RawMessage
	rest, err := strictCBORDecMode.UnmarshalFirst(raw, &m)
	if err != nil {
		return "", nil, fmt.Errorf("decode nsm response: %w", err)
	}
	if len(rest) != 0 {
		return "", nil, errors.New("unexpected trailing bytes in nsm response")
	}
	if len(m) != 1 {
		return "", nil, errors.New("nsm response map must contain exactly one entry")
	}
	for k, v := range m {
		if k == "Error" {
			var code string
			if err := strictCBORDecMode.Unmarshal(v, &code); err != nil || code == "" {
				return "", nil, errors.New("invalid nsm error payload")
			}
			return "", nil, fmt.Errorf("nsm error: %s", code)
		}
		return k, v, nil
	}
	return "", nil, errors.New("empty nsm response map")
}

func decodeAttestationResponse(raw []byte) ([]byte, error) {
	key, val, err := decodeNSMResponseMap(raw)
	if err != nil {
		return nil, err
	}
	if key != "Attestation" {
		return nil, errors.New("nsm response missing attestation document")
	}
	var resp nsmAttestationResponse
	if err := strictCBORDecMode.Unmarshal(val, &resp); err != nil {
		return nil, fmt.Errorf("decode nsm attestation payload: %w", err)
	}
	if len(resp.Document) == 0 {
		return nil, errors.New("nsm response missing attestation document")
	}
	doc := make([]byte, len(resp.Document))
	copy(doc, resp.Document)
	return doc, nil
}

func decodeDescribePCRResponse(raw []byte) (bool, []byte, error) {
	key, val, err := decodeNSMResponseMap(raw)
	if err != nil {
		return false, nil, err
	}
	if key != "DescribePCR" {
		return false, nil, errors.New("nsm response missing describe_pcr payload")
	}
	var resp nsmDescribePCRResponse
	if err := strictCBORDecMode.Unmarshal(val, &resp); err != nil {
		return false, nil, fmt.Errorf("decode nsm describe_pcr payload: %w", err)
	}
	if resp.Lock == nil {
		return false, nil, errors.New("nsm describe_pcr response missing lock status")
	}
	if len(resp.Data) != pcrSHA384Bytes {
		return false, nil, fmt.Errorf("nsm describe_pcr data length %d does not match %d bytes", len(resp.Data), pcrSHA384Bytes)
	}
	data := make([]byte, len(resp.Data))
	copy(data, resp.Data)
	return *resp.Lock, data, nil
}

func decodeExtendPCRResponse(raw []byte) ([]byte, error) {
	key, val, err := decodeNSMResponseMap(raw)
	if err != nil {
		return nil, err
	}
	if key != "ExtendPCR" {
		return nil, errors.New("nsm response missing extend_pcr payload")
	}
	var resp nsmExtendPCRResponse
	if err := strictCBORDecMode.Unmarshal(val, &resp); err != nil {
		return nil, fmt.Errorf("decode nsm extend_pcr payload: %w", err)
	}
	if len(resp.Data) != pcrSHA384Bytes {
		return nil, fmt.Errorf("nsm extend_pcr data length %d does not match %d bytes", len(resp.Data), pcrSHA384Bytes)
	}
	data := make([]byte, len(resp.Data))
	copy(data, resp.Data)
	return data, nil
}

// decodeLockPCRResponse decodes NSM Response::LockPCR, which serde_cbor encodes as the
// CBOR text string "LockPCR" (unit enum variant), or {"Error": "<code">}.
func decodeLockPCRResponse(raw []byte) error {
	if len(raw) == 0 {
		return errors.New("empty nsm response")
	}
	var variant string
	if rest, err := strictCBORDecMode.UnmarshalFirst(raw, &variant); err == nil {
		if len(rest) != 0 {
			return errors.New("unexpected trailing bytes in nsm response")
		}
		if variant != "LockPCR" {
			return fmt.Errorf("unexpected nsm lock_pcr response: %q", variant)
		}
		return nil
	}
	_, _, err := decodeNSMResponseMap(raw)
	if err != nil {
		return err
	}
	return errors.New("unexpected nsm lock_pcr response")
}

type nsmRoundTrip func([]byte) ([]byte, error)

func (roundTrip nsmRoundTrip) Attest(nonce, publicKey []byte) ([]byte, error) {
	reqBuf, err := encodeAttestationRequest(nonce, publicKey)
	if err != nil {
		return nil, err
	}
	raw, err := roundTrip(reqBuf)
	if err != nil {
		return nil, err
	}
	return decodeAttestationResponse(raw)
}

func (roundTrip nsmRoundTrip) DescribePCR(index uint16) (bool, []byte, error) {
	reqBuf, err := encodeDescribePCRRequest(index)
	if err != nil {
		return false, nil, err
	}
	raw, err := roundTrip(reqBuf)
	if err != nil {
		return false, nil, err
	}
	return decodeDescribePCRResponse(raw)
}

func (roundTrip nsmRoundTrip) ExtendPCR(index uint16, data []byte) ([]byte, error) {
	reqBuf, err := encodeExtendPCRRequest(index, data)
	if err != nil {
		return nil, err
	}
	raw, err := roundTrip(reqBuf)
	if err != nil {
		return nil, err
	}
	return decodeExtendPCRResponse(raw)
}

func (roundTrip nsmRoundTrip) LockPCR(index uint16) error {
	reqBuf, err := encodeLockPCRRequest(index)
	if err != nil {
		return err
	}
	raw, err := roundTrip(reqBuf)
	if err != nil {
		return err
	}
	return decodeLockPCRResponse(raw)
}
