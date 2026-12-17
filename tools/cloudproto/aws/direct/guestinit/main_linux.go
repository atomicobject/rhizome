//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	afVsock        = 40
	vmaddrCidAny   = 0xFFFFFFFF
	tmpfsMagic     = 0x01021994
	sysFinitModule = 273
	sysInitModule  = 105
)

type sockaddrVM struct {
	Family    uint16
	Reserved1 uint16
	Port      uint32
	CID       uint32
	Flags     uint8
	Zero      [3]uint8
}

type vsockConn struct {
	file *os.File
}

func (c *vsockConn) Read(p []byte) (int, error)  { return c.file.Read(p) }
func (c *vsockConn) Write(p []byte) (int, error) { return c.file.Write(p) }
func (c *vsockConn) Close() error                { return c.file.Close() }

type vsockListener struct {
	fd        int
	closeOnce sync.Once
	closeErr  error
}

func listenVsock(port uint32) (*vsockListener, error) {
	fd, err := syscall.Socket(afVsock, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("socket(AF_VSOCK): %w", err)
	}
	sa := sockaddrVM{
		Family: afVsock,
		Port:   port,
		CID:    vmaddrCidAny,
	}
	_, _, errno := syscall.Syscall(
		syscall.SYS_BIND,
		uintptr(fd),
		uintptr(unsafe.Pointer(&sa)),
		unsafe.Sizeof(sa),
	)
	if errno != 0 {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("bind(AF_VSOCK port=%d): %w", port, errno)
	}
	if err := syscall.Listen(fd, 8); err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("listen(AF_VSOCK port=%d): %w", port, err)
	}
	return &vsockListener{fd: fd}, nil
}

func (l *vsockListener) Accept() (io.ReadWriteCloser, error) {
	for {
		nfd, _, errno := syscall.Syscall6(
			syscall.SYS_ACCEPT4,
			uintptr(l.fd),
			0,
			0,
			uintptr(syscall.SOCK_CLOEXEC),
			0,
			0,
		)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return nil, errno
		}
		return &vsockConn{file: os.NewFile(nfd, "vsock")}, nil
	}
}

func (l *vsockListener) Close() error {
	l.closeOnce.Do(func() {
		_ = syscall.Shutdown(l.fd, syscall.SHUT_RDWR)
		l.closeErr = syscall.Close(l.fd)
	})
	return l.closeErr
}

func mountEssential(tmpfsMiB int) error {
	mounts := []struct {
		src, target, fstype, data string
		flags                     uintptr
	}{
		{"proc", "/proc", "proc", "", syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC},
		{"sysfs", "/sys", "sysfs", "", syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC},
		{"devtmpfs", "/dev", "devtmpfs", "mode=0755", syscall.MS_NOSUID},
		{
			"tmpfs",
			"/tmp",
			"tmpfs",
			fmt.Sprintf("size=%dm,mode=1777", tmpfsMiB),
			syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC,
		},
	}
	for _, m := range mounts {
		_ = os.MkdirAll(m.target, 0o755)
		if err := syscall.Mount(m.src, m.target, m.fstype, m.flags, m.data); err != nil {
			if !errors.Is(err, syscall.EBUSY) {
				return fmt.Errorf("mount %s on %s: %w", m.fstype, m.target, err)
			}
		}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs("/tmp", &st); err != nil {
		return fmt.Errorf("statfs /tmp: %w", err)
	}
	if uint64(st.Type) != tmpfsMagic {
		return fmt.Errorf("/tmp is not tmpfs (magic=0x%x)", st.Type)
	}
	swaps, err := os.ReadFile("/proc/swaps")
	if err != nil {
		return fmt.Errorf("read /proc/swaps: %w", err)
	}
	return VerifyNoSwap(swaps)
}

func loadKernelModule(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open module %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	empty := []byte{0}
	_, _, errno := syscall.Syscall(
		sysFinitModule,
		f.Fd(),
		uintptr(unsafe.Pointer(&empty[0])),
		0,
	)
	if errno == 0 || errno == syscall.EEXIST {
		return nil
	}
	if errno == syscall.ENOSYS {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return fmt.Errorf("read module %s: %w", path, rerr)
		}
		if len(data) == 0 {
			return fmt.Errorf("empty module %s", path)
		}
		_, _, errno2 := syscall.Syscall(
			sysInitModule,
			uintptr(unsafe.Pointer(&data[0])),
			uintptr(len(data)),
			uintptr(unsafe.Pointer(&empty[0])),
		)
		if errno2 == 0 || errno2 == syscall.EEXIST {
			return nil
		}
		return fmt.Errorf("init_module %s: %w", path, errno2)
	}
	return fmt.Errorf("finit_module %s: %w", path, errno)
}

