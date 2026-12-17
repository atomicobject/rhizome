package attestation

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
	"github.com/aws/smithy-go"
	"github.com/fxamacker/cbor/v2"
)

const (
	testAccountID     = "123456789012"
	testRegion        = "us-east-1"
	testRunID         = "rzm-a1b2c3d4e5f6"
	testOtherRunID    = "rzm-001122334455"
	testVaultID       = "vault-alpha-01"
	testOtherVaultID  = "vault-beta-02"
	testRevisionID    = "rev-20261216-0001"
	testRev1          = "rev-20261217-0001"
	testRev2          = "rev-20261217-0002"
	testAdminARN      = "arn:aws:iam::" + testAccountID + ":role/rhizome-operator-admin"
	testIssuerRoleARN = "arn:aws:iam::" + testAccountID + ":role/rhizome-issuer-" + testRunID
)

var (
	testPCR0Hex         = strings.Repeat("11", 48)
	testPCR8Hex         = strings.Repeat("88", 48)
	testPCR17Hex        = strings.Repeat("77", 48)
	testWrongPCRHex     = strings.Repeat("99", 48)
	testDebugZeroPCRHex = strings.Repeat("00", 48)
	testBaseTime        = time.Date(2026, 12, 16, 17, 0, 0, 0, time.UTC)
)

func mustHexBytes(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex: %v", err)
	}
	return b
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return b
}

type fakePKI struct {
	rootKey    *ecdsa.PrivateKey
	rootCert   *x509.Certificate
	intermKeys []*ecdsa.PrivateKey
	intermCert []*x509.Certificate
	leafKey    *ecdsa.PrivateKey
	leafCert   *x509.Certificate
}

func (p *fakePKI) cabundleDER() [][]byte {
	out := make([][]byte, 0, 1+len(p.intermCert))
	out = append(out, append([]byte(nil), p.rootCert.Raw...))
	for _, c := range p.intermCert {
		out = append(out, append([]byte(nil), c.Raw...))
	}
	return out
}

func (p *fakePKI) leafDER() []byte {
	return append([]byte(nil), p.leafCert.Raw...)
}

type pkiOptions struct {
	now               time.Time
	numIntermediates  int
	intermPathLengths []*int
	leafCurve         elliptic.Curve
	leafNotBefore     time.Time
	leafNotAfter      time.Time
	intermNotAfter    time.Time
	rootNotAfter      time.Time
	leafIsCA          bool
	leafNoDigitalSig  bool
	leafKeyCertSign   bool
	leafOmitKeyUsage  bool
	intermNotCA       bool
	intermNoCertSign  bool
	leafAKIOverride   []byte
	leafExtraCritical *pkix.Extension
}

func intPtr(v int) *int { return &v }

func mustSubjectKeyID(t *testing.T, pub any) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("marshal pub for SKI: %v", err)
	}
	sum := sha1.Sum(der)
	return sum[:]
}

func issueTestCert(
	t *testing.T,
	cn string,
	pub any,
	issuerCert *x509.Certificate,
	issuerKey *ecdsa.PrivateKey,
	notBefore, notAfter time.Time,
	isCA bool,
	pathLen *int,
	includeBC bool,
	includeKU bool,
	keyUsage x509.KeyUsage,
	akiOverride []byte,
	extraCritical *pkix.Extension,
) *x509.Certificate {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatalf("serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Country:      []string{"US"},
			Organization: []string{"Test"},
			CommonName:   cn,
		},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		SubjectKeyId: mustSubjectKeyID(t, pub),
	}
	if issuerCert != nil {
		if akiOverride != nil {
			akiDER, err := asn1.Marshal(struct {
				KeyIdentifier []byte `asn1:"optional,tag:0"`
			}{KeyIdentifier: akiOverride})
			if err != nil {
				t.Fatalf("marshal AKI override: %v", err)
			}
			tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, pkix.Extension{
				Id:    asn1.ObjectIdentifier{2, 5, 29, 35},
				Value: akiDER,
			})
		} else {
			tmpl.AuthorityKeyId = issuerCert.SubjectKeyId
		}
	}
	if includeBC {
		if isCA {
			tmpl.BasicConstraintsValid = true
			tmpl.IsCA = true
			if pathLen != nil {
				tmpl.MaxPathLen = *pathLen
				tmpl.MaxPathLenZero = *pathLen == 0
			} else {
				tmpl.MaxPathLen = -1
			}
		} else {
			bcBytes, err := asn1.Marshal(struct {
				IsCA bool `asn1:"optional"`
			}{IsCA: false})
			if err != nil {
				t.Fatalf("marshal non-CA BasicConstraints: %v", err)
			}
			tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, pkix.Extension{
				Id:       oidBasicConstraints,
				Critical: true,
				Value:    bcBytes,
			})
		}
	}
	if includeKU {
		if keyUsage != 0 {
			tmpl.KeyUsage = keyUsage
		} else {
			kuBytes, err := asn1.Marshal(asn1.BitString{Bytes: []byte{0x00}, BitLength: 1})
			if err != nil {
				t.Fatalf("marshal empty KeyUsage: %v", err)
			}
			tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, pkix.Extension{
				Id:       oidKeyUsage,
				Critical: true,
				Value:    kuBytes,
			})
		}
	}
	if extraCritical != nil {
		tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, *extraCritical)
	}

	parent := tmpl
	if issuerCert != nil {
		parent = issuerCert
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, issuerKey)
	if err != nil {
		t.Fatalf("create cert %s: %v", cn, err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert %s: %v", cn, err)
	}
	return cert
}

