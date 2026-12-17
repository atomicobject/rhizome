package readerclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type probeRecord struct {
	query string
	body  []byte
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "tools/cloudproto/cmd/cloudguest")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("unable to locate repository root")
		}
		dir = parent
	}
}

var (
	sharedCLIOne sync.Once
	sharedCLI    string
	sharedCLIDir string
	sharedCLIErr error

	sharedRelayOne sync.Once
	sharedRelay    string
	sharedRelayDir string
	sharedRelayErr error

	testMainCleanupsMu sync.Mutex
	testMainCleanups   []func()
)

func TestMain(m *testing.M) {
	code := m.Run()
	testMainCleanupsMu.Lock()
	fns := append([]func(){}, testMainCleanups...)
	testMainCleanupsMu.Unlock()
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
	if sharedCLIDir != "" {
		_ = os.RemoveAll(sharedCLIDir)
	}
	if sharedRelayDir != "" {
		_ = os.RemoveAll(sharedRelayDir)
	}
	os.Exit(code)
}

func buildTestCLI(t *testing.T) string {
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	t.Helper()
	sharedCLIOne.Do(func() {
		root := findRepoRoot(t)
		outDir, err := os.MkdirTemp("", "rzm-readerclient-cli-*")
		if err != nil {
			sharedCLIErr = err
			return
		}
		sharedCLIDir = outDir
		bin := filepath.Join(outDir, "rzm-cli")
		cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", bin, ".")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			sharedCLIErr = errors.New(string(out))
			return
		}
		sharedCLI = bin
	})
	if sharedCLIErr != nil {
		t.Fatalf("build rzm-cli: %v", sharedCLIErr)
	}
	return sharedCLI
}

func buildTestRelay(t *testing.T) string {
	t.Helper()
	sharedRelayOne.Do(func() {
		root := findRepoRoot(t)
		outDir, err := os.MkdirTemp("", "rzm-readerclient-relay-*")
		if err != nil {
			sharedRelayErr = err
			return
		}
		sharedRelayDir = outDir
		bin := filepath.Join(outDir, "relay")
		cmd := exec.Command("go", "build", "-mod=readonly", "-o", bin, ".")
		cmd.Dir = filepath.Join(root, "tools/cloudproto/aws/relay")
		if out, err := cmd.CombinedOutput(); err != nil {
			sharedRelayErr = errors.New(string(out))
			return
		}
		sharedRelay = bin
	})
	if sharedRelayErr != nil {
		t.Fatalf("build relay: %v", sharedRelayErr)
	}
	return sharedRelay
}

func buildTestSnapshot(t *testing.T, cli, vault, rev string, count int) ([32]byte, []byte, []probeRecord) {
	t.Helper()
	key, ct, err := snapshot.Build(context.Background(), cli, vault, rev, count)
	if err != nil {
		t.Fatalf("snapshot.Build(%s, %s): %v", vault, rev, err)
	}
	probes := make([]probeRecord, 0, count)
	for i := range count {
		q, body := snapshot.Fixture(vault, rev, i)
		probes = append(probes, probeRecord{query: q, body: body})
	}
	return [32]byte(key), ct, probes
}

type inProcessTestRecipient struct {
	mu         sync.Mutex
	key        *rsa.PrivateKey
	pubDER     []byte
	prepared   bool
	bound      bool
	boundRun   string
	boundVault string
}

func newInProcessTestRecipient(t *testing.T) *inProcessTestRecipient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal spki: %v", err)
	}
	return &inProcessTestRecipient{key: key, pubDER: pubDER}
}

func (r *inProcessTestRecipient) Prepare(context.Context) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.prepared || r.bound {
		return nil, errors.New("already prepared")
	}
	r.prepared = true
	return append([]byte(nil), r.pubDER...), nil
}

func (r *inProcessTestRecipient) Bind(_ context.Context, run, vault string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.prepared || r.bound {
		return errors.New("not bindable")
	}
	r.bound = true
	r.boundRun = run
	r.boundVault = vault
	return nil
}

