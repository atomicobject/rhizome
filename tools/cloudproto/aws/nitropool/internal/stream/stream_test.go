package stream

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateAddresses(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"0.0.0.0:3000", "[::]:3000", "8.8.8.8:80", "example.org:443", "127.0.0.1:0", "169.254.169.254:80"} {
		if _, err := Address(addr); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	for _, addr := range []string{"10.0.0.1:443", "127.0.0.1:443", "[fd00::1]:443"} {
		if _, err := Address(addr); err != nil {
			t.Error(err)
		}
	}
}

func TestPersistentFirecrackerConnection(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("/tmp", "nitro-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	const run = "rzm-0123456789ab"
	const handle = run + "-p-123456789abc"
	if err := os.Mkdir(filepath.Join(dir, handle), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: filepath.Join(dir, handle, "v.sock")})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	deadline := time.Now().Add(3 * time.Second)
	ln.SetDeadline(deadline)
	client, server := net.Pipe()
	defer client.Close()
	client.SetDeadline(deadline)
	go bridge(t.Context(), server, run, dir)
	if _, err := io.WriteString(client, handle+"\n"); err != nil {
		t.Fatal(err)
	}
	guest, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	guest.SetDeadline(deadline)
	r := bufio.NewReader(guest)
	if line, err := r.ReadString('\n'); err != nil || line != "CONNECT 5000\n" {
		t.Fatalf("vsock connect %q %v", line, err)
	}
	if _, err := io.WriteString(guest, "OK 5000\n"); err != nil {
		t.Fatal(err)
	}
	copyFrame := func(dst io.Reader, src io.Writer, frame string) {
		t.Helper()
		if _, err := io.WriteString(src, frame); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(frame))
		if _, err := io.ReadFull(dst, got); err != nil || string(got) != frame {
			t.Fatalf("frame %q %v", got, err)
		}
	}
	copyFrame(client, guest, "\x00\x00\x00\x05hello")
	copyFrame(r, client, "\x00\x00\x00\x03\xff\n\x00")
	copyFrame(client, guest, "\x00\x00\x00\x02\x00\x80")
}
