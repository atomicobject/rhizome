package attestation

import (
	"crypto/subtle"
	"slices"
	"time"
)

var (
	allowedPayloadKeys = map[string]struct{}{
		"module_id":   {},
		"digest":      {},
		"timestamp":   {},
		"pcrs":        {},
		"certificate": {},
		"cabundle":    {},
		"public_key":  {},
		"user_data":   {},
		"nonce":       {},
	}
	requiredPayloadKeys = []string{
		"cabundle",
		"certificate",
		"digest",
		"module_id",
		"nonce",
		"pcrs",
		"public_key",
		"timestamp",
	}
)

type parsedPayload struct {
	docTime     time.Time
	pcrs        map[int][]byte
	certificate []byte
	cabundle    [][]byte
}

func parsePayload(
	payloadBytes, nonce, publicKey []byte,
	checkTime time.Time,
	maxAge, maxFutureSkew time.Duration,
) (parsedPayload, error) {
	raw, err := decodeCBORExact(innerCBORMode, payloadBytes, "attestation payload")
	if err != nil {
		return parsedPayload{}, err
	}
	rawMap, ok := raw.(map[any]any)
	if !ok {
		return parsedPayload{}, newAttestationError("attestation payload must be a CBOR map")
	}

	fields := make(map[string]any, len(rawMap))
	var unknown []string
	for k, v := range rawMap {
		ks, ok := k.(string)
		if !ok {
			return parsedPayload{}, newAttestationError("attestation payload keys must be text strings")
		}
		if _, allowed := allowedPayloadKeys[ks]; !allowed {
			unknown = append(unknown, ks)
		}
		fields[ks] = v
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return parsedPayload{}, newAttestationErrorf("unexpected attestation payload fields: %v", unknown)
	}
	var missing []string
	for _, req := range requiredPayloadKeys {
		if _, present := fields[req]; !present {
			missing = append(missing, req)
		}
	}
	if len(missing) > 0 {
		return parsedPayload{}, newAttestationErrorf("missing attestation payload fields: %v", missing)
	}

	moduleID, ok := fields["module_id"].(string)
	if !ok || moduleID == "" {
		return parsedPayload{}, newAttestationError("attestation module_id must be a non-empty string")
	}
	if digest, ok := fields["digest"].(string); !ok || digest != "SHA384" {
		return parsedPayload{}, newAttestationError("attestation digest must be SHA384")
	}

	tsMs, ok := asStrictInt64(fields["timestamp"])
	if !ok || tsMs <= 0 {
		return parsedPayload{}, newAttestationError("attestation timestamp must be a positive integer")
	}
	docTime := time.UnixMilli(tsMs).UTC()
	if docTime.Before(checkTime.Add(-maxAge)) {
		return parsedPayload{}, newAttestationError("attestation document timestamp is too old")
	}
	if docTime.After(checkTime.Add(maxFutureSkew)) {
		return parsedPayload{}, newAttestationError("attestation document timestamp is in the future")
	}

	if ud, present := fields["user_data"]; present && ud != nil {
		udBytes, ok := ud.([]byte)
		if !ok || len(udBytes) > MaxUserDataBytes {
			return parsedPayload{}, newAttestationError("attestation user_data must be bytes within size limit or null")
		}
	}

	docNonce, ok := fields["nonce"].([]byte)
	if !ok || subtle.ConstantTimeCompare(docNonce, nonce) != 1 {
		return parsedPayload{}, newAttestationError("attestation nonce mismatch")
	}
	docPubKey, ok := fields["public_key"].([]byte)
	if !ok || subtle.ConstantTimeCompare(docPubKey, publicKey) != 1 {
		return parsedPayload{}, newAttestationError("attestation public_key mismatch")
	}

	pcrs, err := parsePCRMap(fields["pcrs"])
	if err != nil {
		return parsedPayload{}, err
	}

	certBytes, ok := fields["certificate"].([]byte)
	if !ok || len(certBytes) == 0 || len(certBytes) > MaxCertDERBytes {
		return parsedPayload{}, newAttestationError("invalid leaf certificate bytes")
	}
	rawBundle, ok := fields["cabundle"].([]any)
	if !ok || len(rawBundle) == 0 || len(rawBundle) > MaxCABundleLen {
		return parsedPayload{}, newAttestationError("invalid cabundle length")
	}
	cabundle := make([][]byte, len(rawBundle))
	for i, item := range rawBundle {
		entry, ok := item.([]byte)
		if !ok || len(entry) == 0 || len(entry) > MaxCertDERBytes {
			return parsedPayload{}, newAttestationErrorf("invalid cabundle[%d] bytes", i)
		}
		cabundle[i] = entry
	}
	return parsedPayload{
		docTime:     docTime,
		pcrs:        pcrs,
		certificate: certBytes,
		cabundle:    cabundle,
	}, nil
}

func parsePCRMap(raw any) (map[int][]byte, error) {
	pcrMap, ok := raw.(map[any]any)
	if !ok || len(pcrMap) == 0 || len(pcrMap) > 32 {
		return nil, newAttestationError("attestation pcrs must be a map of 1..32 registers")
	}
	pcrs := make(map[int][]byte, len(pcrMap))
	for k, v := range pcrMap {
		idx, ok := asStrictInt64(k)
		if !ok || idx < 0 || idx >= 32 {
			return nil, newAttestationError("attestation pcr index must be an integer in 0..31")
		}
		val, ok := v.([]byte)
		if !ok || len(val) != PCRSHA384Bytes {
			return nil, newAttestationError("attestation pcr value must be 48 SHA-384 bytes")
		}
		pcrs[int(idx)] = val
	}
	return pcrs, nil
}