func buildTestPKI(t *testing.T, opts *pkiOptions) *fakePKI {
	t.Helper()
	o := pkiOptions{now: testBaseTime, numIntermediates: 2}
	if opts != nil {
		o = *opts
		if o.now.IsZero() {
			o.now = testBaseTime
		}
	}

	rootKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate root key: %v", err)
	}
	rootNotAfter := o.rootNotAfter
	if rootNotAfter.IsZero() {
		rootNotAfter = o.now.Add(3650 * 24 * time.Hour)
	}
	rootCert := issueTestCert(
		t, "test.nitro-enclaves", &rootKey.PublicKey, nil, rootKey,
		o.now.Add(-365*24*time.Hour), rootNotAfter,
		true, nil, true, true,
		x509.KeyUsageDigitalSignature|x509.KeyUsageCertSign|x509.KeyUsageCRLSign,
		nil, nil,
	)

	var intermKeys []*ecdsa.PrivateKey
	var intermCerts []*x509.Certificate
	parentKey := rootKey
	parentCert := rootCert

	for i := 0; i < o.numIntermediates; i++ {
		k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			t.Fatalf("generate interm key: %v", err)
		}
		var pl *int
		if i < len(o.intermPathLengths) {
			pl = o.intermPathLengths[i]
		}
		notAfter := o.intermNotAfter
		if notAfter.IsZero() {
			notAfter = o.now.Add(365 * 24 * time.Hour)
		}
		ku := x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign
		if !o.intermNoCertSign {
			ku |= x509.KeyUsageCertSign
		}
		cert := issueTestCert(
			t, fmt.Sprintf("interm-%d.nitro-enclaves", i), &k.PublicKey, parentCert, parentKey,
			o.now.Add(-30*24*time.Hour), notAfter,
			!o.intermNotCA, pl, true, true, ku,
			nil, nil,
		)
		intermKeys = append(intermKeys, k)
		intermCerts = append(intermCerts, cert)
		parentKey = k
		parentCert = cert
	}

	leafCurve := o.leafCurve
	if leafCurve == nil {
		leafCurve = elliptic.P384()
	}
	leafKey, err := ecdsa.GenerateKey(leafCurve, rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	leafNotBefore := o.leafNotBefore
	if leafNotBefore.IsZero() {
		leafNotBefore = o.now.Add(-time.Hour)
	}
	leafNotAfter := o.leafNotAfter
	if leafNotAfter.IsZero() {
		leafNotAfter = o.now.Add(3 * time.Hour)
	}
	var leafKU x509.KeyUsage
	if !o.leafNoDigitalSig {
		leafKU |= x509.KeyUsageDigitalSignature
	}
	if o.leafKeyCertSign {
		leafKU |= x509.KeyUsageCertSign
	}
	leafCert := issueTestCert(
		t, "i-0123456789abcdef0", &leafKey.PublicKey, parentCert, parentKey,
		leafNotBefore, leafNotAfter,
		o.leafIsCA, nil, true, !o.leafOmitKeyUsage, leafKU,
		o.leafAKIOverride, o.leafExtraCritical,
	)

	return &fakePKI{
		rootKey:    rootKey,
		rootCert:   rootCert,
		intermKeys: intermKeys,
		intermCert: intermCerts,
		leafKey:    leafKey,
		leafCert:   leafCert,
	}
}

func generateRSAKeypair(t *testing.T, bits int) (*rsa.PrivateKey, []byte) {
	t.Helper()
	if bits == 0 {
		bits = 2048
	}
	priv, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal SPKI: %v", err)
	}
	return priv, spki
}

var payloadDeleteSentinel = new(struct{})

type signDocOptions struct {
	nonce            []byte
	publicKey        []byte
	pcrs             map[int][]byte
	timestampMs      int64
	tagged           bool
	protectedMap     map[int]any
	unprotected      map[any]any
	payloadOverrides map[string]any
	signingKey       *ecdsa.PrivateKey
	useSHA256        bool
	cabundleOverride [][]byte
}

