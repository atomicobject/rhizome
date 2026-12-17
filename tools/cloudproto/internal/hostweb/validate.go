package hostweb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type requestError struct {
	status  int
	errName string
	code    string
	message string
	retry   bool
}

func (e *requestError) Error() string { return e.message }

func (e *requestError) payload() map[string]any {
	out := map[string]any{
		"error":   e.errName,
		"code":    e.code,
		"message": e.message,
	}
	if e.retry {
		out["retry"] = true
	}
	return out
}

func reject(status int, errName, code, message string) *requestError {
	return &requestError{status: status, errName: errName, code: code, message: message}
}

func mapBackendError(err error) *requestError {
	switch {
	case errors.Is(err, hosted.ErrDenied):
		return reject(http.StatusForbidden, "forbidden", "FORBIDDEN", "Access denied.")
	case errors.Is(err, hosted.ErrRemoved):
		return reject(http.StatusNotFound, "removed", "REMOVED", "Note was removed or not found.")
	case errors.Is(err, hosted.ErrStale), errors.Is(err, hosted.ErrDisconnected):
		r := reject(http.StatusConflict, "stale", "STALE", "Published revision is stale; refresh and retry.")
		r.retry = true
		return r
	default:
		return reject(http.StatusServiceUnavailable, "unavailable", "UNAVAILABLE", "Backend temporarily unavailable.")
	}
}

func parseJSONObject(raw []byte) (map[string]json.RawMessage, *requestError) {
	if !utf8.Valid(raw) {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be valid UTF-8 JSON.")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be valid UTF-8 JSON.")
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be a JSON object.")
	}
	obj := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be valid UTF-8 JSON.")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_FIELD", "request keys must be strings.")
		}
		if _, dup := obj[key]; dup {
			return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Duplicate JSON key is not allowed.")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be valid UTF-8 JSON.")
		}
		obj[key] = val
	}
	endTok, err := dec.Token()
	if err != nil || endTok != json.Delim('}') {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be valid UTF-8 JSON.")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_JSON", "Request body must be a single JSON object.")
	}
	return obj, nil
}

func checkAllowedKeys(payload map[string]json.RawMessage, allowed []string) *requestError {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		allowedSet[k] = struct{}{}
	}
	unexpected := make([]string, 0)
	for key := range payload {
		if _, ok := allowedSet[key]; !ok {
			unexpected = append(unexpected, key)
		}
	}
	if len(unexpected) == 0 {
		return nil
	}
	sort.Strings(unexpected)
	for _, key := range unexpected {
		if _, forged := forgedBodyKeys[strings.ToLower(key)]; forged {
			return reject(http.StatusForbidden, "forbidden_override", "FORBIDDEN_OVERRIDE",
				fmt.Sprintf("field '%s' is forbidden in hosted read-only mode.", key))
		}
	}
	return reject(http.StatusBadRequest, "invalid_request", "UNKNOWN_FIELD",
		fmt.Sprintf("unexpected field '%s'.", unexpected[0]))
}

func checkRequiredKeys(payload map[string]json.RawMessage, required []string) *requestError {
	for _, key := range required {
		if _, ok := payload[key]; !ok {
			return reject(http.StatusBadRequest, "invalid_request", "MISSING_FIELD",
				fmt.Sprintf("missing required field '%s'.", key))
		}
	}
	return nil
}

func parseNonNegativeInt(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	val, err := strconv.ParseInt(s, 10, 64)
	if err != nil || val < 0 {
		return 0, false
	}
	return val, true
}

func parseGeneration(raw json.RawMessage) (int64, *requestError) {
	val, ok := parseNonNegativeInt(string(bytes.TrimSpace(raw)))
	if !ok {
		return 0, reject(http.StatusBadRequest, "invalid_request", "INVALID_GENERATION", "generation must be a non-negative integer.")
	}
	return val, nil
}

func parseJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseQuery(raw json.RawMessage) (string, *requestError) {
	q, ok := parseJSONString(raw)
	if !ok {
		return "", reject(http.StatusBadRequest, "invalid_request", "INVALID_QUERY", "query must be a string.")
	}
	if strings.TrimSpace(q) == "" || len(q) > MaxQueryBytes {
		return "", reject(http.StatusBadRequest, "invalid_request", "INVALID_QUERY", "query must be non-empty and at most 1024 UTF-8 bytes.")
	}
	return q, nil
}

func parseReadHandle(raw json.RawMessage) (string, string, *requestError) {
	h, ok := parseJSONString(raw)
	if !ok {
		return "", "", reject(http.StatusBadRequest, "invalid_request", "INVALID_HANDLE", "handle must be a string.")
	}
	stable, err := StableHandleFor(h)
	if err != nil {
		return "", "", reject(http.StatusBadRequest, "invalid_request", "INVALID_HANDLE", "handle must match n_<32hex>_<32hex> or s_<32hex>.")
	}
	return h, stable, nil
}
