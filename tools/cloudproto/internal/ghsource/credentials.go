package ghsource

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type UserLink struct {
	Subject      string
	GitHubUserID int64
	UserToken    string
	ExpiresAt    time.Time
	Revoked      bool
}

func (u UserLink) Validate() error {
	if strings.TrimSpace(u.Subject) == "" {
		return errors.New("subject must be non-empty")
	}
	if u.GitHubUserID <= 0 {
		return errors.New("github user id must be positive")
	}
	if strings.TrimSpace(u.UserToken) == "" {
		return errors.New("user token must be non-empty")
	}
	if hasControlChars(u.UserToken) {
		return errors.New("user token contains forbidden control characters")
	}
	return nil
}

func (u UserLink) Fingerprint() [32]byte {
	h := sha256.New()
	h.Write([]byte("rhizome-ghsource-link-v1\x00"))
	writeLenPrefixed(h, u.Subject)
	var idBuf [8]byte
	binary.BigEndian.PutUint64(idBuf[:], uint64(u.GitHubUserID))
	h.Write(idBuf[:])
	writeLenPrefixed(h, u.UserToken)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func (u UserLink) ToHostedLink() hosted.Link {
	return hosted.Link{
		UserID:      u.GitHubUserID,
		Fingerprint: u.Fingerprint(),
		Expires:     normalizeTime(u.ExpiresAt),
	}
}

func (u UserLink) String() string {
	return fmt.Sprintf("UserLink(subject=%q, github_user_id=%d, revoked=%t)", u.Subject, u.GitHubUserID, u.Revoked)
}

func (u UserLink) GoString() string {
	return u.String()
}

type UserLinkFunc func(subject string) (UserLink, bool, error)

func StaticUserLinks(links map[string]UserLink) UserLinkFunc {
	copied := make(map[string]UserLink, len(links))
	for k, v := range links {
		copied[k] = v
	}
	return func(subject string) (UserLink, bool, error) {
		link, ok := copied[subject]
		return link, ok, nil
	}
}

type AppCredentials struct {
	appID  int64
	jwtTTL time.Duration
	key    *rsa.PrivateKey
}

func NewAppCredentials(appID int64, privateKeyPEM []byte, jwtTTL time.Duration) (*AppCredentials, error) {
	if len(privateKeyPEM) == 0 {
		return nil, errors.New("private key PEM must be non-empty")
	}
	block, _ := pem.Decode(privateKeyPEM)
	if block == nil {
		return nil, errors.New("invalid github app private key PEM")
	}
	var rsaKey *rsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		var ok bool
		rsaKey, ok = k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github app private key must be an RSA key")
		}
	} else if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		rsaKey = k
	} else {
		return nil, errors.New("invalid github app private key PEM")
	}
	return NewAppCredentialsFromKey(appID, rsaKey, jwtTTL)
}

func NewAppCredentialsFromKey(appID int64, key *rsa.PrivateKey, jwtTTL time.Duration) (*AppCredentials, error) {
	if appID <= 0 {
		return nil, errors.New("app id must be positive")
	}
	if key == nil {
		return nil, errors.New("rsa private key must be non-nil")
	}
	if err := key.Validate(); err != nil {
		return nil, errors.New("invalid rsa private key")
	}
	if jwtTTL == 0 {
		jwtTTL = DefaultAppJWTTTL
	}
	if jwtTTL < MinAppJWTTTL || jwtTTL > MaxAppJWTTTL {
		return nil, errors.New("jwt ttl must be between 60s and 600s")
	}
	return &AppCredentials{
		appID:  appID,
		jwtTTL: jwtTTL,
		key:    key,
	}, nil
}

func (a *AppCredentials) AppID() int64          { return a.appID }
func (a *AppCredentials) JWTTTL() time.Duration { return a.jwtTTL }

func (a *AppCredentials) IssueJWT(now time.Time) (string, error) {
	nowSec := now.Unix()
	header, err := json.Marshal(struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}{Alg: "RS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		Exp int64  `json:"exp"`
		Iat int64  `json:"iat"`
		Iss string `json:"iss"`
	}{
		Exp: nowSec + int64(a.jwtTTL/time.Second),
		Iat: nowSec - 60,
		Iss: strconv.FormatInt(a.appID, 10),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(header) + "." + enc.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign github app jwt: %w", err)
	}
	return signingInput + "." + enc.EncodeToString(sig), nil
}

func (a *AppCredentials) String() string {
	if a == nil {
		return "AppCredentials(<nil>)"
	}
	return fmt.Sprintf("AppCredentials(app_id=%d, jwt_ttl=%s)", a.appID, a.jwtTTL)
}

func (a *AppCredentials) GoString() string { return a.String() }