func (r *inProcessTestRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.bound {
		return nil, nil, errors.New("not bound")
	}
	pcr16, err := ExpectedTestPCR16(r.boundRun, r.boundVault)
	if err != nil {
		return nil, nil, err
	}
	doc, err := json.Marshal(map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key":   base64.StdEncoding.EncodeToString(r.pubDER),
		"run":          r.boundRun,
		"vault":        r.boundVault,
		"pcr16":        pcr16,
		"pcr16_locked": true,
	})
	if err != nil {
		return nil, nil, err
	}
	return doc, append([]byte(nil), r.pubDER...), nil
}

func (r *inProcessTestRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, envelope, []byte(testEnvelopeLabel))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("unwrap failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}

func (r *inProcessTestRecipient) Close() error { return nil }

type nopWriteCloser struct{ *bytes.Buffer }

func (nopWriteCloser) Read([]byte) (int, error) { return 0, io.EOF }
func (nopWriteCloser) Close() error             { return nil }

type countingWriteCloser struct {
	inner io.WriteCloser
	mu    sync.Mutex
	total int64
}

func (c *countingWriteCloser) Write(p []byte) (int, error) {
	n, err := c.inner.Write(p)
	c.mu.Lock()
	c.total += int64(n)
	c.mu.Unlock()
	return n, err
}

func (c *countingWriteCloser) Close() error { return c.inner.Close() }

func (c *countingWriteCloser) written() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

func TestObjectWriterPublishAndSubstitutionPatterns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	objDir := filepath.Join(t.TempDir(), "objects")
	buf := &bytes.Buffer{}
	writer, err := NewObjectWriter(nopWriteCloser{buf}, objDir)
	if err != nil {
		t.Fatalf("NewObjectWriter: %v", err)
	}

	snapA := append([]byte("RCSP\x01"), bytes.Repeat([]byte("A"), 4091)...)
	snapB := append([]byte("RCSP\x01"), bytes.Repeat([]byte("B"), 4091)...)
	sameLenNonSnap := append([]byte("{"), append(bytes.Repeat([]byte("x"), 4094), '}')...)
	ctrlMsg := []byte(`{"op":"open","seq":1}`)

	digA, err := writer.Publish(snapA)
	if err != nil {
		t.Fatalf("Publish snapA: %v", err)
	}
	digADup, err := writer.Publish(snapA)
	if err != nil {
		t.Fatalf("Publish snapA dup: %v", err)
	}
	digB, err := writer.Publish(snapB)
	if err != nil {
		t.Fatalf("Publish snapB: %v", err)
	}

	sumA := sha256.Sum256(snapA)
	sumB := sha256.Sum256(snapB)
	if digA != hex.EncodeToString(sumA[:]) || digADup != digA || digB != hex.EncodeToString(sumB[:]) {
		t.Fatalf("digest mismatch: digA=%s digB=%s", digA, digB)
	}
	st := writer.Stats()
	if st.PublishWrites != 2 || st.PublishDedupHits != 1 {
		t.Fatalf("unexpected publish stats: %+v", st)
	}
	info, err := os.Stat(filepath.Join(objDir, digA))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("staged file mode: err=%v mode=%o", err, info.Mode().Perm())
	}

	fA := mustEncodeFrame(t, snapA)
	fB := mustEncodeFrame(t, snapB)
	fNon := mustEncodeFrame(t, sameLenNonSnap)
	fCtrl := mustEncodeFrame(t, ctrlMsg)

	if n, err := writer.Write(fA); err != nil || n != len(fA) {
		t.Fatalf("single write snapA: n=%d err=%v", n, err)
	}
	if _, err := writer.Write(fB[:4]); err != nil {
		t.Fatalf("split hdr snapB: %v", err)
	}
	if _, err := writer.Write(fB[4:]); err != nil {
		t.Fatalf("split payload snapB: %v", err)
	}
	for off := 0; off < len(fA); off += 113 {
		end := min(off+113, len(fA))
		if _, err := writer.Write(fA[off:end]); err != nil {
			t.Fatalf("chunked snapA: %v", err)
		}
	}
	combined := append(append(append([]byte(nil), fCtrl...), fNon...), fB...)
	if _, err := writer.Write(combined); err != nil {
		t.Fatalf("combined write: %v", err)
	}
	if _, err := writer.Write(fNon[:2]); err != nil {
		t.Fatalf("split non-snap 1: %v", err)
	}
	if _, err := writer.Write(fNon[2:500]); err != nil {
		t.Fatalf("split non-snap 2: %v", err)
	}
	if _, err := writer.Write(fNon[500:]); err != nil {
		t.Fatalf("split non-snap 3: %v", err)
	}

	refA, _ := EncodeObjectRef(digA, uint32(len(snapA)))
	refB, _ := EncodeObjectRef(digB, uint32(len(snapB)))
	var want bytes.Buffer
	want.Write(refA)
	want.Write(refB)
	want.Write(refA)
	want.Write(fCtrl)
	want.Write(fNon)
	want.Write(refB)
	want.Write(fNon)
	if !bytes.Equal(buf.Bytes(), want.Bytes()) {
		t.Fatalf("wire bytes mismatch: got %d bytes, want %d bytes", buf.Len(), want.Len())
	}
	st = writer.Stats()
	if st.SubstitutedFrames != 4 || st.SubstitutedBytes != 4*4096 || st.PassthroughFrames != 3 {
		t.Fatalf("unexpected substitution stats: %+v", st)
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("idempotent Close: %v", err)
	}
	if _, err := writer.Write(mustEncodeFrame(t, []byte("x"))); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after Close: got %v, want os.ErrClosed", err)
	}
}

