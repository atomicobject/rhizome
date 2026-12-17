package readerclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
)

type jsonObject map[string]json.RawMessage

func parseStrictJSONObject(raw []byte) (jsonObject, error) {
	if !utf8.Valid(raw) {
		return nil, authErr("malformed JSON frame")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, authErr("malformed JSON frame")
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, authErr("frame payload must be a JSON object")
	}
	obj := make(jsonObject)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, authErr("malformed JSON frame")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, authErr("malformed JSON frame")
		}
		if _, dup := obj[key]; dup {
			return nil, authErr("duplicate key in JSON object")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, authErr("malformed JSON frame")
		}
		obj[key] = val
	}
	endTok, err := dec.Token()
	if err != nil || endTok != json.Delim('}') {
		return nil, authErr("malformed JSON frame")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, authErr("trailing tokens after JSON object")
	}
	return obj, nil
}

func readJSONObject(r io.Reader, maxBytes int) (jsonObject, error) {
	raw, err := readFrame(r, maxBytes)
	if err != nil {
		return nil, err
	}
	return parseStrictJSONObject(raw)
}

func (o jsonObject) reqBool(key string) (bool, error) {
	raw, ok := o[key]
	if !ok {
		return false, authErr("missing boolean " + key + " field")
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("true")) {
		return true, nil
	}
	if bytes.Equal(trimmed, []byte("false")) {
		return false, nil
	}
	return false, authErr("non-boolean " + key + " field")
}

func (o jsonObject) reqUint64(key string) (uint64, error) {
	raw, ok := o[key]
	if !ok {
		return 0, authErr("missing integer " + key + " field")
	}
	s := string(bytes.TrimSpace(raw))
	if s == "" || s[0] < '0' || s[0] > '9' || strings.ContainsAny(s, ".eE+-") {
		return 0, authErr("invalid integer " + key + " field")
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, authErr("invalid integer " + key + " field")
	}
	return v, nil
}

func (o jsonObject) optPosInt64(key string) (int64, bool, error) {
	raw, ok := o[key]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, false, nil
	}
	s := string(bytes.TrimSpace(raw))
	if s == "" || strings.ContainsAny(s, ".eE+-") || s[0] < '0' || s[0] > '9' {
		return 0, false, authErr("invalid reader footprint")
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 1 {
		return 0, false, authErr("invalid reader footprint")
	}
	return v, true, nil
}

func (o jsonObject) optNonNegFloat(key string) (float64, bool, error) {
	raw, ok := o[key]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, false, nil
	}
	s := string(bytes.TrimSpace(raw))
	if s == "" || s[0] == '"' || s == "true" || s == "false" || s[0] == '[' || s[0] == '{' {
		return 0, false, authErr("malformed guest timing")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false, authErr("malformed guest timing")
	}
	return v, true, nil
}

func (o jsonObject) reqString(key string) (string, error) {
	raw, ok := o[key]
	if !ok {
		return "", authErr("missing string " + key + " field")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", authErr("non-string " + key + " field")
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", authErr("malformed string " + key + " field")
	}
	return s, nil
}

func (o jsonObject) reqHex32(key string) (string, [32]byte, error) {
	s, err := o.reqString(key)
	if err != nil {
		return "", [32]byte{}, err
	}
	raw, err := confidential.DecodeHex32(s)
	if err != nil {
		return "", [32]byte{}, authErr(key + " must be 64 lowercase hex characters")
	}
	return s, raw, nil
}

func (o jsonObject) reqBase64(key string, maxBytes int) ([]byte, error) {
	s, err := o.reqString(key)
	if err != nil {
		return nil, err
	}
	raw, err := confidential.DecodeBase64Strict(s, maxBytes)
	if err != nil {
		return nil, authErr("malformed base64 " + key + " field")
	}
	return raw, nil
}

func (o jsonObject) reqBase64Exact(key string, exactLen int) ([]byte, error) {
	s, err := o.reqString(key)
	if err != nil {
		return nil, err
	}
	raw, err := confidential.DecodeBase64Exact(s, exactLen)
	if err != nil {
		return nil, authErr("malformed base64 " + key + " field")
	}
	return raw, nil
}

func (o jsonObject) reqNonEmptyStrings(key string) ([]string, error) {
	raw, ok := o[key]
	if !ok {
		return nil, authErr("malformed search ids in reply")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' {
		return nil, authErr("malformed search ids in reply")
	}
	var rawElems []json.RawMessage
	if err := json.Unmarshal(trimmed, &rawElems); err != nil {
		return nil, authErr("malformed search ids in reply")
	}
	out := make([]string, len(rawElems))
	for i, elem := range rawElems {
		et := bytes.TrimSpace(elem)
		if len(et) < 2 || et[0] != '"' {
			return nil, authErr("malformed search ids in reply")
		}
		var item string
		if err := json.Unmarshal(et, &item); err != nil || item == "" {
			return nil, authErr("malformed search ids in reply")
		}
		out[i] = item
	}
	return out, nil
}

func checkOuterV2(obj jsonObject, expectedOp string) error {
	v, err := obj.reqUint64("v")
	if err != nil || v != confidential.PooledProtocolVersion {
		return staleReplyErr("unexpected protocol version in response")
	}
	op, err := obj.reqString("op")
	if err != nil || op != expectedOp {
		return staleReplyErr("unexpected op in response")
	}
	okVal, err := obj.reqBool("ok")
	if err != nil {
		return authErr("missing boolean ok field in response")
	}
	if !okVal {
		code, err := obj.reqString("code")
		if err != nil {
			return authErr("guest returned malformed error code")
		}
		return errorFromCode(code)
	}
	return nil
}
