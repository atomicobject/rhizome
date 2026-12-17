package ingress

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	DefaultMaxBodyBytes = 1024 * 1024
	DefaultMaxJSONDepth = 32
	DefaultWebhookPath  = "/webhook"
	maxHeaderValueBytes = 4096
)

type secretKey []byte

func (secretKey) String() string   { return "[REDACTED]" }
func (secretKey) GoString() string { return "[REDACTED]" }

type Config struct {
	Binding      hosted.Binding
	Secret       []byte
	Enqueue      func(context.Context, hosted.Delivery) error
	MaxBodyBytes int
	MaxJSONDepth int
	Path         string
}

type Handler struct {
	binding      hosted.Binding
	secret       secretKey
	enqueue      func(context.Context, hosted.Delivery) error
	maxBodyBytes int
	maxJSONDepth int
	path         string
}

func New(
	binding hosted.Binding,
	secret []byte,
	enqueue func(context.Context, hosted.Delivery) error,
) (http.Handler, error) {
	return NewWithConfig(Config{
		Binding: binding,
		Secret:  secret,
		Enqueue: enqueue,
	})
}

func NewWithConfig(cfg Config) (*Handler, error) {
	if err := ValidateBinding(cfg.Binding); err != nil {
		return nil, err
	}
	if len(cfg.Secret) == 0 {
		return nil, errors.New("secret must be non-empty bytes")
	}
	if cfg.Enqueue == nil {
		return nil, errors.New("enqueue callback is required")
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody == 0 {
		maxBody = DefaultMaxBodyBytes
	}
	if maxBody < 1 || maxBody > DefaultMaxBodyBytes {
		return nil, errors.New("max_body_bytes out of permitted range")
	}
	maxDepth := cfg.MaxJSONDepth
	if maxDepth == 0 {
		maxDepth = DefaultMaxJSONDepth
	}
	if maxDepth < 1 {
		return nil, errors.New("max_json_depth must be positive")
	}
	path := cfg.Path
	if path == "" {
		path = DefaultWebhookPath
	}
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("webhook path must start with '/'")
	}
	secretCopy := make(secretKey, len(cfg.Secret))
	copy(secretCopy, cfg.Secret)
	return &Handler{
		binding:      cfg.Binding,
		secret:       secretCopy,
		enqueue:      cfg.Enqueue,
		maxBodyBytes: maxBody,
		maxJSONDepth: maxDepth,
		path:         path,
	}, nil
}

func (h *Handler) Binding() hosted.Binding { return h.binding }
func (h *Handler) MaxBodyBytes() int       { return h.maxBodyBytes }
func (h *Handler) Path() string            { return h.path }

func (h *Handler) String() string {
	return fmt.Sprintf(
		"ingress.Handler{installation:%d, owner:%d, repo:%d, branch:%q, maxBodyBytes:%d}",
		h.binding.InstallationID,
		h.binding.OwnerID,
		h.binding.RepoID,
		h.binding.Branch,
		h.maxBodyBytes,
	)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeStatus(w, http.StatusMethodNotAllowed)
		return
	}
	if r.URL == nil || r.URL.Path != h.path {
		writeStatus(w, http.StatusNotFound)
		return
	}
	if r.ContentLength > int64(h.maxBodyBytes) {
		writeStatus(w, http.StatusRequestEntityTooLarge)
		return
	}
	if r.Body == nil {
		writeStatus(w, http.StatusBadRequest)
		return
	}
	limited := http.MaxBytesReader(w, r.Body, int64(h.maxBodyBytes))
	rawBody, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeStatus(w, http.StatusRequestEntityTooLarge)
			return
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			writeStatus(w, http.StatusRequestTimeout)
			return
		}
		writeStatus(w, http.StatusBadRequest)
		return
	}
	status := h.Handle(r.Context(), r.Header, rawBody)
	writeStatus(w, status)
}

func (h *Handler) Handle(ctx context.Context, headers map[string][]string, rawBody []byte) int {
	if len(rawBody) == 0 {
		return http.StatusBadRequest
	}
	if len(rawBody) > h.maxBodyBytes {
		return http.StatusRequestEntityTooLarge
	}

	normHeaders, ok := normalizeCriticalHeaders(headers)
	if !ok {
		return http.StatusBadRequest
	}

	if !h.verifySignature(normHeaders["x-hub-signature-256"], rawBody) {
		return http.StatusUnauthorized
	}

	if ct, present := normHeaders["content-type"]; present {
		mediaType, rest, _ := strings.Cut(ct, ";")
		if strings.ToLower(strings.TrimSpace(mediaType)) != "application/json" {
			return http.StatusUnsupportedMediaType
		}
		if strings.Contains(rest, ",") {
			return http.StatusBadRequest
		}
	}

	event := normHeaders["x-github-event"]
	deliveryID := normHeaders["x-github-delivery"]
	if !validEventName(event) || !validDeliveryID(deliveryID) {
		return http.StatusBadRequest
	}

	payload, err := parseStrictJSONObject(rawBody, h.maxJSONDepth)
	if err != nil {
		return http.StatusBadRequest
	}

	res := classifyEvent(h.binding, deliveryID, event, payload)
	switch res.outcome {
	case outcomeBadRequest:
		return http.StatusBadRequest
	case outcomePing:
		return http.StatusOK
	case outcomeIgnore:
		return http.StatusNoContent
	case outcomeDeliver:
		if err := h.enqueue(ctx, res.delivery); err != nil {
			return http.StatusServiceUnavailable
		}
		return http.StatusAccepted
	default:
		return http.StatusBadRequest
	}
}

// Authentic verifies deliveries even before a vault has an active subscription.
func Authentic(secret []byte, headers http.Header, rawBody []byte) bool {
	fields, ok := normalizeCriticalHeaders(headers)
	return ok && len(secret) > 0 && (&Handler{secret: secret}).verifySignature(fields["x-hub-signature-256"], rawBody)
}

func (h *Handler) verifySignature(signature string, rawBody []byte) bool {
	if !strings.HasPrefix(signature, "sha256=") || !isHexLen(signature[len("sha256="):], 64) {
		return false
	}
	mac := hmac.New(sha256.New, []byte(h.secret))
	mac.Write(rawBody)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

func isCriticalHeader(key string) bool {
	switch key {
	case "x-hub-signature-256", "x-github-event", "x-github-delivery", "content-type":
		return true
	default:
		return false
	}
}

func normalizeCriticalHeaders(headers map[string][]string) (map[string]string, bool) {
	normalized := make(map[string]string, 4)
	for rawKey, values := range headers {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if !isCriticalHeader(key) {
			continue
		}
		if len(values) != 1 {
			return nil, false
		}
		if _, seen := normalized[key]; seen {
			return nil, false
		}
		val := values[0]
		if len(val) > maxHeaderValueBytes || strings.ContainsAny(val, "\r\n\x00") {
			return nil, false
		}
		normalized[key] = strings.TrimSpace(val)
	}
	return normalized, true
}

func validEventName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func validDeliveryID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == ':' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return false
		}
	}
	return true
}

func writeStatus(w http.ResponseWriter, code int) {
	w.Header().Set("Cache-Control", "no-store")
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	body := fmt.Sprintf("{\"status\":%d}", code)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}