func TestObjectWriterLargeChunkedStreamingMatchAndDiverge(t *testing.T) {
	objDir := filepath.Join(t.TempDir(), "large_objects")
	buf := &bytes.Buffer{}
	writer, err := NewObjectWriter(nopWriteCloser{buf}, objDir)
	if err != nil {
		t.Fatalf("NewObjectWriter: %v", err)
	}
	defer writer.Close()

	size := 17 * 1024 * 1024
	pattern := []byte("RCSP\x01LARGE_BLOCK")
	snap := bytes.Repeat(pattern, size/len(pattern)+1)[:size]
	digest, err := writer.Publish(snap)
	if err != nil {
		t.Fatalf("Publish 17MiB: %v", err)
	}

	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(size))
	if _, err := writer.Write(hdr[:]); err != nil {
		t.Fatalf("write hdr: %v", err)
	}
	step := 4 * 1024 * 1024
	for off := 0; off < size; off += step {
		end := min(off+step, size)
		if _, err := writer.Write(snap[off:end]); err != nil {
			t.Fatalf("write match chunk: %v", err)
		}
	}
	wantRef, _ := EncodeObjectRef(digest, uint32(size))
	if !bytes.Equal(buf.Bytes(), wantRef) {
		t.Fatalf("17MiB streaming match: got %d bytes, want 44-byte ref", buf.Len())
	}

	buf.Reset()
	divergent := append([]byte(nil), snap...)
	divergent[5*1024*1024] ^= 0xFF
	if _, err := writer.Write(hdr[:]); err != nil {
		t.Fatalf("write div hdr: %v", err)
	}
	for off := 0; off < size; off += step {
		end := min(off+step, size)
		if _, err := writer.Write(divergent[off:end]); err != nil {
			t.Fatalf("write div chunk: %v", err)
		}
	}
	if buf.Len() != 4+size || !bytes.Equal(buf.Bytes()[:4], hdr[:]) || !bytes.Equal(buf.Bytes()[4:], divergent) {
		t.Fatalf("17MiB streaming divergence replay mismatch: got %d bytes", buf.Len())
	}
}

