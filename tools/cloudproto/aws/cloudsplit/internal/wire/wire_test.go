package wire

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOuterPermitSignVerifyAndTamperRejection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p := OuterPermit{
		PermitID:     "permit-abc123",
		Vault:        "vault-1",
		Revision:     "rev-1",
		Lease:        "lease-1",
		Generation:   1,
		E2ESessionID: "e2e-session-1",
		Op:           OuterOpRequest,
		Seq:          1,
		IssuedAtMS:   now.UnixMilli(),
		ExpiresAtMS:  now.Add(30 * time.Second).UnixMilli(),
	}
	signed, err := SignOuterPermit(priv, p)
	if err != nil {
		t.Fatalf("SignOuterPermit: %v", err)
	}
	if err := VerifyOuterPermit(pub, signed, now); err != nil {
		t.Fatalf("VerifyOuterPermit valid: %v", err)
	}
	if err := VerifyOuterPermit(pub, signed, now.Add(31*time.Second)); err != ErrExpired {
		t.Fatalf("expired permit: got %v, want ErrExpired", err)
	}
	tampered := signed
	tampered.Vault = "vault-2"
	if err := VerifyOuterPermit(pub, tampered, now); err != ErrDenied {
		t.Fatalf("tampered vault: got %v, want ErrDenied", err)
	}
}

func TestEdgeGuardCloudFrontOriginValidation(t *testing.T) {
	edge, err := NewEdgeGuard("https://d123456.cloudfront.net", "secret-cf-header-value")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://d123456.cloudfront.net/api/me", nil)
	req.Host = "d123456.cloudfront.net"
	if edge.ValidateRequest(req) {
		t.Fatal("accepted request missing X-Forwarded-Proto and origin header")
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	if edge.ValidateRequest(req) {
		t.Fatal("accepted request missing origin verify secret")
	}
	req.Header.Set(HeaderOriginVerify, "wrong-secret")
	if edge.ValidateRequest(req) {
		t.Fatal("accepted request with wrong origin verify secret")
	}
	req.Header.Set(HeaderOriginVerify, "secret-cf-header-value")
	if !edge.ValidateRequest(req) {
		t.Fatal("rejected valid CloudFront VPC Origin request")
	}
	// Internal HTTP ALB overwrites X-Forwarded-Proto with http while CloudFront preserves CloudFront-Forwarded-Proto: https.
	req.Header.Set("X-Forwarded-Proto", "http")
	if edge.ValidateRequest(req) {
		t.Fatal("accepted http without CloudFront-Forwarded-Proto: https")
	}
	req.Header.Set("CloudFront-Forwarded-Proto", "https")
	if !edge.ValidateRequest(req) {
		t.Fatal("rejected CloudFront VPC Origin request carrying CloudFront-Forwarded-Proto: https")
	}
	req.Host = "evil.example"
	if edge.ValidateRequest(req) {
		t.Fatal("accepted mismatched Host header")
	}
}
