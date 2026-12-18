package confidential

const (
	dirC2GReq    byte = 0x01
	dirG2CReply  byte = 0x02
	dirC2GCancel byte = 0x03

	replayWindowSize = 64
	maxValidSeq      = (uint64(1) << 62) - 1
)

type replayWindow struct {
	highest uint64
	mask    uint64
}

func (w *replayWindow) canAccept(seq uint64) bool {
	if seq == 0 || seq > maxValidSeq {
		return false
	}
	if seq > w.highest {
		return true
	}
	diff := w.highest - seq
	if diff >= replayWindowSize {
		return false
	}
	return (w.mask & (uint64(1) << diff)) == 0
}

func (w *replayWindow) mark(seq uint64) bool {
	if !w.canAccept(seq) {
		return false
	}
	if seq > w.highest {
		shift := seq - w.highest
		if shift >= replayWindowSize {
			w.mask = 1
		} else {
			w.mask = (w.mask << shift) | 1
		}
		w.highest = seq
		return true
	}
	diff := w.highest - seq
	w.mask |= uint64(1) << diff
	return true
}

type pooledHelloMessage struct {
	Version     int    `json:"v"`
	Op          string `json:"op"`
	OK          bool   `json:"ok"`
	Fingerprint string `json:"fingerprint"`
	Challenge   string `json:"challenge"`
}

type pooledAssignRequest struct {
	Version     int    `json:"v"`
	Op          string `json:"op"`
	Run         string `json:"run"`
	Vault       string `json:"vault"`
	Revision    string `json:"revision"`
	Lease       string `json:"lease"`
	Generation  uint64 `json:"generation"`
	SessionID   string `json:"session_id"`
	Fingerprint string `json:"fingerprint"`
	Challenge   string `json:"challenge"`
	AttestNonce string `json:"attest_nonce"`
	Signature   string `json:"signature"`
}

type pooledAssignResponse struct {
	Version            int    `json:"v"`
	Op                 string `json:"op"`
	OK                 bool   `json:"ok"`
	Document           string `json:"document,omitempty"`
	PublicKey          string `json:"public_key,omitempty"`
	ModelPublicKey     string `json:"model_public_key,omitempty"`
	E2EPublicKey       string `json:"e2e_public_key,omitempty"`
	BundleDigest       string `json:"bundle_digest,omitempty"`
	E2EAttestSignature string `json:"e2e_attest_signature,omitempty"`
	Code               string `json:"code,omitempty"`
}

type pooledChallengeRequest struct {
	Version   int    `json:"v"`
	Op        string `json:"op"`
	Lease     string `json:"lease"`
	SessionID string `json:"session_id"`
	Envelope  string `json:"envelope"`
	Signature string `json:"signature"`
}

type pooledChallengeResponse struct {
	Version        int    `json:"v"`
	Op             string `json:"op"`
	OK             bool   `json:"ok"`
	Proof          string `json:"proof,omitempty"`
	GuestChallenge string `json:"guest_challenge,omitempty"`
	Code           string `json:"code,omitempty"`
}

type pooledOpenRequest struct {
	Version          int    `json:"v"`
	Op               string `json:"op"`
	Lease            string `json:"lease"`
	SessionID        string `json:"session_id"`
	Envelope         string `json:"envelope"`
	CiphertextLen    uint64 `json:"ciphertext_len"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	Signature        string `json:"signature"`
}

type pooledOpenResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Done       bool   `json:"done"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type pooledOpenAckPlaintext struct {
	SessionNonce string  `json:"session_nonce"`
	OpenMS       float64 `json:"open_ms"`
	PeakRSSKiB   int64   `json:"peak_rss_kib,omitempty"`
}

type pooledEncryptedRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	Seq        uint64 `json:"seq"`
	Ciphertext string `json:"ciphertext"`
}

type pooledWireGrant struct {
	Run              string `json:"run"`
	Vault            string `json:"vault"`
	Revision         string `json:"revision"`
	Lease            string `json:"lease"`
	Generation       uint64 `json:"generation"`
	SessionID        string `json:"session_id"`
	RecipientKeyHash string `json:"recipient_key_hash"`
	Subject          string `json:"subject"`
	Operation        string `json:"operation"`
	Seq              uint64 `json:"seq"`
	RequestDigest    string `json:"request_digest"`
	SessionNonce     string `json:"session_nonce"`
	RequestNonce     string `json:"request_nonce"`
	IssuedAtMS       int64  `json:"issued_at_ms"`
	ExpiresAtMS      int64  `json:"expires_at_ms"`
	Signature        string `json:"signature"`
}

type pooledInnerRequestPlaintext struct {
	Grant pooledWireGrant `json:"grant"`
	Value string          `json:"value"`
}

type pooledInnerSearchReply struct {
	OK       bool     `json:"ok"`
	Revision string   `json:"revision"`
	IDs      []string `json:"ids"`
	QueryMS  float64  `json:"query_ms"`
}

type pooledInnerReadReply struct {
	OK       bool    `json:"ok"`
	Revision string  `json:"revision"`
	Body     string  `json:"body"`
	QueryMS  float64 `json:"query_ms"`
}

type pooledInnerModelReply struct {
	OK        bool   `json:"ok"`
	Revision  string `json:"revision"`
	Signature string `json:"signature"`
}

type pooledInnerErrorReply struct {
	OK      bool    `json:"ok"`
	Code    string  `json:"code"`
	QueryMS float64 `json:"query_ms,omitempty"`
}

type pooledEncryptedResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Lease      string `json:"lease,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type pooledCancelRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	CancelSeq  uint64 `json:"cancel_seq"`
	Ciphertext string `json:"ciphertext"`
}

type pooledCancelPlaintext struct {
	TargetSeq uint64 `json:"target_seq"`
}

type pooledErrorResponse struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	OK      bool   `json:"ok"`
	Seq     uint64 `json:"seq,omitempty"`
	Code    string `json:"code"`
}