func TestObjectWriterSecurityAndPoisoning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	tmp := t.TempDir()
	realDir := filepath.Join(tmp, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	symDir := filepath.Join(tmp, "sym")
	if err := os.Symlink(realDir, symDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, symDir); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("symlink dir: got %v, want ErrRelayValidation", err)
	}
	if _, err := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, symDir+"/"); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("symlink dir with trailing slash: got %v, want ErrRelayValidation", err)
	}

	notDir := filepath.Join(tmp, "file.txt")
	_ = os.WriteFile(notDir, []byte("x"), 0o600)
	if _, err := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, notDir); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("regular file as dir: got %v, want ErrRelayValidation", err)
	}

	payload := []byte("legit-sealed-snapshot")
	sum := sha256.Sum256(payload)
	dig := hex.EncodeToString(sum[:])
	_ = os.WriteFile(filepath.Join(realDir, dig), []byte("forged-sealed-snapsho"), 0o600)
	w, err := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, realDir)
	if err != nil {
		t.Fatalf("NewObjectWriter realDir: %v", err)
	}
	defer w.Close()
	if _, err := w.Publish(payload); !errors.Is(err, ErrRelayIntegrity) {
		t.Fatalf("tampered existing staged file: got %v, want ErrRelayIntegrity", err)
	}

	payload2 := []byte("another-snapshot-payload")
	sum2 := sha256.Sum256(payload2)
	dig2 := hex.EncodeToString(sum2[:])
	outside := filepath.Join(tmp, "outside.bin")
	_ = os.WriteFile(outside, payload2, 0o600)
	_ = os.Symlink(outside, filepath.Join(realDir, dig2))
	if _, err := w.Publish(payload2); !errors.Is(err, ErrRelayIntegrity) {
		t.Fatalf("symlink at digest path: got %v, want ErrRelayIntegrity", err)
	}

	outBuf := &bytes.Buffer{}
	w2, err := NewObjectWriter(nopWriteCloser{outBuf}, filepath.Join(tmp, "ok"))
	if err != nil {
		t.Fatalf("NewObjectWriter ok: %v", err)
	}
	defer w2.Close()
	forged := make([]byte, 44)
	binary.BigEndian.PutUint32(forged[0:4], ObjectRefHeader)
	copy(forged[4:8], objectRefMagic[:])
	if _, err := w2.Write(forged); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("forged 0xFFFFFFFF header: got %v, want ErrRelayValidation", err)
	}
	if outBuf.Len() != 0 {
		t.Fatalf("forged header emitted %d bytes", outBuf.Len())
	}
	if _, err := w2.Write(mustEncodeFrame(t, []byte("after-poison"))); !errors.Is(err, ErrRelayState) {
		t.Fatalf("write after poison: got %v, want ErrRelayState", err)
	}

	w3, _ := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, filepath.Join(tmp, "ok2"))
	defer w3.Close()
	if _, err := w3.Write([]byte{0, 0, 0, 0}); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("zero length frame: got %v, want ErrRelayValidation", err)
	}
	w4, _ := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, filepath.Join(tmp, "ok3"))
	defer w4.Close()
	var over [4]byte
	binary.BigEndian.PutUint32(over[:], uint32(MaxObjectBytes+1))
	if _, err := w4.Write(over[:]); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf(">128MiB frame: got %v, want ErrRelayValidation", err)
	}

	w5, _ := NewObjectWriter(nopWriteCloser{&bytes.Buffer{}}, filepath.Join(tmp, "ok4"), WithMaxObjectBytes(16))
	defer w5.Close()
	if _, err := w5.Publish(nil); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("empty publish: got %v, want ErrRelayValidation", err)
	}
	if _, err := w5.Publish(bytes.Repeat([]byte("x"), 17)); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("oversized publish: got %v, want ErrRelayValidation", err)
	}
}

func TestBuildRelayCommandValidation(t *testing.T) {
	cmd, err := BuildRelayCommand("/bin/relay", RelayOptions{
		SocketPath:  "/tmp/g.sock",
		ObjectsDir:  "/tmp/objs",
		VsockPort:   5000,
		IdleTimeout: "10s",
		MaxLifetime: "1h",
		MaxFrames:   500,
	})
	if err != nil {
		t.Fatalf("valid local relay command: %v", err)
	}
	want := []string{"/bin/relay", "--pooled", "--socket", "/tmp/g.sock", "--vsock-port", "5000", "--objects", "/tmp/objs", "--idle-timeout", "10s", "--max-lifetime", "1h", "--max-frames", "500"}
	if len(cmd) != len(want) {
		t.Fatalf("cmd len mismatch: got %v want %v", cmd, want)
	}
	for i := range want {
		if cmd[i] != want[i] {
			t.Fatalf("cmd[%d]: got %q want %q", i, cmd[i], want[i])
		}
	}

	if _, err := BuildRelayCommand("/bin/relay", RelayOptions{SocketPath: "/tmp/g.sock", ObjectsDir: "/tmp/o", Bucket: "b", Region: "us-east-1"}); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("mixed objects and S3: got %v, want ErrRelayValidation", err)
	}
	if _, err := BuildRelayCommand("/bin/relay", RelayOptions{SocketPath: "/tmp/g.sock", Bucket: "b"}); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("S3 missing region: got %v, want ErrRelayValidation", err)
	}
	if _, err := BuildRelayCommand("/bin/relay", RelayOptions{SocketPath: "/tmp/g.sock", Bucket: "b", Region: "us-east-1", ObjectPrefix: "../escape"}); !errors.Is(err, ErrRelayValidation) {
		t.Fatalf("invalid object prefix: got %v, want ErrRelayValidation", err)
	}
}

