// Package attestation verifies AWS Nitro Enclaves COSE_Sign1 attestation documents
// and manages attested AWS KMS vault keys, scoped STS issuer sessions, and
// CloudFormation issuer roles for legacy (SPEC-0149) and pooled (SPEC-0150)
// cloudproto experiments.
package attestation

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
)

const (
	AWSNitroRootG1SHA256 = "641a0321a3e244efe456463195d606317ed7cdcc3c1756e09893f3c68f79bb5b"

	AWSNitroRootG1PEM = "" +
		"-----BEGIN CERTIFICATE-----\n" +
		"MIICETCCAZagAwIBAgIRAPkxdWgbkK/hHUbMtOTn+FYwCgYIKoZIzj0EAwMwSTEL\n" +
		"MAkGA1UEBhMCVVMxDzANBgNVBAoMBkFtYXpvbjEMMAoGA1UECwwDQVdTMRswGQYD\n" +
		"VQQDDBJhd3Mubml0cm8tZW5jbGF2ZXMwHhcNMTkxMDI4MTMyODA1WhcNNDkxMDI4\n" +
		"MTQyODA1WjBJMQswCQYDVQQGEwJVUzEPMA0GA1UECgwGQW1hem9uMQwwCgYDVQQL\n" +
		"DANBV1MxGzAZBgNVBAMMEmF3cy5uaXRyby1lbmNsYXZlczB2MBAGByqGSM49AgEG\n" +
		"BSuBBAAiA2IABPwCVOumCMHzaHDimtqQvkY4MpJzbolL//Zy2YlES1BR5TSksfbb\n" +
		"48C8WBoyt7F2Bw7eEtaaP+ohG2bnUs990d0JX28TcPQXCEPZ3BABIeTPYwEoCWZE\n" +
		"h8l5YoQwTcU/9KNCMEAwDwYDVR0TAQH/BAUwAwEB/zAdBgNVHQ4EFgQUkCW1DdkF\n" +
		"R+eWw5b6cp3PmanfS5YwDgYDVR0PAQH/BAQDAgGGMAoGCCqGSM49BAMDA2kAMGYC\n" +
		"MQCjfy+Rocm9Xue4YnwWmNJVA44fA0P5W2OpYow9OYCVRaEevL8uO1XYru5xtMPW\n" +
		"rfMCMQCi85sWBbJwKKXdS6BptQFuZbT73o/gBh1qUxl/nNr12UO8Yfwr6wPLb+6N\n" +
		"IwLz3/Y=\n" +
		"-----END CERTIFICATE-----\n"

	PooledPCRIndex     = 16
	VaultBindingDomain = "rhizome-cloudproto-pcr16-vault-binding-v2"
	ManagedByTagValue  = "rhizome-cloudproto-aws"

	DefaultPendingWindowDays int32 = 7
	MinPendingWindowDays     int32 = 7
	MaxPendingWindowDays     int32 = 30
	DefaultMaxAge                  = 300 * time.Second
	DefaultMaxFutureSkew           = 30 * time.Second

	MaxDocumentBytes         = 64 * 1024
	MaxPayloadBytes          = 16 * 1024
	MaxNonceBytes            = 512
	MaxUserDataBytes         = 1024
	MaxPublicKeyBytes        = 1024
	MaxCertDERBytes          = 4096
	MaxCABundleLen           = 8
	PCRSHA384Bytes           = 48
	SecretBytes              = 32
	MaxSTSSessionPolicyBytes = 2048
)

var (
	ZeroPCRBytes [PCRSHA384Bytes]byte
	ZeroPCRHex   = strings.Repeat("00", PCRSHA384Bytes)

	ErrAttestation          = errors.New("attestation failed")
	ErrVaultKey             = errors.New("vault key error")
	ErrNegativeProbeFailure = errors.New("negative KMS probe failed")

	pinnedRootOnce sync.Once
	pinnedRootCert *x509.Certificate
	pinnedRootErr  error
)

// AttestationError reports a failure validating a Nitro attestation document or handshake state.
type AttestationError struct {
	Msg string
	Err error
}

func (e *AttestationError) Error() string { return e.Msg }

