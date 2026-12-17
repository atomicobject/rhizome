package confidential

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"io"
)

func decodeStrictJSON(raw []byte, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return readerwire.ErrMalformedFrame
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return readerwire.ErrMalformedFrame
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return readerwire.ErrMalformedFrame
	}
	return nil
}

type wireEnvelope struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
}

type attestRequest struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	Nonce   string `json:"nonce"`
}

type attestResponse struct {
	Version   int    `json:"v"`
	Op        string `json:"op"`
	OK        bool   `json:"ok"`
	Document  string `json:"document,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	Code      string `json:"code,omitempty"`
}

type challengeRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Run        string `json:"run"`
	Vault      string `json:"vault"`
	Revision   string `json:"revision"`
	Lease      string `json:"lease"`
	Generation uint64 `json:"generation"`
	SessionID  string `json:"session_id"`
	Envelope   string `json:"envelope"`
	Signature  string `json:"signature"`
}

type challengeResponse struct {
	Version        int    `json:"v"`
	Op             string `json:"op"`
	OK             bool   `json:"ok"`
	Proof          string `json:"proof,omitempty"`
	GuestChallenge string `json:"guest_challenge,omitempty"`
	Code           string `json:"code,omitempty"`
}

type openRequest struct {
	Version          int    `json:"v"`
	Op               string `json:"op"`
	Lease            string `json:"lease"`
	SessionID        string `json:"session_id"`
	Envelope         string `json:"envelope"`
	CiphertextLen    uint64 `json:"ciphertext_len"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	Chunk            string `json:"chunk"`
	Signature        string `json:"signature"`
}

type openChunkRequest struct {
	Version   int    `json:"v"`
	Op        string `json:"op"`
	Lease     string `json:"lease"`
	SessionID string `json:"session_id"`
	Offset    uint64 `json:"offset"`
	Chunk     string `json:"chunk"`
}

type openResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Done       bool   `json:"done"`
	Received   uint64 `json:"received,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type openAckPlaintext struct {
	NextChallenge string  `json:"next_challenge"`
	OpenMS        float64 `json:"open_ms"`
	PeakRSSKiB    int64   `json:"peak_rss_kib,omitempty"`
}

type nonceRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	CtrlSeq    uint64 `json:"ctrl_seq"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type nonceReqPlaintext struct {
	ClientNonce string `json:"client_nonce"`
}

type nonceRespPlaintext struct {
	NextChallenge string `json:"next_challenge"`
}

type nonceResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Lease      string `json:"lease,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	CtrlSeq    uint64 `json:"ctrl_seq,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type encryptedRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	Seq        uint64 `json:"seq"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type wireGrant struct {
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
	GuestChallenge   string `json:"guest_challenge"`
	RequestNonce     string `json:"request_nonce"`
	IssuedAtMS       int64  `json:"issued_at_ms"`
	ExpiresAtMS      int64  `json:"expires_at_ms"`
	Signature        string `json:"signature"`
}

type innerRequestPlaintext struct {
	Grant wireGrant `json:"grant"`
	Value string    `json:"value"`
}

type innerSearchReply struct {
	OK            bool     `json:"ok"`
	Revision      string   `json:"revision"`
	IDs           []string `json:"ids"`
	NextChallenge string   `json:"next_challenge"`
	QueryMS       float64  `json:"query_ms"`
}

type innerReadReply struct {
	OK            bool    `json:"ok"`
	Revision      string  `json:"revision"`
	Body          string  `json:"body"`
	NextChallenge string  `json:"next_challenge"`
	QueryMS       float64 `json:"query_ms"`
}

type innerErrorReply struct {
	OK            bool    `json:"ok"`
	Code          string  `json:"code"`
	NextChallenge string  `json:"next_challenge"`
	QueryMS       float64 `json:"query_ms,omitempty"`
}

type innerReplyPlaintext struct {
	OK            bool     `json:"ok"`
	Revision      string   `json:"revision,omitempty"`
	IDs           []string `json:"ids,omitempty"`
	Body          string   `json:"body,omitempty"`
	Code          string   `json:"code,omitempty"`
	NextChallenge string   `json:"next_challenge"`
	QueryMS       float64  `json:"query_ms,omitempty"`
}

type encryptedResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Lease      string `json:"lease,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type errorResponse struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
}