func TestGoRelayPooledWithObjectWriterAndRealGuestEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	relayBin := buildTestRelay(t)
	objDir := filepath.Join(t.TempDir(), "objects")
	if err := os.Mkdir(objDir, 0o700); err != nil {
		t.Fatalf("mkdir objects: %v", err)
	}

	snap := bytes.Repeat([]byte("RCSP\x01SEALED_SNAPSHOT_BYTES_"), 4096)
	snapSum := sha256.Sum256(snap)
	snapDigest := hex.EncodeToString(snapSum[:])

	sockDir, err := os.MkdirTemp("/tmp", "rzm-uds-*")
	if err != nil {
		t.Fatalf("mkdirtemp /tmp: %v", err)
	}
	defer os.RemoveAll(sockDir)
	sockPath := filepath.Join(sockDir, "guest.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer listener.Close()

	guestDone := make(chan error, 1)
	var guestReceived [][]byte
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			guestDone <- err
			return
		}
		defer conn.Close()
		for range 10 {
			f, err := ReadFrame(conn, MaxObjectBytes)
			if err != nil || f == nil {
				guestDone <- errors.New("short frames at mock guest")
				return
			}
			guestReceived = append(guestReceived, f)
		}
		for i := len(guestReceived) - 1; i >= 0; i-- {
			f := guestReceived[i]
			sum := sha256.Sum256(f)
			rep, _ := json.Marshal(map[string]any{"idx": i, "len": len(f), "sha256": hex.EncodeToString(sum[:])})
			if err := writeFrame(conn, rep); err != nil {
				guestDone <- err
				return
			}
		}
		eofFrame, err := ReadFrame(conn, MaxObjectBytes)
		if err != nil || eofFrame != nil {
			guestDone <- errors.New("expected clean EOF at mock guest")
			return
		}
		guestDone <- nil
	}()

	cmdArgs, err := BuildRelayCommand(relayBin, RelayOptions{
		SocketPath:  sockPath,
		ObjectsDir:  objDir,
		IdleTimeout: "10s",
	})
	if err != nil {
		t.Fatalf("BuildRelayCommand: %v", err)
	}
	inR, inW, _ := os.Pipe()
	outR, outW, _ := os.Pipe()
	var stderrBuf bytes.Buffer
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start relay: %v", err)
	}
	_ = inR.Close()
	_ = outW.Close()

	counting := &countingWriteCloser{inner: inW}
	writer, err := NewObjectWriter(counting, objDir)
	if err != nil {
		t.Fatalf("NewObjectWriter: %v", err)
	}
	if dig, err := writer.Publish(snap); err != nil || dig != snapDigest {
		t.Fatalf("Publish: dig=%s err=%v", dig, err)
	}
	openCtrl := []byte(`{"op":"open","vault":"v1","generation":1}`)
	if _, err := writer.Write(mustEncodeFrame(t, openCtrl)); err != nil {
		t.Fatalf("write openCtrl: %v", err)
	}
	var snapHdr [4]byte
	binary.BigEndian.PutUint32(snapHdr[:], uint32(len(snap)))
	if _, err := writer.Write(snapHdr[:]); err != nil {
		t.Fatalf("write snap hdr: %v", err)
	}
	if _, err := writer.Write(snap); err != nil {
		t.Fatalf("write snap body: %v", err)
	}
	for i := range 8 {
		msg, _ := json.Marshal(map[string]any{"op": "search", "seq": i})
		if _, err := writer.Write(mustEncodeFrame(t, msg)); err != nil {
			t.Fatalf("write search %d: %v", i, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close ObjectWriter: %v", err)
	}

	if writer.Stats().SubstitutedFrames != 1 || counting.written() >= int64(len(snap))/10 {
		t.Fatalf("raw snapshot traversed control stdin: stats=%+v wireBytes=%d", writer.Stats(), counting.written())
	}

	var replies []map[string]any
	for {
		raw, err := ReadFrame(outR, MaxRelayControlBytes)
		if err != nil {
			t.Fatalf("read relay stdout: %v", err)
		}
		if raw == nil {
			break
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal reply: %v", err)
		}
		replies = append(replies, m)
	}
	_ = outR.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("relay exited with error: %v stderr=%q", err, stderrBuf.String())
	}
	if err := <-guestDone; err != nil {
		t.Fatalf("mock guest failed: %v", err)
	}
	if len(guestReceived) != 10 || !bytes.Equal(guestReceived[0], openCtrl) || !bytes.Equal(guestReceived[1], snap) {
		t.Fatalf("mock guest did not receive exact raw snapshot bytes")
	}
	if len(replies) != 10 {
		t.Fatalf("expected 10 replies, got %d", len(replies))
	}

	pub, priv, _ := testSignerAndKey(t)
	cli := buildTestCLI(t)
	vaultKey, ct, probes := buildTestSnapshot(t, cli, "alpha", "r1", 4)

	sockDir2, _ := os.MkdirTemp("/tmp", "rzm-uds2-*")
	defer os.RemoveAll(sockDir2)
	sockPath2 := filepath.Join(sockDir2, "guest.sock")
	objDir2 := filepath.Join(sockDir2, "objects")
	_ = os.Mkdir(objDir2, 0o700)
	l2, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath2, Net: "unix"})
	if err != nil {
		t.Fatalf("listen unix 2: %v", err)
	}
	defer l2.Close()

	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:        pub,
		Recipient:     newInProcessTestRecipient(t),
		TmpDir:        t.TempDir(),
		VerifyScratch: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewPooledGuest 2: %v", err)
	}
	pgDone := make(chan struct{})
	go func() {
		defer close(pgDone)
		conn, err := l2.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = pg.ServeStdio(context.Background(), conn, conn)
	}()

	inR2, inW2, _ := os.Pipe()
	outR2, outW2, _ := os.Pipe()
	cmd2 := exec.Command(relayBin, "--pooled", "--socket", sockPath2, "--objects", objDir2)
	cmd2.Stdin = inR2
	cmd2.Stdout = outW2
	if err := cmd2.Start(); err != nil {
		t.Fatalf("start relay 2: %v", err)
	}
	_ = inR2.Close()
	_ = outW2.Close()

	ow2, err := NewObjectWriter(inW2, objDir2)
	if err != nil {
		t.Fatalf("NewObjectWriter 2: %v", err)
	}
	stream2 := NewObjectStream(outR2, ow2)
	guest2, err := New(context.Background(), stream2, priv)
	if err != nil {
		t.Fatalf("New over relay+ObjectStream: %v", err)
	}
	if err := guest2.Open(context.Background(), makeAssignment("relay-e2e", "alpha", "r1", "lease-1", 1, vaultKey, ct), noopAuthorize); err != nil {
		t.Fatalf("Open over relay+ObjectStream: %v", err)
	}
	if m := guest2.Metrics(); m.ObjectBytes != int64(len(ct)) {
		t.Fatalf("expected Metrics.ObjectBytes=%d, got %d", len(ct), m.ObjectBytes)
	}
	rep, err := guest2.Request(context.Background(), "u1", "search", probes[0].query, noopAuthorize)
	if err != nil || len(rep.Handles) != 1 {
		t.Fatalf("search over relay: rep=%+v err=%v", rep, err)
	}
	bodyRep, err := guest2.Request(context.Background(), "u1", "read", rep.Handles[0], noopAuthorize)
	if err != nil || !bytes.Equal(bodyRep.Body, probes[0].body) {
		t.Fatalf("read over relay mismatch: err=%v", err)
	}
	_ = guest2.Close()
	_ = cmd2.Wait()
	<-pgDone
	_ = pg.Close()
}

