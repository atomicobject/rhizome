package hostweb

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) registeredMethods(path string) []string {
	if _, ok := s.assets[path]; ok {
		return []string{http.MethodGet}
	}
	if op, ok := operationsByPath[path]; ok {
		return []string{op.Method}
	}
	switch path {
	case "/assistant/tools":
		return []string{http.MethodGet}
	case "/assistant/call":
		return []string{http.MethodPost}
	case "/webhook":
		if s.webhook != nil {
			return []string{http.MethodPost}
		}
	}
	return nil
}

func extractRawPath(r *http.Request) (string, *requestError) {
	if r.RequestURI != "" {
		if strings.ContainsRune(r.RequestURI, '?') {
			return "", reject(http.StatusBadRequest, "invalid_request", "QUERY_NOT_ALLOWED", "Query parameters and credential URLs are not permitted.")
		}
		if !strings.HasPrefix(r.RequestURI, "/") {
			return "", reject(http.StatusNotFound, "not_found", "NOT_FOUND", "Operation not registered.")
		}
		path, _, _ := strings.Cut(r.RequestURI, "#")
		return path, nil
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return "", reject(http.StatusBadRequest, "invalid_request", "QUERY_NOT_ALLOWED", "Query parameters and credential URLs are not permitted.")
	}
	return r.URL.EscapedPath(), nil
}

func containsMethod(allowed []string, method string) bool {
	for _, m := range allowed {
		if m == method {
			return true
		}
	}
	return false
}

func (s *Server) checkPeerAndHost(r *http.Request) *requestError {
	peerIP, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peerIP != "127.0.0.1" {
		return reject(http.StatusForbidden, "forbidden_peer", "FORBIDDEN_PEER", "Only loopback connections are allowed.")
	}
	if len(r.Header.Values("Host")) > 0 || strings.ToLower(strings.TrimSpace(r.Host)) != s.expectedHost {
		return reject(http.StatusForbidden, "forbidden_host", "FORBIDDEN_HOST", "Request Host header is not allowed.")
	}
	return nil
}

func checkForgedHeaders(h http.Header) *requestError {
	for name := range h {
		lower := strings.ToLower(name)
		for _, prefix := range forgedHeaderPrefixes {
			if strings.HasPrefix(lower, prefix) {
				return reject(http.StatusForbidden, "forbidden_override", "FORBIDDEN_OVERRIDE", "Capability or scope override headers are forbidden.")
			}
		}
	}
	return nil
}

func (s *Server) checkOrigin(r *http.Request, isAPI, isPost, allowWebhook bool) *requestError {
	origins := r.Header.Values("Origin")
	if len(origins) > 1 {
		return reject(http.StatusForbidden, "forbidden_origin", "FORBIDDEN_ORIGIN", "Multiple Origin headers are not allowed.")
	}
	if len(origins) == 1 && strings.TrimSpace(origins[0]) != s.expectedOrigin {
		return reject(http.StatusForbidden, "forbidden_origin", "FORBIDDEN_ORIGIN", "Cross-origin requests are not allowed.")
	}
	if allowWebhook {
		return nil
	}
	fetchSites := r.Header.Values("Sec-Fetch-Site")
	if len(fetchSites) > 1 {
		return reject(http.StatusForbidden, "forbidden_origin", "FORBIDDEN_ORIGIN", "Invalid Sec-Fetch-Site header.")
	}
	if len(fetchSites) == 1 {
		site := strings.ToLower(strings.TrimSpace(fetchSites[0]))
		if isPost {
			if site != "same-origin" {
				return reject(http.StatusForbidden, "forbidden_origin", "FORBIDDEN_ORIGIN", "Cross-site POST requests are not allowed.")
			}
		} else if isAPI && site != "same-origin" && site != "none" {
			return reject(http.StatusForbidden, "forbidden_origin", "FORBIDDEN_ORIGIN", "Cross-site API requests are not allowed.")
		}
	}
	return nil
}

func (s *Server) authenticateCookie(r *http.Request) (string, string, *requestError) {
	var token string
	seen := false
	for _, rawHeader := range r.Header.Values("Cookie") {
		for _, part := range strings.Split(rawHeader, ";") {
			crumb := strings.TrimSpace(part)
			if crumb == "" {
				continue
			}
			name, value, ok := strings.Cut(crumb, "=")
			if !ok {
				return "", "", reject(http.StatusUnauthorized, "unauthenticated", "UNAUTHENTICATED", "Malformed session cookie.")
			}
			name = strings.TrimSpace(name)
			value = strings.TrimSpace(value)
			if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
				value = value[1 : len(value)-1]
			}
			if name == SessionCookieName {
				if seen {
					return "", "", reject(http.StatusUnauthorized, "unauthenticated", "UNAUTHENTICATED", "Duplicate session cookie.")
				}
				seen = true
				token = value
			}
		}
	}
	if !seen {
		return "", "", reject(http.StatusUnauthorized, "unauthenticated", "UNAUTHENTICATED", "Valid rzm_session cookie required.")
	}
	subject, ok := s.sessions.resolve(token)
	if !ok {
		return "", "", reject(http.StatusUnauthorized, "unauthenticated", "UNAUTHENTICATED", "Valid rzm_session cookie required.")
	}
	return token, subject, nil
}

func readBoundedBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, *requestError) {
	if len(r.TransferEncoding) > 0 || r.Header.Get("Transfer-Encoding") != "" {
		return nil, reject(http.StatusBadRequest, "invalid_request", "UNSUPPORTED_TRANSFER_ENCODING", "Chunked transfer encoding is not supported.")
	}
	clVals := r.Header.Values("Content-Length")
	if len(clVals) != 1 {
		return nil, reject(http.StatusLengthRequired, "invalid_request", "LENGTH_REQUIRED", "Content-Length header is required.")
	}
	length, err := strconv.ParseInt(strings.TrimSpace(clVals[0]), 10, 64)
	if err != nil {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_CONTENT_LENGTH", "Invalid Content-Length header.")
	}
	if length < 0 {
		return nil, reject(http.StatusBadRequest, "invalid_request", "INVALID_CONTENT_LENGTH", "Negative Content-Length is not allowed.")
	}
	if length > maxBytes {
		return nil, reject(http.StatusRequestEntityTooLarge, "payload_too_large", "PAYLOAD_TOO_LARGE",
			fmt.Sprintf("Request body exceeds %d bytes.", maxBytes))
	}
	if length == 0 {
		return []byte{}, nil
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, length)
	if _, err := io.ReadFull(r.Body, buf); err != nil {
		return nil, reject(http.StatusBadRequest, "invalid_request", "TRUNCATED_BODY", "Incomplete request body.")
	}
	return buf, nil
}

func readJSONObject(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, *requestError) {
	ctVals := r.Header.Values("Content-Type")
	if len(ctVals) != 1 {
		return nil, reject(http.StatusUnsupportedMediaType, "invalid_request", "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json.")
	}
	mediaType, _, _ := strings.Cut(ctVals[0], ";")
	if strings.ToLower(strings.TrimSpace(mediaType)) != "application/json" {
		return nil, reject(http.StatusUnsupportedMediaType, "invalid_request", "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json.")
	}
	raw, reqErr := readBoundedBody(w, r, MaxRequestBodyBytes)
	if reqErr != nil {
		return nil, reqErr
	}
	return parseJSONObject(raw)
}