func (e *AttestationError) Unwrap() error {
	if e.Err != nil {
		return errors.Join(ErrAttestation, e.Err)
	}
	return ErrAttestation
}

func newAttestationError(msg string) error {
	return &AttestationError{Msg: msg}
}

func newAttestationErrorf(format string, args ...any) error {
	return &AttestationError{Msg: fmt.Sprintf(format, args...)}
}

// VaultKeyError reports a KMS lifecycle or boundary check violation.
type VaultKeyError struct {
	Msg string
	Err error
}

func (e *VaultKeyError) Error() string { return e.Msg }

func (e *VaultKeyError) Unwrap() error {
	if e.Err != nil {
		return errors.Join(ErrVaultKey, e.Err)
	}
	return ErrVaultKey
}

func newVaultKeyError(msg string) error {
	return &VaultKeyError{Msg: msg}
}

func newVaultKeyErrorf(format string, args ...any) error {
	return &VaultKeyError{Msg: fmt.Sprintf(format, args...)}
}

// NegativeProbeFailureError reports unauthorized KMS probes that did not fail with AccessDeniedException.
type NegativeProbeFailureError struct {
	Failures []string
	Results  []ProbeResult
}

func (e *NegativeProbeFailureError) Error() string {
	return fmt.Sprintf("negative KMS probe failed (%s)", strings.Join(e.Failures, ", "))
}

func (e *NegativeProbeFailureError) Unwrap() error {
	return errors.Join(ErrNegativeProbeFailure, ErrVaultKey)
}

type KeyState string

const (
	KeyStateNew    KeyState = "new"
	KeyStateActive KeyState = "active"
	KeyStateClosed KeyState = "closed"
)

type ParsedRoleARN struct {
	ARN       string
	Partition string
	AccountID string
	RoleName  string
}

type ParsedKeyARN struct {
	ARN       string
	Partition string
	Region    string
	AccountID string
	KeyID     string
}

type DeletionReport struct {
	Run                 string `json:"run"`
	Vault               string `json:"vault,omitempty"`
	Revision            string `json:"revision,omitempty"`
	KeyID               string `json:"key_id,omitempty"`
	KeyARN              string `json:"key_arn,omitempty"`
	Status              string `json:"status"`
	KeyState            string `json:"key_state,omitempty"`
	DeletionDate        string `json:"deletion_date,omitempty"`
	PendingWindowInDays int32  `json:"pending_window_in_days"`
	AlreadyScheduled    bool   `json:"already_scheduled"`
}

type KeyInventoryItem struct {
	KeyID        string            `json:"key_id"`
	KeyARN       string            `json:"key_arn"`
	KeyState     string            `json:"key_state"`
	DeletionDate string            `json:"deletion_date,omitempty"`
	Tags         map[string]string `json:"tags"`
}

type ProbeResult struct {
	Name      string `json:"name"`
	Denied    bool   `json:"denied"`
	ErrorCode string `json:"error_code,omitempty"`
	Detail    string `json:"detail"`
}

type WrappedRevisionDEK struct {
	Run            string
	Vault          string
	Revision       string
	KeyARN         string
	CiphertextBlob []byte
}

type VerifyOptions struct {
	RootCert      *x509.Certificate
	Now           time.Time
	MaxAge        time.Duration
	MaxFutureSkew time.Duration
}

// PinnedAWSRootCertificate parses and verifies the embedded AWS Nitro Root-G1 certificate.
func PinnedAWSRootCertificate() (*x509.Certificate, error) {
	pinnedRootOnce.Do(func() {
		block, _ := pem.Decode([]byte(AWSNitroRootG1PEM))
		if block == nil {
			pinnedRootErr = newAttestationError("failed to decode pinned AWS Nitro Root-G1 PEM")
			return
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			pinnedRootErr = &AttestationError{Msg: "failed to parse pinned AWS Nitro Root-G1 certificate", Err: err}
			return
		}
		sum := sha256.Sum256(cert.Raw)
		if hex.EncodeToString(sum[:]) != AWSNitroRootG1SHA256 {
			pinnedRootErr = newAttestationError("pinned AWS Nitro Root-G1 fingerprint mismatch")
			return
		}
		pinnedRootCert = cert
	})
	return pinnedRootCert, pinnedRootErr
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	return maps.Clone(in)
}