func signAttestationDocument(t *testing.T, pki *fakePKI, opts signDocOptions) []byte {
	t.Helper()
	ts := opts.timestampMs
	if ts == 0 {
		ts = testBaseTime.UnixMilli()
	}
	cabundle := pki.cabundleDER()
	if opts.cabundleOverride != nil {
		cabundle = opts.cabundleOverride
	}
	payload := map[string]any{
		"module_id":   "i-0123456789abcdef0-enc0123456789abcdef",
		"digest":      "SHA384",
		"timestamp":   ts,
		"pcrs":        opts.pcrs,
		"certificate": pki.leafDER(),
		"cabundle":    cabundle,
		"public_key":  opts.publicKey,
		"user_data":   nil,
		"nonce":       opts.nonce,
	}
	for k, v := range opts.payloadOverrides {
		if v == payloadDeleteSentinel {
			delete(payload, k)
		} else {
			payload[k] = v
		}
	}

	protMap := opts.protectedMap
	if protMap == nil {
		protMap = map[int]any{1: -35}
	}
	protectedBytes, err := cbor.Marshal(protMap)
	if err != nil {
		t.Fatalf("marshal protected: %v", err)
	}
	payloadBytes, err := cbor.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	sigStruct, err := cbor.Marshal([]any{"Signature1", protectedBytes, []byte{}, payloadBytes})
	if err != nil {
		t.Fatalf("marshal Sig_structure: %v", err)
	}

	signer := opts.signingKey
	if signer == nil {
		signer = pki.leafKey
	}
	var digest []byte
	if opts.useSHA256 {
		d := sha256.Sum256(sigStruct)
		digest = d[:]
	} else {
		d := sha512.Sum384(sigStruct)
		digest = d[:]
	}
	r, s, err := ecdsa.Sign(rand.Reader, signer, digest)
	if err != nil {
		t.Fatalf("ecdsa sign: %v", err)
	}
	coordSize := (signer.Curve.Params().BitSize + 7) / 8
	rawSig := make([]byte, coordSize*2)
	r.FillBytes(rawSig[:coordSize])
	s.FillBytes(rawSig[coordSize:])

	unprot := opts.unprotected
	if unprot == nil {
		unprot = map[any]any{}
	}
	coseArray := []any{protectedBytes, unprot, payloadBytes, rawSig}
	var outer any = coseArray
	if opts.tagged {
		outer = cbor.Tag{Number: 18, Content: coseArray}
	}
	doc, err := cbor.Marshal(outer)
	if err != nil {
		t.Fatalf("marshal COSE_Sign1: %v", err)
	}
	return doc
}

func opensslBERCMSEncrypt(t *testing.T, pubSPKIDER, plaintext []byte) []byte {
	t.Helper()
	opensslPath, err := exec.LookPath("openssl")
	if err != nil {
		t.Fatalf("openssl binary is required for CMS BER roundtrip tests: %v", err)
	}
	pub, err := x509.ParsePKIXPublicKey(pubSPKIDER)
	if err != nil {
		t.Fatalf("parse recipient SPKI: %v", err)
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ephemeral CMS cert key: %v", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "kms-recipient-ephemeral"},
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, caKey)
	if err != nil {
		t.Fatalf("create ephemeral CMS recipient cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	dir := t.TempDir()
	certFile := filepath.Join(dir, "recip.pem")
	plainFile := filepath.Join(dir, "plain.bin")
	outFile := filepath.Join(dir, "out.cms")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(plainFile, plaintext, 0o600); err != nil {
		t.Fatalf("write plain: %v", err)
	}
	cmd := exec.Command(
		opensslPath,
		"cms", "-encrypt", "-binary", "-stream", "-aes-256-cbc",
		"-outform", "DER",
		"-in", plainFile,
		"-out", outFile,
		"-recip", certFile,
		"-keyopt", "rsa_padding_mode:oaep",
		"-keyopt", "rsa_oaep_md:sha256",
		"-keyopt", "rsa_mgf1_md:sha256",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("openssl cms encrypt failed: %v\n%s", err, string(out))
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read CMS output: %v", err)
	}
	return raw
}

func asStringSlice(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = fmt.Sprint(item)
		}
		return out
	default:
		return []string{fmt.Sprint(v)}
	}
}

func matchIAMWildcard(pattern, text string) bool {
	type state struct{ pi, ti int }
	memo := make(map[state]bool)
	var match func(int, int) bool
	match = func(pi, ti int) bool {
		st := state{pi, ti}
		if v, ok := memo[st]; ok {
			return v
		}
		for pi < len(pattern) && ti < len(text) {
			ch := pattern[pi]
			if ch == '*' {
				res := match(pi+1, ti) || match(pi, ti+1)
				memo[st] = res
				return res
			}
			if ch == '?' || ch == text[ti] {
				pi++
				ti++
				continue
			}
			memo[st] = false
			return false
		}
		for pi < len(pattern) && pattern[pi] == '*' {
			pi++
		}
		res := pi == len(pattern) && ti == len(text)
		memo[st] = res
		return res
	}
	return match(0, 0)
}

