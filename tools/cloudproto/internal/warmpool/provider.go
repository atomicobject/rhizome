package warmpool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type LocalHostProvider struct {
	mu       sync.Mutex
	capacity *HostCapacity
	prefix   string
	seq      int
	byToken  map[string]string
	hosts    map[string]HostInfo
}

var (
	_ HostProvider = (*LocalHostProvider)(nil)
	_ HostLister   = (*LocalHostProvider)(nil)
)

func NewLocalHostProvider(capacity *HostCapacity, prefix string) *LocalHostProvider {
	if prefix == "" {
		prefix = "host"
	}
	var capCopy *HostCapacity
	if capacity != nil {
		c := *capacity
		capCopy = &c
	}
	return &LocalHostProvider{
		capacity: capCopy,
		prefix:   prefix,
		byToken:  make(map[string]string),
		hosts:    make(map[string]HostInfo),
	}
}

func (l *LocalHostProvider) LaunchHost(ctx context.Context, clientToken string) (HostInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return HostInfo{}, err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if existingID, ok := l.byToken[clientToken]; ok {
		if info, exists := l.hosts[existingID]; exists {
			return cloneHostInfo(info), nil
		}
	}
	l.seq++
	hostID := fmt.Sprintf("%s-%d", l.prefix, l.seq)
	info := HostInfo{
		HostID:      hostID,
		State:       "ready",
		ClientToken: clientToken,
		Capacity:    cloneCapacity(l.capacity),
	}
	l.byToken[clientToken] = hostID
	l.hosts[hostID] = info
	return cloneHostInfo(info), nil
}

func (l *LocalHostProvider) TerminateHost(ctx context.Context, hostID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if info, ok := l.hosts[hostID]; ok {
		info.State = "terminated"
		l.hosts[hostID] = info
	}
	return nil
}

func (l *LocalHostProvider) ListHosts(ctx context.Context) ([]HostInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	out := make([]HostInfo, 0, len(l.hosts))
	for _, info := range l.hosts {
		out = append(out, cloneHostInfo(info))
	}
	return out, nil
}

func cloneCapacity(c *HostCapacity) *HostCapacity {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

func cloneHostInfo(info HostInfo) HostInfo {
	info.Capacity = cloneCapacity(info.Capacity)
	return info
}

type LaunchTokenStore struct {
	path         string
	ioMu         sync.Mutex
	savedVersion uint64
}

type persistedLaunchState struct {
	LaunchSeq int                          `json:"launch_seq"`
	Launches  map[string]LaunchTokenRecord `json:"launches"`
}

func NewLaunchTokenStore(path string) *LaunchTokenStore {
	return &LaunchTokenStore{path: path}
}

func (s *LaunchTokenStore) Path() string {
	return s.path
}

func (s *LaunchTokenStore) Load() (int, map[string]LaunchTokenRecord, error) {
	if s.path == "" {
		return 0, make(map[string]LaunchTokenRecord), nil
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, make(map[string]LaunchTokenRecord), nil
		}
		return 0, nil, err
	}
	var raw persistedLaunchState
	if err := json.Unmarshal(data, &raw); err != nil {
		return 0, nil, fmt.Errorf("parse launch token store %s: %w", s.path, err)
	}
	records := make(map[string]LaunchTokenRecord, len(raw.Launches))
	for key, rec := range raw.Launches {
		if rec.ClientToken == "" {
			rec.ClientToken = key
		}
		if rec.Status == "" {
			rec.Status = LaunchDispatched
		}
		records[key] = rec
	}
	return raw.LaunchSeq, records, nil
}

// Snapshots are ordered under the pool lock. Disk writes can arrive out
// of order, including confirmations for the very same launch sequence.
func (s *LaunchTokenStore) save(snapshot launchSnapshot) error {
	if s.path == "" {
		return nil
	}
	payload, err := json.MarshalIndent(persistedLaunchState{
		LaunchSeq: snapshot.seq,
		Launches:  snapshot.records,
	}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	if snapshot.version <= s.savedVersion {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	s.savedVersion = snapshot.version

	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