func TestGoRelayPooledTamperedSymlinkAndHostileGuestFailClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	relayBin := buildTestRelay(t)
	snap := bytes.Repeat([]byte("RCSP\x01GENUINE_CIPHERTEXT_"), 512)

	t.Run("tampered_staged_object", func(t *testing.T) {
		objDir := filepath.Join(t.TempDir(), "tamper")
		_ = os.Mkdir(objDir, 0o700)
		sockDir, _ := os.MkdirTemp("/tmp", "rzm-tamp-*")
		defer os.RemoveAll(sockDir)
		sockPath := filepath.Join(sockDir, "guest.sock")
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer l.Close()

		var guestGotFull atomic.Bool
		gDone := make(chan struct{})
		go func() {
			defer close(gDone)
			conn, err := l.AcceptUnix()
			if err != nil {
				return
			}
			defer conn.Close()
			if f, err := ReadFrame(conn, MaxObjectBytes); err == nil && f != nil {
				guestGotFull.Store(true)
			}
		}()

		inR, inW, _ := os.Pipe()
		outR, outW, _ := os.Pipe()
		var stderrBuf bytes.Buffer
		cmd := exec.Command(relayBin, "--pooled", "--socket", sockPath, "--objects", objDir)
		cmd.Stdin = inR
		cmd.Stdout = outW
		cmd.Stderr = &stderrBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start relay: %v", err)
		}
		_ = inR.Close()
		_ = outW.Close()

		w, _ := NewObjectWriter(inW, objDir)
		dig, err := w.Publish(snap)
		if err != nil {
			t.Fatalf("Publish: %v", err)
		}
		corrupted := append([]byte(nil), snap...)
		corrupted[len(corrupted)-1] ^= 0x01
		_ = os.WriteFile(filepath.Join(objDir, dig), corrupted, 0o600)

		_, _ = w.Write(mustEncodeFrame(t, snap))
		_ = w.Close()

		f, _ := ReadFrame(outR, MaxRelayControlBytes)
		_ = outR.Close()
		err = cmd.Wait()
		<-gDone
		if err == nil || f != nil || guestGotFull.Load() || !bytes.Contains(stderrBuf.Bytes(), []byte("sha256 mismatch")) {
			t.Fatalf("tampered staged object did not fail closed: err=%v frame=%v guestFull=%v stderr=%q", err, f != nil, guestGotFull.Load(), stderrBuf.String())
		}
	})

	t.Run("symlink_after_publish", func(t *testing.T) {
		tmp := t.TempDir()
		objDir := filepath.Join(tmp, "sym")
		_ = os.Mkdir(objDir, 0o700)
		outside := filepath.Join(tmp, "outside.bin")
		_ = os.WriteFile(outside, snap, 0o600)

		sockDir, _ := os.MkdirTemp("/tmp", "rzm-sym-*")
		defer os.RemoveAll(sockDir)
		sockPath := filepath.Join(sockDir, "guest.sock")
		l, _ := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
		defer l.Close()
		gDone := make(chan struct{})
		go func() {
			defer close(gDone)
			if conn, err := l.AcceptUnix(); err == nil {
				_, _ = io.Copy(io.Discard, conn)
				_ = conn.Close()
			}
		}()

		inR, inW, _ := os.Pipe()
		outR, outW, _ := os.Pipe()
		cmd := exec.Command(relayBin, "--pooled", "--socket", sockPath, "--objects", objDir)
		cmd.Stdin = inR
		cmd.Stdout = outW
		_ = cmd.Start()
		_ = inR.Close()
		_ = outW.Close()

		w, _ := NewObjectWriter(inW, objDir)
		dig, _ := w.Publish(snap)
		_ = os.Remove(filepath.Join(objDir, dig))
		_ = os.Symlink(outside, filepath.Join(objDir, dig))
		_, _ = w.Write(mustEncodeFrame(t, snap))
		_ = w.Close()

		f, _ := ReadFrame(outR, MaxRelayControlBytes)
		_ = outR.Close()
		err := cmd.Wait()
		<-gDone
		if err == nil || f != nil {
			t.Fatalf("symlink substitution did not fail closed: err=%v frame=%v", err, f != nil)
		}
	})

	t.Run("hostile_guest_headers", func(t *testing.T) {
		for _, badHdr := range []uint32{MaxRelayControlBytes + 1, ObjectRefHeader} {
			sockDir, _ := os.MkdirTemp("/tmp", "rzm-badg-*")
			sockPath := filepath.Join(sockDir, "guest.sock")
			l, _ := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
			gDone := make(chan struct{})
			go func(hdrVal uint32) {
				defer close(gDone)
				if conn, err := l.AcceptUnix(); err == nil {
					var hdr [4]byte
					binary.BigEndian.PutUint32(hdr[:], hdrVal)
					_, _ = conn.Write(append(hdr[:], []byte("abcd")...))
					_ = conn.Close()
				}
			}(badHdr)

			inR, inW, _ := os.Pipe()
			outR, outW, _ := os.Pipe()
			cmd := exec.Command(relayBin, "--pooled", "--socket", sockPath)
			cmd.Stdin = inR
			cmd.Stdout = outW
			_ = cmd.Start()
			_ = inR.Close()
			_ = outW.Close()

			f, _ := ReadFrame(outR, MaxRelayControlBytes)
			_ = inW.Close()
			_ = outR.Close()
			err := cmd.Wait()
			_ = l.Close()
			<-gDone
			_ = os.RemoveAll(sockDir)
			if err == nil || f != nil {
				t.Fatalf("hostile header 0x%x did not fail closed: err=%v", badHdr, err)
			}
		}
	})
}

