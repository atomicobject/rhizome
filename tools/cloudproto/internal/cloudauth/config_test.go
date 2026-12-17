package cloudauth_test

import (
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth/authtest"
)

func TestUnsafeConfig(t *testing.T) {
	cfg := authtest.Config(t)
	for _, origin := range []string{"http://localhost", "https://example.org/path", "https://user@host", "https://host?", "https://host#"} {
		cfg.Origin = origin
		if other, err := cloudauth.New(cfg); err == nil {
			other.Close()
			t.Fatal("unsafe origin accepted")
		}
	}
	cfg.Origin = "https://127.0.0.1"
	cfg.Key = [32]byte{}
	if _, err := cloudauth.New(cfg); err == nil || strings.Contains(err.Error(), cfg.GoogleClientSecret) {
		t.Fatal("unsafe key or secret in error")
	}
}
