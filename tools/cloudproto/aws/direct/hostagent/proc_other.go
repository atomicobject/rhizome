//go:build !linux

package hostagent

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func splitLeadingFields(line string, n int) ([]string, string, bool) {
	fields := make([]string, 0, n)
	rest := line
	for i := 0; i < n; i++ {
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			return nil, "", false
		}
		idx := strings.IndexAny(rest, " \t")
		if idx < 0 {
			fields = append(fields, rest)
			rest = ""
			if i < n-1 {
				return nil, "", false
			}
			break
		}
		fields = append(fields, rest[:idx])
		rest = rest[idx:]
	}
	return fields, strings.TrimSpace(rest), true
}

func parsePSInspectLine(line string) (uid uint32, stat, lstart, command string, ok bool) {
	// Format: uid stat Mon DD HH:MM:SS YYYY command... (7 leading tokens: uid, stat, 5 lstart tokens)
	fields, rest, ok := splitLeadingFields(line, 7)
	if !ok {
		return 0, "", "", "", false
	}
	u, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil {
		return 0, "", "", "", false
	}
	return uint32(u), fields[1], strings.Join(fields[2:7], " "), rest, true
}

func inspectProcessOS(pid int) (procInfo, error) {
	if pid <= 0 {
		return procInfo{PID: pid, Alive: false}, nil
	}
	if err := syscall.Kill(pid, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		if errors.Is(err, syscall.EPERM) {
			return procInfo{PID: pid, Alive: true, UIDValid: false}, nil
		}
		return procInfo{PID: pid}, err
	}

	out, err := exec.Command("ps", "-ww", "-o", "uid=,stat=,lstart=,command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		if kErr := syscall.Kill(pid, 0); errors.Is(kErr, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		return procInfo{PID: pid, Alive: true}, err
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		if kErr := syscall.Kill(pid, 0); errors.Is(kErr, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		return procInfo{PID: pid, Alive: true}, errors.New("empty ps output for live pid")
	}
	uid, stat, lstart, cmdline, ok := parsePSInspectLine(line)
	if !ok {
		return procInfo{PID: pid, Alive: true}, errors.New("malformed ps output")
	}
	if strings.HasPrefix(stat, "Z") {
		return procInfo{PID: pid, Alive: false}, nil
	}
	return procInfo{
		PID:       pid,
		Alive:     true,
		UID:       uid,
		UIDValid:  true,
		Cmdline:   cmdline,
		StartTime: lstart,
	}, nil
}

func listLiveProcessesOS() ([]procInfo, error) {
	out, err := exec.Command("ps", "-e", "-ww", "-o", "pid=,uid=,stat=,command=").Output()
	if err != nil {
		return nil, err
	}
	var procs []procInfo
	for _, rawLine := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields, cmdline, ok := splitLeadingFields(line, 3)
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		u, err := strconv.ParseUint(fields[1], 10, 32)
		if err != nil {
			continue
		}
		if strings.HasPrefix(fields[2], "Z") {
			continue
		}
		procs = append(procs, procInfo{
			PID:      pid,
			Alive:    true,
			UID:      uint32(u),
			UIDValid: true,
			Cmdline:  cmdline,
		})
	}
	return procs, nil
}