func TestObjectWriterCloseDuringBlockedWriteNoDeadlock(t *testing.T) {
	ps := &partialStream{
		inner:    nopWriteCloser{&bytes.Buffer{}},
		writeHit: make(chan struct{}, 1),
		closeCh:  make(chan struct{}),
	}
	ps.blockOnW.Store(true)
	w, err := NewObjectWriter(ps, filepath.Join(t.TempDir(), "objs"))
	if err != nil {
		t.Fatalf("NewObjectWriter: %v", err)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := w.Write(mustEncodeFrame(t, []byte("hello")))
		writeDone <- err
	}()
	select {
	case <-ps.writeHit:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked write never started")
	}
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- w.Close()
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("ObjectWriter.Close deadlocked during blocked write")
	}
	select {
	case err := <-writeDone:
		if err == nil {
			t.Fatal("expected blocked Write to fail on Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Write did not return after Close")
	}
}

func TestReadFrameAndLargeMultiCandidateDivergence(t *testing.T) {
	if frame, err := ReadFrame(bytes.NewReader(nil), MaxRelayControlBytes); err != nil || frame != nil {
		t.Fatalf("ReadFrame clean EOF: frame=%v err=%v", frame, err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0, 1}), MaxRelayControlBytes); !errors.Is(err, ErrRelay) {
		t.Fatalf("ReadFrame truncated header: got %v, want ErrRelay", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0, 0, 0, 5, 'a', 'b'}), MaxRelayControlBytes); !errors.Is(err, ErrRelay) {
		t.Fatalf("ReadFrame truncated payload: got %v, want ErrRelay", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0xFF, 0xFF, 0xFF, 0xFF}), MaxRelayControlBytes); !errors.Is(err, ErrRelay) {
		t.Fatalf("ReadFrame reserved header: got %v, want ErrRelay", err)
	}

	objDir := filepath.Join(t.TempDir(), "multi_large")
	buf := &bytes.Buffer{}
	w, err := NewObjectWriter(nopWriteCloser{buf}, objDir)
	if err != nil {
		t.Fatalf("NewObjectWriter: %v", err)
	}
	defer w.Close()

	size := 17 * 1024 * 1024
	snapA := bytes.Repeat([]byte("A"), size)
	snapB := append([]byte(nil), snapA...)
	snapB[5*1024*1024] = 'B'
	if _, err := w.Publish(snapA); err != nil {
		t.Fatalf("Publish A: %v", err)
	}
	if _, err := w.Publish(snapB); err != nil {
		t.Fatalf("Publish B: %v", err)
	}

	divergent := append([]byte(nil), snapB...)
	divergent[9*1024*1024] = 'C'
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(size))
	if _, err := w.Write(hdr[:]); err != nil {
		t.Fatalf("write hdr: %v", err)
	}
	step := 4 * 1024 * 1024
	for off := 0; off < size; off += step {
		end := min(off+step, size)
		if _, err := w.Write(divergent[off:end]); err != nil {
			t.Fatalf("write chunk %d: %v", off, err)
		}
	}
	if buf.Len() != 4+size || !bytes.Equal(buf.Bytes()[4:], divergent) {
		t.Fatalf("multi-candidate >16MiB divergence replay mismatch: got %d bytes", buf.Len())
	}
}
