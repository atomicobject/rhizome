package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var name = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || (r.URL.Path != "/search" && r.URL.Path != "/read") {
		w.WriteHeader(404)
		return
	}
	op := r.URL.Path[1:]
	var req request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !name.MatchString(req.Vault) ||
		(op == "search" && (strings.TrimSpace(req.Query) == "" || len(req.Query) > 256 || req.ID != "" || req.Revision != "")) ||
		(op == "read" && (!name.MatchString(req.ID) || !name.MatchString(req.Revision) || req.Query != "")) {
		w.WriteHeader(400)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(r.Header.Values("Authorization")) != 1 || len(token) != 64 {
		w.WriteHeader(403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out, err := s.serve(ctx, token, op, req)
	switch {
	case errors.Is(err, errForbidden):
		w.WriteHeader(403)
	case errors.Is(err, errStale):
		w.WriteHeader(409)
	case err != nil:
		w.WriteHeader(503)
	default:
		data, err := json.Marshal(out)
		if err != nil || len(data) > maxResponse {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}
}

const maxResponse = 1 << 20

type loopback struct {
	client *http.Client
	server *http.Server
	url    string
}

func listen(s *service) (*loopback, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: s, ReadTimeout: 5 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 4096}
	go server.Serve(l)
	return &loopback{
		client: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{MaxConnsPerHost: 4, MaxIdleConnsPerHost: 4},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		server: server, url: "http://" + l.Addr().String(),
	}, nil
}
func (l *loopback) close() error {
	l.client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return l.server.Shutdown(ctx)
}
func (l *loopback) call(ctx context.Context, token, op string, r request) (response, int, error) {
	var result response
	data, err := json.Marshal(r)
	if err != nil {
		return result, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url+"/"+op, bytes.NewReader(data))
	if err != nil {
		return result, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return result, 0, errors.New("loopback request failed")
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(b) > maxResponse {
		return result, 0, errors.New("invalid HTTP response")
	}
	if resp.StatusCode == 200 {
		if json.Unmarshal(b, &result) != nil {
			return result, 0, errors.New("invalid response JSON")
		}
	} else if len(b) > 0 {
		return result, 0, errors.New("error response contained data")
	}
	return result, resp.StatusCode, nil
}