func evalIAMCondition(t *testing.T, operator, key string, policyVals []string, reqCtx map[string]any) bool {
	t.Helper()
	rawVal, present := reqCtx[key]
	if rawVal == nil {
		present = false
	}

	switch operator {
	case "Null":
		wantNull := strings.EqualFold(policyVals[0], "true")
		return (!present) == wantNull
	case "ArnNotEquals", "StringNotEquals":
		if !present {
			return false
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if got == pv {
				return false
			}
		}
		return true
	case "StringEquals":
		if !present {
			return false
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if got == pv {
				return true
			}
		}
		return false
	case "StringEqualsIgnoreCase":
		if !present {
			return false
		}
		got := strings.ToLower(fmt.Sprint(rawVal))
		for _, pv := range policyVals {
			if got == strings.ToLower(pv) {
				return true
			}
		}
		return false
	case "StringNotEqualsIgnoreCase":
		if !present {
			return false
		}
		got := strings.ToLower(fmt.Sprint(rawVal))
		for _, pv := range policyVals {
			if got == strings.ToLower(pv) {
				return false
			}
		}
		return true
	case "StringLike":
		if !present {
			return false
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if matchIAMWildcard(pv, got) {
				return true
			}
		}
		return false
	case "ForAllValues:StringEquals":
		if !present {
			return true
		}
		for _, rv := range asStringSlice(rawVal) {
			matched := false
			for _, pv := range policyVals {
				if rv == pv {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		return true
	case "ForAnyValue:StringNotEquals":
		if !present {
			return false
		}
		reqVals := asStringSlice(rawVal)
		if len(reqVals) == 0 {
			return false
		}
		for _, rv := range reqVals {
			diffAll := true
			for _, pv := range policyVals {
				if rv == pv {
					diffAll = false
					break
				}
			}
			if diffAll {
				return true
			}
		}
		return false
	default:
		t.Fatalf("unsupported IAM operator in test evaluator: %s", operator)
		return false
	}
}

func principalMatches(stmtPrincipal any, principalARN, accountID string) bool {
	if s, ok := stmtPrincipal.(string); ok && s == "*" {
		return true
	}
	if m, ok := stmtPrincipal.(map[string]any); ok {
		awsPrincipal, exists := m["AWS"]
		if !exists {
			return false
		}
		rootARN := fmt.Sprintf("arn:aws:iam::%s:root", accountID)
		for _, cand := range asStringSlice(awsPrincipal) {
			if cand == "*" || cand == principalARN {
				return true
			}
			if cand == rootARN && strings.HasPrefix(principalARN, fmt.Sprintf("arn:aws:iam::%s:", accountID)) {
				return true
			}
		}
	}
	return false
}

func evaluateStrictPolicy(
	t *testing.T,
	doc PolicyDocument,
	principalARN, action, resource string,
	reqCtx map[string]any,
	accountID string,
	isResourcePolicy bool,
) string {
	t.Helper()
	// Round-trip through JSON to verify serialized wire shape matches IAM evaluation.
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	var parsed PolicyDocument
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal policy: %v", err)
	}
	if accountID == "" {
		accountID = testAccountID
	}

	allowed := false
	for _, stmt := range parsed.Statement {
		if isResourcePolicy && !principalMatches(stmt.Principal, principalARN, accountID) {
			continue
		}
		actionMatch := false
		for _, a := range asStringSlice(stmt.Action) {
			if matchIAMWildcard(a, action) {
				actionMatch = true
				break
			}
		}
		if !actionMatch {
			continue
		}
		resMatch := false
		for _, r := range asStringSlice(stmt.Resource) {
			if matchIAMWildcard(r, resource) {
				resMatch = true
				break
			}
		}
		if !resMatch {
			continue
		}
		condOK := true
		for op, kv := range stmt.Condition {
			for key, rawPV := range kv {
				if !evalIAMCondition(t, op, key, asStringSlice(rawPV), reqCtx) {
					condOK = false
					break
				}
			}
			if !condOK {
				break
			}
		}
		if !condOK {
			continue
		}
		if stmt.Effect == "Deny" {
			return "explicit_deny"
		}
		if stmt.Effect == "Allow" {
			allowed = true
		}
	}
	if allowed {
		return "allow"
	}
	return "implicit_deny"
}

func awsAPIError(code, msg string) error {
	return &smithy.GenericAPIError{Code: code, Message: msg}
}

type mockCiphertext struct {
	plaintext []byte
	ctx       map[string]string
}

type mockKeyRecord struct {
	keyID        string
	keyARN       string
	policy       PolicyDocument
	tags         map[string]string
	keyManager   kmstypes.KeyManagerType
	keyState     kmstypes.KeyState
	deletionDate *time.Time
	inaccessible bool
	ciphertexts  map[string]mockCiphertext
}

type mockAssumeRoleCall struct {
	RoleARN         string
	RoleSessionName string
	DurationSeconds int32
	Policy          string
}

type mockAWSBackend struct {
	t *testing.T

	mu                   sync.Mutex
	accountID            string
	region               string
	pcr8ServiceMap       map[string]string
	permissiveDecryptBug bool
	returnPlaintextBug   bool
	mismatchedKeyIDBug   bool
	failEncrypt          bool
	failDecryptErr       error
	listKeysPageSize     int
	listTagsPageSize     int

	keys            map[string]*mockKeyRecord
	keyOrder        []string
	rolePolicies    map[string]PolicyDocument
	roleBoundaries  map[string]PolicyDocument
	sessionPolicies map[string]PolicyDocument
	assumeRoleCalls []mockAssumeRoleCall
	keySeq          int
	ctSeq           int
	sessSeq         int
	nowFn           func() time.Time
}

func newMockAWSBackend(t *testing.T) *mockAWSBackend {
	t.Helper()
	return &mockAWSBackend{
		t:               t,
		accountID:       testAccountID,
		region:          testRegion,
		pcr8ServiceMap:  make(map[string]string),
		keys:            make(map[string]*mockKeyRecord),
		rolePolicies:    make(map[string]PolicyDocument),
		roleBoundaries:  make(map[string]PolicyDocument),
		sessionPolicies: make(map[string]PolicyDocument),
		nowFn:           func() time.Time { return testBaseTime },
	}
}

func (b *mockAWSBackend) registerIssuerRole(roleARN string, identityPolicy, boundary PolicyDocument) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rolePolicies[roleARN] = identityPolicy
	b.roleBoundaries[roleARN] = boundary
}

func (b *mockAWSBackend) seedKey(tags map[string]string, manager kmstypes.KeyManagerType, state kmstypes.KeyState, delDate *time.Time, inaccessible bool) *mockKeyRecord {
	b.mu.Lock()
	defer b.mu.Unlock()
	if manager == "" {
		manager = kmstypes.KeyManagerTypeCustomer
	}
	if state == "" {
		state = kmstypes.KeyStateEnabled
	}
	b.keySeq++
	kid := fmt.Sprintf("00000000-0000-4000-8000-%012x", b.keySeq)
	karn := fmt.Sprintf("arn:aws:kms:%s:%s:key/%s", b.region, b.accountID, kid)
	rec := &mockKeyRecord{
		keyID:        kid,
		keyARN:       karn,
		policy:       PolicyDocument{Version: iamPolicyVersion},
		tags:         cloneStringMap(tags),
		keyManager:   manager,
		keyState:     state,
		deletionDate: delDate,
		inaccessible: inaccessible,
		ciphertexts:  make(map[string]mockCiphertext),
	}
	b.keys[kid] = rec
	b.keys[karn] = rec
	b.keyOrder = append(b.keyOrder, kid)
	return rec
}

func (b *mockAWSBackend) clientsFor(principalARN string) AWSClients {
	return AWSClients{
		Region: b.region,
		STS:    &mockSTSClient{backend: b, principalARN: principalARN},
		KMS:    &mockKMSClient{backend: b, principalARN: principalARN},
		AssumedKMS: func(_ context.Context, creds ststypes.Credentials, region string) (KMSAPI, error) {
			if region != b.region {
				return nil, fmt.Errorf("unexpected assumed region %s", region)
			}
			parts := strings.SplitN(aws.ToString(creds.SessionToken), "|", 2)
			roleARN := parts[0]
			var sp *PolicyDocument
			if len(parts) == 2 {
				b.mu.Lock()
				if doc, ok := b.sessionPolicies[parts[1]]; ok {
					cp := doc
					sp = &cp
				}
				b.mu.Unlock()
			}
			return &mockKMSClient{backend: b, principalARN: roleARN, sessionPolicy: sp}, nil
		},
		Now: b.nowFn,
	}
}

func (b *mockAWSBackend) uniqueKeyCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.keyOrder)
}

