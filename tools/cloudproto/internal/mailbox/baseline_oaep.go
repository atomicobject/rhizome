package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	TestEnvelopeLabel = "rhizome-cloudproto-test-envelope-v1"
	maxStderrCapture  = 8192
)

func VerifyTestAttest(seen map[[32]byte]struct{}) AttestFunc {
	var mu sync.Mutex
	return func(_ context.Context, nonce, document, publicKey []byte) error {
		fields, err := decodeJSONObjectMap(document)
		if err != nil {
			return err
		}
		testOnly, ok := decodeFieldBool(fields, "test_only")
		if !ok || !testOnly {
			return fmt.Errorf("%w: not a test_only attestation document", ErrAuthentication)
		}
		docNonce, err := decodeExactB64Field(fields, "nonce", 32)
		if err != nil || !bytes.Equal(docNonce, nonce) {
			return fmt.Errorf("%w: attestation nonce mismatch", ErrAuthentication)
		}
		docPub, err := decodeStrictB64Field(fields, "public_key", confidential.MaxPublicKeyBytes)
		if err != nil || !bytes.Equal(docPub, publicKey) {
			return fmt.Errorf("%w: attestation public_key mismatch", ErrAuthentication)
		}
		if err := confidential.ValidateRSAPublicKeySPKI(publicKey); err != nil {
			return fmt.Errorf("%w: invalid recipient public key", ErrAuthentication)
		}
		if seen != nil {
			digest := sha256.Sum256(publicKey)
			mu.Lock()
			_, dup := seen[digest]
			if !dup {
				seen[digest] = struct{}{}
			}
			mu.Unlock()
			if dup {
				return fmt.Errorf("%w: repeated recipient public key", ErrAuthentication)
			}
		}
		return nil
	}
}

func WrapTestOAEP(vaultKey [32]byte) WrapFunc {
	keyCopy := vaultKey
	return func(_ context.Context, document, challenge []byte) ([]byte, error) {
		fields, err := decodeJSONObjectMap(document)
		if err != nil {
			return nil, err
		}
		testOnly, ok := decodeFieldBool(fields, "test_only")
		if !ok || !testOnly {
			return nil, fmt.Errorf("%w: expected synthetic test_only attestation document", ErrAuthentication)
		}
		pubDER, err := decodeStrictB64Field(fields, "public_key", confidential.MaxPublicKeyBytes)
		if err != nil {
			return nil, err
		}
		if err := confidential.ValidateRSAPublicKeySPKI(pubDER); err != nil {
			return nil, fmt.Errorf("%w: test recipient key is not valid RSA", ErrAuthentication)
		}
		parsed, err := x509.ParsePKIXPublicKey(pubDER)
		if err != nil {
			return nil, fmt.Errorf("%w: parse test recipient key failed", ErrAuthentication)
		}
		rsaPub, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%w: test recipient key is not RSA", ErrAuthentication)
		}
		payload := keyCopy[:]
		if challenge != nil {
			payload = challenge
		}
		return rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, payload, []byte(TestEnvelopeLabel))
	}
}

func validateBaselineArtifacts(artifactsDir string) (string, error) {
	if artifactsDir == "" {
		return "", fmt.Errorf("%w: artifacts directory is required", ErrInvalidInput)
	}
	info, err := os.Stat(artifactsDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: artifacts directory does not exist", ErrInvalidInput)
	}
	relayPath := filepath.Join(artifactsDir, "relay")
	rInfo, err := os.Stat(relayPath)
	if err != nil || !rInfo.Mode().IsRegular() || rInfo.Size() == 0 {
		return "", fmt.Errorf("%w: missing or empty artifact binary: relay", ErrInvalidInput)
	}
	if rInfo.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%w: artifact binary is not executable: relay", ErrInvalidInput)
	}
	if runtime.GOOS == "darwin" {
		if err := rejectLinuxELF(relayPath); err != nil {
			return "", err
		}
	}
	return relayPath, nil
}

