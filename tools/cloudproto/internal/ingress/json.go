package ingress

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

var (
	errInvalidJSON = errors.New("invalid JSON payload")
	errJSONDepth   = errors.New("JSON exceeds maximum nesting depth")
)

func parseStrictJSONObject(raw []byte, maxDepth int) (map[string]any, error) {
	if len(raw) == 0 || !utf8.Valid(raw) {
		return nil, errInvalidJSON
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	val, err := parseStrictValue(dec, 0, maxDepth)
	if err != nil {
		return nil, err
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, errInvalidJSON
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errInvalidJSON
	}
	return obj, nil
}

func parseStrictValue(dec *json.Decoder, depth, maxDepth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, errInvalidJSON
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		if depth+1 > maxDepth {
			return nil, errJSONDepth
		}
		return parseStrictObject(dec, depth+1, maxDepth)
	case '[':
		if depth+1 > maxDepth {
			return nil, errJSONDepth
		}
		return parseStrictArray(dec, depth+1, maxDepth)
	default:
		return nil, errInvalidJSON
	}
}

func parseStrictObject(dec *json.Decoder, depth, maxDepth int) (map[string]any, error) {
	obj := make(map[string]any)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, errInvalidJSON
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errInvalidJSON
		}
		if _, exists := obj[key]; exists {
			return nil, errInvalidJSON
		}
		val, err := parseStrictValue(dec, depth, maxDepth)
		if err != nil {
			return nil, err
		}
		obj[key] = val
	}
	endTok, err := dec.Token()
	if err != nil || endTok != json.Delim('}') {
		return nil, errInvalidJSON
	}
	return obj, nil
}

func parseStrictArray(dec *json.Decoder, depth, maxDepth int) ([]any, error) {
	arr := make([]any, 0)
	for dec.More() {
		val, err := parseStrictValue(dec, depth, maxDepth)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	endTok, err := dec.Token()
	if err != nil || endTok != json.Delim(']') {
		return nil, errInvalidJSON
	}
	return arr, nil
}

func extractPositiveInt(obj map[string]any, key string) (int64, bool) {
	if obj == nil {
		return 0, false
	}
	v, ok := obj[key]
	if !ok {
		return 0, false
	}
	return asPositiveInt(v)
}

func extractOptPositiveInt(obj map[string]any, key string) (int64, bool) {
	if obj == nil {
		return 0, false
	}
	v, exists := obj[key]
	if !exists || v == nil {
		return 0, true
	}
	return asPositiveInt(v)
}

func asPositiveInt(v any) (int64, bool) {
	n, ok := asNonNegativeInt(v)
	if !ok || n <= 0 {
		return 0, false
	}
	return n, true
}

func asNonNegativeInt(v any) (int64, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := string(num)
	if len(s) == 0 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func extractNonEmptyString(obj map[string]any, key string) (string, bool) {
	if obj == nil {
		return "", false
	}
	s, ok := obj[key].(string)
	if !ok || s == "" {
		return "", false
	}
	return s, true
}
