package ghsource

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type apiResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (c *Client) apiJSON(
	ctx context.Context,
	method string,
	path string,
	token string,
	kind string,
	endpointLabel string,
	body []byte,
	expectedStatuses ...int,
) (apiResponse, any, error) {
	if ctx == nil {
		return apiResponse{}, nil, fmt.Errorf("%w: nil context", ErrUnavailable)
	}
	rawURL := c.apiBase + path
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return apiResponse{}, nil, fmt.Errorf("%w: invalid request url", ErrUnavailable)
	}
	if err := c.checkTransportURL(parsed); err != nil {
		return apiResponse{}, nil, err
	}

	c.recordAPICall(kind, endpointLabel)

	reqCtx, cancel := withBoundedTimeout(ctx, c.timeout)
	defer cancel()

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, bodyReader)
	if err != nil {
		return apiResponse{}, nil, fmt.Errorf("%w: build github request failed", ErrUnavailable)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", GitHubAPIVersion)
	req.Header.Set("User-Agent", "rhizome-cloudproto-github-sync/1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return apiResponse{}, nil, fmt.Errorf("%w: github http transport failed", ErrUnavailable)
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, c.maxResponseBytes+1)
	rawBody, err := io.ReadAll(limited)
	if err != nil {
		return apiResponse{}, nil, fmt.Errorf("%w: github response read failed", ErrUnavailable)
	}
	if int64(len(rawBody)) > c.maxResponseBytes {
		return apiResponse{}, nil, fmt.Errorf("%w: github response exceeded byte limit", ErrUnavailable)
	}

	c.recordRateLimitHeaders(resp.StatusCode, resp.Header)

	if isRateLimited(resp.StatusCode, resp.Header) {
		retryAfter, hasRetry := parseOptionalDurationSeconds(resp.Header.Get("Retry-After"))
		resetEpoch, hasReset := parseOptionalInt64(resp.Header.Get("X-RateLimit-Reset"))
		return apiResponse{}, nil, &RateLimitError{
			Status:        resp.StatusCode,
			RetryAfter:    retryAfter,
			HasRetryAfter: hasRetry,
			ResetEpoch:    resetEpoch,
			HasResetEpoch: hasReset,
			Message:       fmt.Sprintf("github api rate limit exceeded (%d)", resp.StatusCode),
		}
	}

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return apiResponse{}, nil, fmt.Errorf("%w: unexpected github api redirect (%d)", ErrUnavailable, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return apiResponse{}, nil, deny(fmt.Sprintf("github api denied request (%d)", resp.StatusCode), nil)
	}
	if resp.StatusCode == http.StatusNotFound {
		return apiResponse{}, nil, fmt.Errorf("%w: github resource not found (404)", ErrBinding)
	}
	if !statusExpected(resp.StatusCode, expectedStatuses) {
		return apiResponse{}, nil, fmt.Errorf("%w: unexpected github api status (%d)", ErrUnavailable, resp.StatusCode)
	}

	payload, err := decodeStrictJSON(rawBody, DefaultMaxJSONDepth)
	if err != nil {
		return apiResponse{}, nil, fmt.Errorf("%w: malformed github json response: %v", ErrUnavailable, err)
	}
	return apiResponse{
		Status: resp.StatusCode,
		Header: resp.Header.Clone(),
		Body:   rawBody,
	}, payload, nil
}

func (c *Client) checkTransportURL(u *url.URL) error {
	if u.User != nil {
		return fmt.Errorf("%w: refused request url with embedded credentials", ErrUnavailable)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: http request url missing hostname", ErrUnavailable)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && c.allowLoopbackHTTP && isLoopbackHost(host) {
		return nil
	}
	return fmt.Errorf("%w: refused non-HTTPS transport request", ErrUnavailable)
}

func (c *Client) parseSafeNextLink(linkHeader, expectedPath string) (string, error) {
	if strings.TrimSpace(linkHeader) == "" {
		return "", nil
	}
	expectedBasePath := strings.TrimRight(c.apiURL.Path, "/")
	expectedFullPath := expectedBasePath + expectedPath

	for _, part := range strings.Split(linkHeader, ",") {
		rawSections := strings.Split(part, ";")
		if len(rawSections) < 2 {
			continue
		}
		isNext := false
		for _, sec := range rawSections[1:] {
			if strings.TrimSpace(sec) == `rel="next"` {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}
		rawURL := strings.TrimSpace(rawSections[0])
		if len(rawURL) < 2 || rawURL[0] != '<' || rawURL[len(rawURL)-1] != '>' {
			return "", deny("malformed Link pagination header", nil)
		}
		inner := rawURL[1 : len(rawURL)-1]
		if hasControlChars(inner) {
			return "", deny("unsafe Link pagination redirect rejected", nil)
		}
		candidate, err := url.Parse(inner)
		if err != nil || candidate.User != nil || candidate.Fragment != "" {
			return "", deny("unsafe Link pagination redirect rejected", nil)
		}
		if candidate.Scheme != c.apiURL.Scheme ||
			!strings.EqualFold(candidate.Hostname(), c.apiURL.Hostname()) ||
			candidate.Port() != c.apiURL.Port() ||
			candidate.Path != expectedFullPath {
			return "", deny("unsafe Link pagination redirect rejected", nil)
		}
		if candidate.RawQuery != "" {
			return expectedPath + "?" + candidate.RawQuery, nil
		}
		return expectedPath, nil
	}
	return "", nil
}

func (c *Client) recordAPICall(kind, endpointLabel string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.callsTotal++
	c.callsByKind[kind]++
	c.callsByEndpoint[endpointLabel]++
}

func (c *Client) recordRateLimitHeaders(status int, h http.Header) {
	limit, hasLimit := parseOptionalInt(h.Get("X-RateLimit-Limit"))
	remaining, hasRemain := parseOptionalInt(h.Get("X-RateLimit-Remaining"))
	reset, hasReset := parseOptionalInt64(h.Get("X-RateLimit-Reset"))
	hit := status == http.StatusTooManyRequests || (status == http.StatusForbidden && hasRemain && remaining == 0)

	c.mu.Lock()
	defer c.mu.Unlock()
	if hasLimit {
		c.lastRLLimit = limit
		c.hasRLLimit = true
	}
	if hasRemain {
		c.lastRLRemain = remaining
		c.hasRLRemain = true
	}
	if hasReset {
		c.lastRLReset = reset
		c.hasRLReset = true
	}
	if hit {
		c.rateLimitHits++
	}
}

func isRateLimited(status int, h http.Header) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if status == http.StatusForbidden && strings.TrimSpace(h.Get("X-RateLimit-Remaining")) == "0" {
		return true
	}
	return false
}

func statusExpected(status int, expected []int) bool {
	for _, code := range expected {
		if status == code {
			return true
		}
	}
	return false
}

func parseOptionalInt(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseOptionalInt64(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseOptionalDurationSeconds(raw string) (time.Duration, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return time.Duration(v * float64(time.Second)), true
}

func withBoundedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func escapeBranchPath(branch string) string {
	parts := strings.Split(branch, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
