package ingress

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type LambdaResponse struct {
	StatusCode      int               `json:"statusCode"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body"`
	IsBase64Encoded bool              `json:"isBase64Encoded"`
}

func LambdaStatusResponse(status int) LambdaResponse {
	if status == http.StatusNoContent {
		return LambdaResponse{
			StatusCode: status,
			Headers: map[string]string{
				"cache-control": "no-store",
			},
		}
	}
	return LambdaResponse{
		StatusCode: status,
		Headers: map[string]string{
			"content-type":  "application/json",
			"cache-control": "no-store",
		},
		Body: fmt.Sprintf("{\"status\":%d}", status),
	}
}

type LambdaAdapter struct {
	handler      *Handler
	expectedPath string
}

func NewLambdaAdapter(handler *Handler, expectedPath string) (*LambdaAdapter, error) {
	if handler == nil {
		return nil, errors.New("webhook handler is required")
	}
	if expectedPath == "" {
		expectedPath = handler.Path()
	}
	if !strings.HasPrefix(expectedPath, "/") {
		return nil, errors.New("expected path must start with '/'")
	}
	return &LambdaAdapter{
		handler:      handler,
		expectedPath: expectedPath,
	}, nil
}

func (a *LambdaAdapter) HandleEvent(ctx context.Context, rawEvent []byte) LambdaResponse {
	event, err := parseStrictJSONObject(rawEvent, DefaultMaxJSONDepth)
	if err != nil {
		return LambdaStatusResponse(http.StatusBadRequest)
	}
	method, path, ok := extractLambdaMethodAndPath(event)
	if !ok {
		return LambdaStatusResponse(http.StatusBadRequest)
	}
	if !strings.EqualFold(method, http.MethodPost) {
		return LambdaStatusResponse(http.StatusMethodNotAllowed)
	}
	if path != a.expectedPath {
		return LambdaStatusResponse(http.StatusNotFound)
	}

	headers, ok := extractLambdaHeaders(event)
	if !ok {
		return LambdaStatusResponse(http.StatusBadRequest)
	}

	rawBodyVal, hasBody := event["body"]
	if !hasBody || rawBodyVal == nil {
		return LambdaStatusResponse(http.StatusBadRequest)
	}
	rawBody, ok := rawBodyVal.(string)
	if !ok {
		return LambdaStatusResponse(http.StatusBadRequest)
	}
	isB64, ok := extractOptionalBool(event, "isBase64Encoded")
	if !ok {
		return LambdaStatusResponse(http.StatusBadRequest)
	}

	maxBytes := a.handler.MaxBodyBytes()
	var bodyBytes []byte
	if isB64 {
		// Bound base64 string size before allocating the decoded buffer.
		maxB64Len := ((maxBytes+2)/3)*4 + 64
		if len(rawBody) > maxB64Len {
			return LambdaStatusResponse(http.StatusRequestEntityTooLarge)
		}
		if strings.ContainsAny(rawBody, "\r\n") {
			return LambdaStatusResponse(http.StatusBadRequest)
		}
		decoded, err := base64.StdEncoding.DecodeString(rawBody)
		if err != nil {
			return LambdaStatusResponse(http.StatusBadRequest)
		}
		if len(decoded) > maxBytes {
			return LambdaStatusResponse(http.StatusRequestEntityTooLarge)
		}
		bodyBytes = decoded
	} else {
		if len(rawBody) > maxBytes {
			return LambdaStatusResponse(http.StatusRequestEntityTooLarge)
		}
		bodyBytes = []byte(rawBody)
	}

	return LambdaStatusResponse(a.handler.Handle(ctx, headers, bodyBytes))
}

func extractLambdaMethodAndPath(event map[string]any) (string, string, bool) {
	if reqCtx := asMap(event["requestContext"]); reqCtx != nil {
		if httpCtx := asMap(reqCtx["http"]); httpCtx != nil {
			method, okMethod := httpCtx["method"].(string)
			path, okPath := event["rawPath"].(string)
			if !okPath || path == "" {
				path, okPath = httpCtx["path"].(string)
			}
			if !okMethod || !okPath {
				return "", "", false
			}
			return method, path, true
		}
	}
	method, okMethod := event["httpMethod"].(string)
	path, okPath := event["path"].(string)
	if !okMethod || !okPath {
		return "", "", false
	}
	return method, path, true
}

func extractLambdaHeaders(event map[string]any) (map[string][]string, bool) {
	if rawMulti, hasMulti := event["multiValueHeaders"]; hasMulti && rawMulti != nil {
		multi, ok := rawMulti.(map[string]any)
		if !ok {
			return nil, false
		}
		out := make(map[string][]string, len(multi))
		for k, rawList := range multi {
			list, ok := rawList.([]any)
			if !ok {
				return nil, false
			}
			low := strings.ToLower(strings.TrimSpace(k))
			if isCriticalHeader(low) && len(list) != 1 {
				return nil, false
			}
			vals := make([]string, 0, len(list))
			for _, item := range list {
				s, isStr := item.(string)
				if !isStr {
					if isCriticalHeader(low) {
						return nil, false
					}
					continue
				}
				vals = append(vals, s)
			}
			out[k] = vals
		}
		return out, true
	}

	rawSingle, hasSingle := event["headers"]
	if !hasSingle || rawSingle == nil {
		return nil, false
	}
	single, ok := rawSingle.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string][]string, len(single))
	for k, v := range single {
		low := strings.ToLower(strings.TrimSpace(k))
		s, isStr := v.(string)
		if !isStr {
			if isCriticalHeader(low) {
				return nil, false
			}
			continue
		}
		out[k] = []string{s}
	}
	return out, true
}
