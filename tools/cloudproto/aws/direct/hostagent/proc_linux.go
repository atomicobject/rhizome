//go:build linux

package hostagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func parseProcCmdline(raw []byte) []string {
	raw = bytes.TrimRight(raw, "\x00")
	if len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(raw, []byte{0})
	args := make([]string, len(parts))
	for i, p := range parts {
		args[i] = string(p)
	}
	return args
}

func parseProcStat(raw string) (state string, startTime string, ok bool) {
	lastParen := strings.LastIndexByte(raw, ')')
	if lastParen < 0 || lastParen+1 >= len(raw) {
		return "", "", false
	}
	fields := strings.Fields(raw[lastParen+1:])
	if len(fields) < 20 {
		return "", "", false
	}
	return fields[0], fields[19], true
}

func inspectProcessOS(pid int) (procInfo, error) {
	if pid <= 0 {
		return procInfo{PID: pid, Alive: false}, nil
	}
	procDir := fmt.Sprintf("/proc/%d", pid)
	fi, err := os.Stat(procDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		return procInfo{PID: pid}, err
	}
	var uid uint32
	var uidValid bool
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		uid = st.Uid
		uidValid = true
	}

	statRaw, err := os.ReadFile(procDir + "/stat")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		return procInfo{PID: pid, Alive: true, UID: uid, UIDValid: uidValid}, err
	}
	state, startTime, ok := parseProcStat(string(statRaw))
	if !ok {
		return procInfo{PID: pid, Alive: true, UID: uid, UIDValid: uidValid}, errors.New("malformed /proc stat")
	}
	if state == "Z" || state == "X" {
		return procInfo{PID: pid, Alive: false}, nil
	}

	cmdRaw, err := os.ReadFile(procDir + "/cmdline")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return procInfo{PID: pid, Alive: false}, nil
		}
		return procInfo{PID: pid, Alive: true, UID: uid, UIDValid: uidValid, StartTime: startTime}, err
	}

	return procInfo{
		PID:       pid,
		Alive:     true,
		UID:       uid,
		UIDValid:  uidValid,
		Args:      parseProcCmdline(cmdRaw),
		StartTime: startTime,
	}, nil
}

func listLiveProcessesOS() ([]procInfo, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	myUID := uint32(os.Geteuid())
	var out []procInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		info, err := inspectProcessOS(pid)
		if err != nil {
			// Skip unreadable processes owned by another UID; fail closed on our own UID.
			if info.UIDValid && info.UID != myUID {
				continue
			}
			if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
				if myUID != 0 {
					continue
				}
			}
			return nil, err
		}
		if info.Alive {
			out = append(out, info)
		}
	}
	return out, nil
}
