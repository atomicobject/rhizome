package modelbroker

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
)

const (
	model        = "gpt-6.2-sol"
	effort       = "medium"
	maxOutput    = 4096
	maxAnswer    = 32 << 10
	maxEnvelope  = 512 << 10
	lifetime     = 30
	guestDomain  = "rhizome-model-turn-v1\x00"
	issuerDomain = "rhizome-model-issuer-v1\x00"
)

var (
	denied       = errors.New("model call unavailable")
	aliasPattern = regexp.MustCompile(`^arn:aws:lambda:([a-z0-9-]+):([0-9]{12}):function:([A-Za-z0-9_-]{1,64}):live$`)
)

type grant struct {
	Audience        string
	Issued, Expires int64
	Nonce           []byte
	Turn            modelcall.Turn
}

type envelope struct {
	Grant         grant
	Issuer, Guest []byte
}

func (g grant) valid(now time.Time, audience string) bool {
	t := g.Turn
	for _, s := range []string{t.Subject, t.Session, t.Vault, t.Revision, t.Lease} {
		if len(s) > 512 || strings.TrimSpace(s) == "" || !utf8.ValidString(s) {
			return false
		}
	}
	return g.Audience == audience && len(g.Nonce) == 32 &&
		g.Issued > 0 && g.Issued <= now.Unix() && now.Unix() < g.Expires && g.Expires-g.Issued <= lifetime &&
		t.RepoID > 0 && t.Generation > 0 && t.Epoch >= 0 && validKey(t.GuestKey) &&
		len(t.Question) <= 8192 && strings.TrimSpace(t.Question) != "" && utf8.ValidString(t.Question) &&
		len(t.Context) <= 64<<10 && strings.TrimSpace(t.Context) != "" && utf8.ValidString(t.Context)
}

func validKey(k ed25519.PublicKey) bool {
	return len(k) == ed25519.PublicKeySize && !bytes.Equal(k[1:], make([]byte, 31))
}

// Both signatures cover the exact provider body, including instructions and limits.
func (g grant) digest(body []byte) [32]byte {
	b, _ := json.Marshal(struct {
		Operation string
		Grant     grant
		Payload   [32]byte
	}{"answer-v1", g, sha256.Sum256(body)})
	return sha256.Sum256(b)
}

func (e envelope) verify(issuer ed25519.PublicKey, digest [32]byte) bool {
	return !bytes.Equal(issuer, e.Grant.Turn.GuestKey) &&
		ed25519.Verify(issuer, append([]byte(issuerDomain), digest[:]...), e.Issuer) &&
		ed25519.Verify(e.Grant.Turn.GuestKey, append([]byte(guestDomain), digest[:]...), e.Guest)
}

func canonical(raw []byte, target any) bool {
	if json.Unmarshal(raw, target) != nil {
		return false
	}
	b, err := json.Marshal(target)
	return err == nil && bytes.Equal(raw, b)
}