func rejectLinuxELF(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: open relay binary: %v", ErrInvalidInput, err)
	}
	defer f.Close()
	var magic [4]byte
	n, err := io.ReadFull(f, magic[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: inspect relay binary: %v", ErrInvalidInput, err)
	}
	if n == 4 && bytes.Equal(magic[:], []byte{0x7f, 'E', 'L', 'F'}) {
		return fmt.Errorf("%w: artifacts/relay is a Linux ELF binary; local baseline on macOS requires a host-executable relay binary", ErrInvalidInput)
	}
	return nil
}

type cappedStderr struct {
	mu    sync.Mutex
	max   int
	buf   bytes.Buffer
	total int
}

func newCappedStderr(limit int) *cappedStderr {
	return &cappedStderr{max: limit}
}

func (c *cappedStderr) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += len(p)
	remain := c.max - c.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			_, _ = c.buf.Write(p[:remain])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedStderr) TotalBytes() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

func readBoundedLineWithNL(r *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(line)+len(frag) > maxBytes {
			return nil, false, errors.New("bridge line exceeds limit")
		}
		if err == nil {
			if len(line) == 0 {
				line = bytes.Clone(frag)
			} else {
				line = append(line, frag...)
			}
			return line, false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, frag...)
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 && len(frag) == 0 {
				return nil, true, nil
			}
			return nil, false, io.ErrUnexpectedEOF
		}
		return nil, false, err
	}
}

func writeAllBytes(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func bridgeUnixToGuest(
	ln net.Listener,
	guestStdin io.Writer,
	guestStdout io.Reader,
	onConn func(net.Conn) bool,
	onCloseConn func(net.Conn),
) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	if !onConn(conn) {
		_ = conn.Close()
		return
	}
	defer func() {
		_ = conn.Close()
		onCloseConn(conn)
	}()

	connReader := bufio.NewReaderSize(conn, 64<<10)
	guestReader := bufio.NewReaderSize(guestStdout, 64<<10)
	for {
		reqLine, eof, err := readBoundedLineWithNL(connReader, confidential.MaxLineBytes)
		if err != nil || eof {
			return
		}
		if err := writeAllBytes(guestStdin, reqLine); err != nil {
			return
		}
		replyLine, eof, err := readBoundedLineWithNL(guestReader, confidential.MaxLineBytes)
		if err != nil || eof {
			return
		}
		if err := writeAllBytes(conn, replyLine); err != nil {
			return
		}
	}
}

func (b *Baseline) resolveAssignment(assign hosted.Assignment) (hosted.Assignment, error) {
	if assign.Generation < 0 {
		return hosted.Assignment{}, fmt.Errorf("%w: generation must be non-negative", ErrInvalidInput)
	}
	if assign.Vault != "" && assign.Vault != b.vault {
		return hosted.Assignment{}, fmt.Errorf("%w: assignment vault mismatch", ErrInvalidInput)
	}
	if assign.Revision != "" && assign.Revision != b.revision {
		return hosted.Assignment{}, fmt.Errorf("%w: assignment revision mismatch", ErrInvalidInput)
	}
	if len(assign.Ciphertext) > 0 {
		if len(assign.Ciphertext) != b.ciphertextLen || sha256.Sum256(assign.Ciphertext) != b.ciphertextSHA {
			return hosted.Assignment{}, fmt.Errorf("%w: assignment ciphertext does not match prestaged snapshot", ErrInvalidInput)
		}
	}
	runID := assign.Run
	if runID == "" {
		suffix, err := randomHex(6)
		if err != nil {
			return hosted.Assignment{}, err
		}
		runID = "rzm-" + suffix
	} else if err := confidential.ValidateLabel(runID); err != nil {
		return hosted.Assignment{}, fmt.Errorf("%w: invalid run label", ErrInvalidInput)
	}
	if assign.Lease != "" {
		if err := confidential.ValidateLabel(assign.Lease); err != nil {
			return hosted.Assignment{}, fmt.Errorf("%w: invalid lease label", ErrInvalidInput)
		}
	}
	return hosted.Assignment{
		Run:        runID,
		Vault:      b.vault,
		Revision:   b.revision,
		Lease:      assign.Lease,
		Generation: assign.Generation,
	}, nil
}