func (b *mockAWSBackend) authorize(principalARN, action string, rec *mockKeyRecord, reqCtx map[string]any, sessionPolicy *PolicyDocument) error {
	if res := evaluateStrictPolicy(b.t, rec.policy, principalARN, action, "*", reqCtx, b.accountID, true); res != "allow" {
		return awsAPIError("AccessDeniedException", "key policy "+res)
	}
	if rp, ok := b.rolePolicies[principalARN]; ok {
		if res := evaluateStrictPolicy(b.t, rp, principalARN, action, rec.keyARN, reqCtx, b.accountID, false); res != "allow" {
			return awsAPIError("AccessDeniedException", "role policy "+res)
		}
	}
	if pb, ok := b.roleBoundaries[principalARN]; ok {
		if res := evaluateStrictPolicy(b.t, pb, principalARN, action, rec.keyARN, reqCtx, b.accountID, false); res != "allow" {
			return awsAPIError("AccessDeniedException", "boundary "+res)
		}
	}
	if sessionPolicy != nil {
		if res := evaluateStrictPolicy(b.t, *sessionPolicy, principalARN, action, rec.keyARN, reqCtx, b.accountID, false); res != "allow" {
			return awsAPIError("AccessDeniedException", "session policy "+res)
		}
	}
	return nil
}

type mockSTSClient struct {
	backend      *mockAWSBackend
	principalARN string
}

