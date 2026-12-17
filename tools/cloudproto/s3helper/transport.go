package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type hostPolicyError struct {
	msg string
}

func (e *hostPolicyError) Error() string {
	return "host policy violation: " + e.msg
}

type lockedHTTPClient struct {
	client    *http.Client
	transport *http.Transport
	puts      atomic.Int64
	gets      atomic.Int64
}

func newLockedHTTPClient(ep loopbackEndpoint, bucket bucketName, caPEM []byte) (*lockedHTTPClient, error) {
	if len(caPEM) == 0 || len(caPEM) > maxCABytes {
		return nil, errors.New("CA bundle size is invalid")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("CA bundle contains no valid PEM certificates")
	}

	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if (network != "tcp" && network != "tcp4") || addr != ep.hostPort {
				return nil, &hostPolicyError{msg: "dial target does not match pinned loopback endpoint"}
			}
			return dialer.DialContext(ctx, "tcp4", ep.hostPort)
		},
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	l := &lockedHTTPClient{
		transport: tr,
	}
	rt := &policyCountingTransport{
		base:         tr,
		expectedHost: ep.hostPort,
		bucketPrefix: "/" + string(bucket),
		puts:         &l.puts,
		gets:         &l.gets,
	}
	l.client = &http.Client{
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return &hostPolicyError{msg: "HTTP redirects are disabled"}
		},
	}
	return l, nil
}

func (l *lockedHTTPClient) counts() (puts, gets int64) {
	return l.puts.Load(), l.gets.Load()
}

func (l *lockedHTTPClient) close() {
	l.transport.CloseIdleConnections()
}

type policyCountingTransport struct {
	base         http.RoundTripper
	expectedHost string
	bucketPrefix string
	puts         *atomic.Int64
	gets         *atomic.Int64
}

func (rt *policyCountingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := rt.checkRequest(req); err != nil {
		return nil, err
	}
	if rt.isObjectPath(req.URL.Path) {
		switch req.Method {
		case http.MethodPut:
			rt.puts.Add(1)
		case http.MethodGet:
			rt.gets.Add(1)
		}
	}
	return rt.base.RoundTrip(req)
}

func (rt *policyCountingTransport) checkRequest(req *http.Request) error {
	if req == nil || req.URL == nil {
		return &hostPolicyError{msg: "request URL is missing"}
	}
	if req.URL.Scheme != "https" {
		return &hostPolicyError{msg: "request scheme must be https"}
	}
	if req.URL.User != nil {
		return &hostPolicyError{msg: "request URL userinfo is not allowed"}
	}
	if req.URL.Host != rt.expectedHost {
		return &hostPolicyError{msg: "request host does not match pinned loopback endpoint"}
	}
	if req.Host != "" && req.Host != rt.expectedHost {
		return &hostPolicyError{msg: "request Host header does not match pinned loopback endpoint"}
	}
	path := req.URL.Path
	if path != rt.bucketPrefix && !strings.HasPrefix(path, rt.bucketPrefix+"/") {
		return &hostPolicyError{msg: "request path must use path-style addressing for the configured bucket"}
	}
	return nil
}

func (rt *policyCountingTransport) isObjectPath(path string) bool {
	return strings.HasPrefix(path, rt.bucketPrefix+"/") && len(path) > len(rt.bucketPrefix)+1
}

func isTLSError(err error) bool {
	var unknownAuth x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var sysRoots x509.SystemRootsError
	var recordErr tls.RecordHeaderError
	var verifyErr *tls.CertificateVerificationError
	return errors.As(err, &unknownAuth) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &sysRoots) ||
		errors.As(err, &recordErr) ||
		errors.As(err, &verifyErr)
}