func waitForDevice(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("device %s did not appear within %s", path, timeout)
}

func poweroff() {
	_ = syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	os.Exit(1)
}

func startZombieReaper(protectedPID func() int) {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, syscall.SIGCHLD)
	go func() {
		for range ch {
			for {
				var status syscall.WaitStatus
				pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
				if pid <= 0 || err != nil {
					break
				}
				_ = protectedPID()
			}
		}
	}()
}

func run() error {
	rawCfg, err := os.ReadFile("/etc/rhizome-guest.json")
	if err != nil {
		return fmt.Errorf("read /etc/rhizome-guest.json: %w", err)
	}
	cfg, err := ParseConfig(rawCfg)
	if err != nil {
		return err
	}
	if err := mountEssential(cfg.TmpfsMiB); err != nil {
		return err
	}
	for _, mod := range cfg.Modules {
		if err := loadKernelModule(filepath.Join("/modules", mod)); err != nil {
			return err
		}
	}
	if err := waitForDevice("/dev/nsm", 5*time.Second); err != nil {
		return err
	}
	if _, err := os.Stat("/recipient"); err != nil {
		return fmt.Errorf("/recipient missing: %w", err)
	}

	session, err := StartGuestSession("/cloudguest", cfg, nil)
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()

	if os.Getpid() == 1 {
		startZombieReaper(session.PID)
	}

	dataLn, err := listenVsock(cfg.VsockPort)
	if err != nil {
		return err
	}
	defer func() { _ = dataLn.Close() }()

	healthLn, err := listenVsock(cfg.HealthPort)
	if err != nil {
		return err
	}
	defer func() { _ = healthLn.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		<-session.Done()
		cancel()
		_ = dataLn.Close()
		_ = healthLn.Close()
	}()

	go func() {
		for {
			conn, err := healthLn.Accept()
			if err != nil {
				return
			}
			_, nsmErr := os.Stat("/dev/nsm")
			resp := map[string]any{
				"status":           "ok",
				"nsm":              nsmErr == nil,
				"cloudguest_alive": session.Alive(),
			}
			if cfg.Pooled {
				resp["pooled"] = true
				resp["claimed"] = session.Claimed()
			}
			payload, _ := json.Marshal(resp)
			_, _ = conn.Write(append(payload, '\n'))
			_ = conn.Close()
		}
	}()

	if cfg.Pooled {
		return session.ServePooled(ctx, dataLn)
	}

	var connMu sync.Mutex
	var activeCancel context.CancelFunc

	for {
		conn, err := dataLn.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		connMu.Lock()
		if activeCancel != nil {
			activeCancel()
		}
		connCtx, cCancel := context.WithCancel(ctx)
		activeCancel = cCancel
		connMu.Unlock()

		go func(c io.ReadWriteCloser, cc context.Context, stop context.CancelFunc) {
			defer stop()
			_ = session.ServeStream(cc, c)
		}(conn, connCtx, cCancel)
	}
}

func main() {
	err := run()
	if os.Getpid() == 1 {
		poweroff()
	}
	if err != nil {
		os.Exit(1)
	}
}