func (s *mockSTSClient) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{
		UserId:  aws.String("AROAEXAMPLE:session"),
		Account: aws.String(s.backend.accountID),
		Arn:     aws.String(s.principalARN),
	}, nil
}

func (s *mockSTSClient) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()

	policyStr := aws.ToString(in.Policy)
	if policyStr != "" && len(policyStr) > MaxSTSSessionPolicyBytes {
		b.t.Fatalf("STS inline session policy exceeds 2048 bytes: %d", len(policyStr))
	}
	b.assumeRoleCalls = append(b.assumeRoleCalls, mockAssumeRoleCall{
		RoleARN:         aws.ToString(in.RoleArn),
		RoleSessionName: aws.ToString(in.RoleSessionName),
		DurationSeconds: aws.ToInt32(in.DurationSeconds),
		Policy:          policyStr,
	})
	b.sessSeq++
	sessID := fmt.Sprintf("sess-%d", b.sessSeq)
	if policyStr != "" {
		var sp PolicyDocument
		if err := json.Unmarshal([]byte(policyStr), &sp); err != nil {
			return nil, awsAPIError("MalformedPolicyDocument", err.Error())
		}
		b.sessionPolicies[sessID] = sp
	}
	exp := b.nowFn().UTC().Add(15 * time.Minute)
	return &sts.AssumeRoleOutput{
		Credentials: &ststypes.Credentials{
			AccessKeyId:     aws.String("test-assumed-key"),
			SecretAccessKey: aws.String("test-assumed-secret"),
			SessionToken:    aws.String(aws.ToString(in.RoleArn) + "|" + sessID),
			Expiration:      &exp,
		},
	}, nil
}

type mockKMSClient struct {
	backend       *mockAWSBackend
	principalARN  string
	sessionPolicy *PolicyDocument
}

func (k *mockKMSClient) CreateKey(_ context.Context, in *kms.CreateKeyInput, _ ...func(*kms.Options)) (*kms.CreateKeyOutput, error) {
	var policy PolicyDocument
	if err := json.Unmarshal([]byte(aws.ToString(in.Policy)), &policy); err != nil {
		return nil, awsAPIError("MalformedPolicyDocumentException", err.Error())
	}
	lockout := evaluateStrictPolicy(k.backend.t, policy, k.principalARN, "kms:PutKeyPolicy", "*", map[string]any{
		"aws:PrincipalArn": k.principalARN,
	}, k.backend.accountID, true)
	if lockout != "allow" {
		return nil, awsAPIError("MalformedPolicyDocumentException", "lockout check failed")
	}

	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	b.keySeq++
	kid := fmt.Sprintf("11111111-1111-4111-8111-%012x", b.keySeq)
	karn := fmt.Sprintf("arn:aws:kms:%s:%s:key/%s", b.region, b.accountID, kid)
	tags := make(map[string]string, len(in.Tags))
	for _, tag := range in.Tags {
		tags[aws.ToString(tag.TagKey)] = aws.ToString(tag.TagValue)
	}
	rec := &mockKeyRecord{
		keyID:       kid,
		keyARN:      karn,
		policy:      policy,
		tags:        tags,
		keyManager:  kmstypes.KeyManagerTypeCustomer,
		keyState:    kmstypes.KeyStateEnabled,
		ciphertexts: make(map[string]mockCiphertext),
	}
	b.keys[kid] = rec
	b.keys[karn] = rec
	b.keyOrder = append(b.keyOrder, kid)
	return &kms.CreateKeyOutput{
		KeyMetadata: &kmstypes.KeyMetadata{
			KeyId:      aws.String(kid),
			Arn:        aws.String(karn),
			KeyState:   rec.keyState,
			KeyManager: rec.keyManager,
		},
	}, nil
}

