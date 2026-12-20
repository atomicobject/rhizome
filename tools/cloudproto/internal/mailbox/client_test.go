package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestProductionClientHostedGuestOverRealRelayAndLoopbackS3(t *testing.T) {
	t.Parallel()
	relayBin, _ := buildTestRelayAndFakeGuest(t)
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	wantBody := []byte("# Note\n\nCANARY_BODY_TOKEN_999\n")
	guest := newFakeGuest(t, testVault, pub, vaultKey, map[string][]byte{
		"CANARY_QUERY_TOKEN_888": wantBody,
	})

	sockDir, err := os.MkdirTemp("/tmp", "rzm-cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(sockDir) }()
	sockPath := filepath.Join(sockDir, "g.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReaderSize(conn, 64<<10)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			resp, err := guest.exchange(context.Background(), bytes.TrimRight(line, "\r\n"))
			if err != nil {
				return
			}
			if _, err := conn.Write(append(resp, '\n')); err != nil {
				return
			}
		}
	}()

	relay := startTestRelay(t, relayBin, mock, "", "", sockPath, 0)
	mb := newTestMailbox(t, mock, nil)
	client, err := NewClient(ClientConfig{
		Mailbox:         mb,
		Signer:          priv,
		ChunkSize:       8192,
		AutoPublish:     true,
		AutoReset:       true,
		PrebootDuration: 12 * time.Millisecond,
		Canaries: [][]byte{
			vaultKey[:],
			[]byte("CANARY_QUERY_TOKEN_888"),
			[]byte("CANARY_BODY_TOKEN_999"),
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	var g hosted.Guest = client
	if !g.Alive() {
		t.Fatal("new client should report Alive before close")
	}

	ct := bytes.Repeat([]byte("multi-chunk-client-ciphertext-"), 700)
	assign := hosted.Assignment{
		Run:        "rzm-prod-client",
		Vault:      testVault,
		Revision:   "r1",
		Lease:      "lease-prod-1",
		Generation: 3,
		Ciphertext: ct,
		Attest:     makeTestAttest(make(map[[32]byte]struct{})),
		Wrap:       makeTestWrap(vaultKey, nil),
	}
	if err := g.Open(context.Background(), assign, noopAuth); err != nil {
		t.Fatalf("Client.Open: %v", err)
	}

	fp, chal := g.Recipient()
	if len(fp) != 64 || len(chal) != 64 {
		t.Fatalf("expected 64-hex fingerprint and challenge, got fp=%q chal=%q", fp, chal)
	}
	m := g.Metrics()
	if m.Preboot != 12*time.Millisecond || m.Open != 3500*time.Microsecond || m.PeakRSSKiB != 24576 || m.ObjectBytes != int64(len(ct)) {
		t.Fatalf("unexpected hosted.Metrics: %+v (want ObjectBytes=%d)", m, len(ct))
	}

	sr, err := g.Request(context.Background(), "u1", "search", "CANARY_QUERY_TOKEN_888", noopAuth)
	if err != nil || len(sr.Handles) != 1 {
		t.Fatalf("search failed: %v %v", sr, err)
	}
	rr, err := g.Request(context.Background(), "u1", "read", sr.Handles[0], noopAuth)
	if err != nil || !bytes.Equal(rr.Body, wantBody) {
		t.Fatalf("read failed: %q %v", rr.Body, err)
	}
	if g.Metrics().ObjectBytes != int64(len(ct)) {
		t.Fatalf("warm requests must transfer 0 additional object bytes, got %d", g.Metrics().ObjectBytes)
	}

	if _, err := g.Request(context.Background(), "u1", "read", "n_removed", noopAuth); !errors.Is(err, hosted.ErrRemoved) || !errors.Is(err, ErrStaleHandle) {
		t.Fatalf("expected hosted.ErrRemoved + ErrStaleHandle, got %v", err)
	}
	if _, err := g.Request(context.Background(), "u1", "search", "CANARY_QUERY_TOKEN_888", func(context.Context) error { return hosted.ErrDenied }); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected hosted.ErrDenied, got %v", err)
	}
	if !g.Alive() {
		t.Fatal("expected guest to remain alive after stale handle and auth denial")
	}

	if err := g.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if g.Alive() {
		t.Fatal("closed client must not report Alive")
	}
	if _, err := g.Request(context.Background(), "u1", "search", "CANARY_QUERY_TOKEN_888", noopAuth); !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("expected hosted.ErrDisconnected after close, got %v", err)
	}
	if len(mock.ForbiddenOps()) != 0 {
		t.Fatalf("unexpected forbidden ops: %v", mock.ForbiddenOps())
	}

	_, _ = relay.stopAndWait(t)
	<-srvDone
}

func TestClientGuardsAndCanaryDetection(t *testing.T) {
	t.Parallel()
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	mb := newTestMailbox(t, mock, nil)
	client, err := NewClient(ClientConfig{
		Mailbox:  mb,
		Signer:   priv,
		Canaries: [][]byte{[]byte("SECRET_CANARY_XYZ")},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	if err := client.CheckCanaries([]byte(`{"msg":"SECRET_CANARY_XYZ"}`)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("expected raw canary rejection, got %v", err)
	}
	if err := client.CheckCanaries([]byte(`{"msg":"U0VDUkVUX0NBTkFSWV9YWVo="}`)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("expected base64 canary rejection, got %v", err)
	}
	if err := client.CheckCanaries([]byte(`{"msg":"benign"}`)); err != nil {
		t.Fatalf("unexpected canary rejection: %v", err)
	}

	if err := client.Open(context.Background(), hosted.Assignment{Vault: "other-vault", Revision: "r1", Run: "r", Ciphertext: []byte("x"), Attest: makeTestAttest(nil), Wrap: makeTestWrap([32]byte{}, nil)}, noopAuth); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected vault mismatch rejection, got %v", err)
	}
	if err := client.Open(context.Background(), hosted.Assignment{Vault: testVault, Revision: "r1", Run: "r", Ciphertext: []byte("x")}, noopAuth); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected missing callbacks rejection, got %v", err)
	}
	if _, err := client.Request(context.Background(), "u1", "search", "q", noopAuth); !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("expected ErrDisconnected before Open, got %v", err)
	}
}
