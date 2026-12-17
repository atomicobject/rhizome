// Package stream connects a controller to a single pooled Firecracker data socket.
package stream

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
)

const handshakeTimeout = 10 * time.Second

func Address(raw string) (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(raw)
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || !(addr.Addr().IsPrivate() || addr.Addr().IsLoopback()) {
		return netip.AddrPort{}, errors.New("stream requires a private or loopback IP and port")
	}
	return addr, nil
}

func TLS(caFile, certFile, keyFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("empty stream CA")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}, nil
}

func Dial(ctx context.Context, cfg *tls.Config, address netip.AddrPort, handle string) (net.Conn, error) {
	if err := hostagent.ValidateHandle(handle); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	d := tls.Dialer{Config: cfg}
	conn, err := d.DialContext(ctx, "tcp", address.String())
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	if err = conn.SetWriteDeadline(deadline); err == nil {
		_, err = io.WriteString(conn, handle+"\n")
	}
	if err == nil {
		err = conn.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func Serve(ctx context.Context, cfg *tls.Config, addr netip.AddrPort, run string) error {
	ln, err := tls.Listen("tcp", addr.String(), cfg)
	if err != nil {
		return err
	}
	defer ln.Close()
	defer context.AfterFunc(ctx, func() { ln.Close() })()
	slots := make(chan struct{}, 16)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				bridge(ctx, conn, run, hostagent.DefaultRunDir)
			}()
		default:
			conn.Close()
		}
	}
}

func bridge(ctx context.Context, conn net.Conn, run, dir string) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if conn.SetDeadline(time.Now().Add(handshakeTimeout)) != nil {
		return
	}
	line, err := hostagent.RecvLineBounded(conn, 98)
	if err != nil {
		return
	}
	handle := strings.TrimSuffix(string(line), "\n")
	if hostagent.ValidateHandle(handle) != nil || !strings.HasPrefix(handle, run+"-p-") {
		return
	}
	socket := filepath.Join(dir, handle, "v.sock")
	guest, err := hostagent.DialFirecrackerVsock(ctx, socket, hostagent.VsockDataPort, handshakeTimeout)
	if err != nil {
		return
	}
	defer guest.Close()
	if conn.SetDeadline(time.Time{}) != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(guest, conn); done <- struct{}{} }()
	go func() { io.Copy(conn, guest); done <- struct{}{} }()
	select {
	case <-ctx.Done():
	case <-done:
	}
}