func (k *mockKMSClient) buildRequestContext(rec *mockKeyRecord, encCtx map[string]string, recipient *kmstypes.RecipientInfo) (map[string]any, []byte, error) {
	reqCtx := map[string]any{"aws:PrincipalArn": k.principalARN}
	for tk, tv := range rec.tags {
		reqCtx["aws:ResourceTag/"+tk] = tv
	}
	if len(encCtx) > 0 {
		keys := make([]string, 0, len(encCtx))
		for ck, cv := range encCtx {
			keys = append(keys, ck)
			reqCtx["kms:EncryptionContext:"+ck] = cv
		}
		reqCtx["kms:EncryptionContextKeys"] = keys
	}
	var recipPub []byte
	if recipient != nil {
		if recipient.KeyEncryptionAlgorithm != kmstypes.KeyEncryptionMechanismRsaesOaepSha256 {
			return nil, nil, awsAPIError("ValidationException", "invalid KeyEncryptionAlgorithm")
		}
		_, payloadBytes, _, err := parseCOSESign1(recipient.AttestationDocument)
		if err != nil {
			return nil, nil, awsAPIError("ValidationException", err.Error())
		}
		rawPayload, err := decodeCBORExact(innerCBORMode, payloadBytes, "payload")
		if err != nil {
			return nil, nil, awsAPIError("ValidationException", err.Error())
		}
		m := rawPayload.(map[any]any)
		recipPub = m["public_key"].([]byte)
		pcrs := m["pcrs"].(map[any]any)
		for rawIdx, rawVal := range pcrs {
			idx, _ := asStrictInt64(rawIdx)
			hexVal := hex.EncodeToString(rawVal.([]byte))
			reqCtx[fmt.Sprintf("kms:RecipientAttestation:PCR%d", idx)] = hexVal
			if idx == 0 {
				reqCtx["kms:RecipientAttestation:ImageSha384"] = hexVal
			}
			if idx == 8 {
				if svc, ok := k.backend.pcr8ServiceMap[hexVal]; ok {
					reqCtx["kms:RecipientAttestation:PCR8:ServiceName"] = svc
				}
			}
		}
	}
	return reqCtx, recipPub, nil
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func (k *mockKMSClient) Encrypt(_ context.Context, in *kms.EncryptInput, _ ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failEncrypt {
		return nil, awsAPIError("InternalFailure", "injected failure")
	}
	rec := b.keys[aws.ToString(in.KeyId)]
	if rec.keyState != kmstypes.KeyStateEnabled {
		return nil, awsAPIError("DisabledException", "key disabled")
	}
	reqCtx, _, err := k.buildRequestContext(rec, in.EncryptionContext, nil)
	if err != nil {
		return nil, err
	}
	if err := b.authorize(k.principalARN, "kms:Encrypt", rec, reqCtx, k.sessionPolicy); err != nil {
		return nil, err
	}
	b.ctSeq++
	blob := []byte(fmt.Sprintf("ct-%08d", b.ctSeq))
	rec.ciphertexts[string(blob)] = mockCiphertext{
		plaintext: append([]byte(nil), in.Plaintext...),
		ctx:       cloneStringMap(in.EncryptionContext),
	}
	return &kms.EncryptOutput{CiphertextBlob: blob, KeyId: aws.String(rec.keyARN)}, nil
}

func (k *mockKMSClient) Decrypt(_ context.Context, in *kms.DecryptInput, _ ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	b := k.backend
	b.mu.Lock()
	if b.failDecryptErr != nil {
		err := b.failDecryptErr
		b.mu.Unlock()
		return nil, err
	}
	rec := b.keys[aws.ToString(in.KeyId)]
	if rec.keyState != kmstypes.KeyStateEnabled {
		b.mu.Unlock()
		return nil, awsAPIError("DisabledException", "key disabled")
	}
	reqCtx, recipPub, err := k.buildRequestContext(rec, in.EncryptionContext, in.Recipient)
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	if !b.permissiveDecryptBug {
		if err := b.authorize(k.principalARN, "kms:Decrypt", rec, reqCtx, k.sessionPolicy); err != nil {
			b.mu.Unlock()
			return nil, err
		}
	}
	ct, exists := rec.ciphertexts[string(in.CiphertextBlob)]
	if !exists || !equalStringMaps(ct.ctx, in.EncryptionContext) {
		b.mu.Unlock()
		return nil, awsAPIError("InvalidCiphertextException", "context or ciphertext mismatch")
	}
	returnedKey := rec.keyARN
	if b.mismatchedKeyIDBug {
		returnedKey = fmt.Sprintf("arn:aws:kms:%s:%s:key/deadbeef-0000-4000-8000-000000000000", b.region, b.accountID)
	}
	returnPlain := in.Recipient == nil || b.returnPlaintextBug
	plaintext := append([]byte(nil), ct.plaintext...)
	b.mu.Unlock()

	if returnPlain {
		return &kms.DecryptOutput{KeyId: aws.String(returnedKey), Plaintext: plaintext}, nil
	}
	cmsBER := opensslBERCMSEncrypt(b.t, recipPub, plaintext)
	return &kms.DecryptOutput{KeyId: aws.String(returnedKey), CiphertextForRecipient: cmsBER}, nil
}

func (k *mockKMSClient) GenerateDataKey(_ context.Context, in *kms.GenerateDataKeyInput, _ ...func(*kms.Options)) (*kms.GenerateDataKeyOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	rec := b.keys[aws.ToString(in.KeyId)]
	reqCtx, _, err := k.buildRequestContext(rec, in.EncryptionContext, nil)
	if err != nil {
		return nil, err
	}
	if err := b.authorize(k.principalARN, "kms:GenerateDataKey", rec, reqCtx, k.sessionPolicy); err != nil {
		return nil, err
	}
	return &kms.GenerateDataKeyOutput{
		Plaintext:      randomBytes(b.t, 32),
		CiphertextBlob: []byte("unused"),
		KeyId:          aws.String(rec.keyARN),
	}, nil
}

func (k *mockKMSClient) DescribeKey(_ context.Context, in *kms.DescribeKeyInput, _ ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	rec := b.keys[aws.ToString(in.KeyId)]
	if rec.inaccessible {
		return nil, awsAPIError("AccessDeniedException", "denied")
	}
	return &kms.DescribeKeyOutput{
		KeyMetadata: &kmstypes.KeyMetadata{
			KeyId:        aws.String(rec.keyID),
			Arn:          aws.String(rec.keyARN),
			KeyState:     rec.keyState,
			KeyManager:   rec.keyManager,
			DeletionDate: rec.deletionDate,
		},
	}, nil
}

func (k *mockKMSClient) DisableKey(_ context.Context, in *kms.DisableKeyInput, _ ...func(*kms.Options)) (*kms.DisableKeyOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	b.keys[aws.ToString(in.KeyId)].keyState = kmstypes.KeyStateDisabled
	return &kms.DisableKeyOutput{}, nil
}

func (k *mockKMSClient) ScheduleKeyDeletion(_ context.Context, in *kms.ScheduleKeyDeletionInput, _ ...func(*kms.Options)) (*kms.ScheduleKeyDeletionOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	rec := b.keys[aws.ToString(in.KeyId)]
	days := aws.ToInt32(in.PendingWindowInDays)
	if days < 7 || days > 30 {
		return nil, awsAPIError("ValidationException", "invalid pending window")
	}
	delDate := testBaseTime.Add(time.Duration(days) * 24 * time.Hour)
	rec.keyState = kmstypes.KeyStatePendingDeletion
	rec.deletionDate = &delDate
	return &kms.ScheduleKeyDeletionOutput{
		KeyId:               aws.String(rec.keyID),
		DeletionDate:        &delDate,
		KeyState:            kmstypes.KeyStatePendingDeletion,
		PendingWindowInDays: aws.Int32(days),
	}, nil
}

func (k *mockKMSClient) ListKeys(_ context.Context, in *kms.ListKeysInput, _ ...func(*kms.Options)) (*kms.ListKeysOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	start := 0
	if in.Marker != nil && *in.Marker != "" {
		fmt.Sscanf(*in.Marker, "page:%d", &start)
	}
	end := len(b.keyOrder)
	truncated := false
	var nextMarker *string
	if b.listKeysPageSize > 0 && start+b.listKeysPageSize < end {
		end = start + b.listKeysPageSize
		truncated = true
		m := fmt.Sprintf("page:%d", end)
		nextMarker = &m
	}
	out := make([]kmstypes.KeyListEntry, 0, end-start)
	for _, kid := range b.keyOrder[start:end] {
		rec := b.keys[kid]
		out = append(out, kmstypes.KeyListEntry{KeyId: aws.String(rec.keyID), KeyArn: aws.String(rec.keyARN)})
	}
	return &kms.ListKeysOutput{Keys: out, Truncated: truncated, NextMarker: nextMarker}, nil
}

func (k *mockKMSClient) ListResourceTags(_ context.Context, in *kms.ListResourceTagsInput, _ ...func(*kms.Options)) (*kms.ListResourceTagsOutput, error) {
	b := k.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	rec := b.keys[aws.ToString(in.KeyId)]
	if rec.inaccessible {
		return nil, awsAPIError("AccessDeniedException", "denied")
	}
	keys := sortedMapKeys(rec.tags)
	start := 0
	if in.Marker != nil && *in.Marker != "" {
		fmt.Sscanf(*in.Marker, "tag:%d", &start)
	}
	end := len(keys)
	truncated := false
	var nextMarker *string
	if b.listTagsPageSize > 0 && start+b.listTagsPageSize < end {
		end = start + b.listTagsPageSize
		truncated = true
		m := fmt.Sprintf("tag:%d", end)
		nextMarker = &m
	}
	tags := make([]kmstypes.Tag, 0, end-start)
	for _, tk := range keys[start:end] {
		tags = append(tags, kmstypes.Tag{TagKey: aws.String(tk), TagValue: aws.String(rec.tags[tk])})
	}
	return &kms.ListResourceTagsOutput{Tags: tags, Truncated: truncated, NextMarker: nextMarker}, nil
}

type mockCloudFormationClient struct {
	createInputs  []*cloudformation.CreateStackInput
	describeCalls int
	pendingPolls  int
	stackID       string
	outputs       []cftypes.Output
	createErr     error
}

func (m *mockCloudFormationClient) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	m.createInputs = append(m.createInputs, in)
	if m.createErr != nil {
		return nil, m.createErr
	}
	return &cloudformation.CreateStackOutput{StackId: aws.String(m.stackID)}, nil
}

func (m *mockCloudFormationClient) DescribeStacks(_ context.Context, _ *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	m.describeCalls++
	status := cftypes.StackStatusCreateComplete
	if m.describeCalls <= m.pendingPolls {
		status = cftypes.StackStatusCreateInProgress
	}
	return &cloudformation.DescribeStacksOutput{
		Stacks: []cftypes.Stack{{
			StackId:     aws.String(m.stackID),
			StackStatus: status,
			Outputs:     m.outputs,
		}},
	}, nil
}
