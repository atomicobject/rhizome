package publisher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (p *Publisher) statFingerprint() string {
	var b strings.Builder

	var scan func(base, prefix string, skipTop map[string]struct{})
	scan = func(base, prefix string, skipTop map[string]struct{}) {
		entries, err := os.ReadDir(base)
		if err != nil {
			fmt.Fprintf(&b, "err|%s\n", prefix)
			return
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			if prefix == "" {
				if _, skip := skipTop[name]; skip {
					continue
				}
			}
			rel := name
			if prefix != "" {
				rel = prefix + "/" + name
			}
			full := filepath.Join(base, name)
			info, err := os.Lstat(full)
			if err != nil {
				fmt.Fprintf(&b, "err|%s\n", rel)
				continue
			}
			m := statFingerprintMeta(info)
			fmt.Fprintf(&b, "f|%s|%d|%d|%d|%d|%d\n", rel, m.mode, m.size, m.mtimeNS, m.ctimeNS, m.ino)
			if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
				scan(full, rel, nil)
			}
		}
	}

	scan(p.tree, "", map[string]struct{}{".git": {}})

	gitDir := filepath.Join(p.tree, ".git")
	gitPaths := []string{"HEAD", "index", "packed-refs", "info/attributes", "info/exclude"}
	gitPaths = append(gitPaths, gitStateFiles...)
	for _, relGit := range gitPaths {
		info, err := os.Lstat(filepath.Join(gitDir, filepath.FromSlash(relGit)))
		if err != nil {
			continue
		}
		m := statFingerprintMeta(info)
		fmt.Fprintf(&b, "g|%s|%d|%d|%d|%d\n", relGit, m.mode, m.size, m.mtimeNS, m.ino)
	}
	if info, err := os.Lstat(p.baselinePath); err == nil {
		m := statFingerprintMeta(info)
		fmt.Fprintf(&b, "s|baseline|%d|%d|%d|%d\n", m.mode, m.size, m.mtimeNS, m.ino)
	}
	refsDir := filepath.Join(gitDir, "refs")
	if info, err := os.Lstat(refsDir); err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
		scan(refsDir, ".git/refs", nil)
	}
	for _, relOrigin := range []string{"packed-refs", "refs/heads/" + p.branch} {
		info, err := os.Lstat(filepath.Join(p.mirror, filepath.FromSlash(relOrigin)))
		if err != nil {
			continue
		}
		m := statFingerprintMeta(info)
		fmt.Fprintf(&b, "o|%s|%d|%d|%d\n", relOrigin, m.size, m.mtimeNS, m.ino)
	}
	return b.String()
}

func obsKey(obs Observation) string {
	return obs.Status + "\x00" + obs.Head + "\x00" + obs.OriginHead + "\x00" +
		strings.Join(obs.Reasons, ",") + "\x00" + strings.Join(obs.ChangedPaths, ",")
}

func cloneObservation(obs Observation) Observation {
	out := obs
	if len(obs.Reasons) > 0 {
		out.Reasons = append([]string(nil), obs.Reasons...)
	}
	if len(obs.ChangedPaths) > 0 {
		out.ChangedPaths = append([]string(nil), obs.ChangedPaths...)
	}
	return out
}

func (p *Publisher) recordObservation(obs Observation) {
	copied := cloneObservation(obs)
	p.watchMu.Lock()
	p.lastObs = &copied
	close(p.watchNotify)
	p.watchNotify = make(chan struct{})
	p.watchMu.Unlock()
}

func (p *Publisher) LastObservation() (Observation, bool) {
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	if p.lastObs == nil {
		return Observation{}, false
	}
	return cloneObservation(*p.lastObs), true
}

func (p *Publisher) OnObservation(fn func(Observation)) {
	if fn == nil {
		return
	}
	p.watchMu.Lock()
	p.watchCBs = append(p.watchCBs, fn)
	p.watchMu.Unlock()
}

func (p *Publisher) startTreeWatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	initialObs, _ := p.Observe(ctx)
	initialFP := p.statFingerprint()
	initialKey := obsKey(initialObs)

	p.watchMu.Lock()
	p.watchCancel = cancel
	p.watchDone = done
	p.watchMu.Unlock()

	go func() {
		defer close(done)
		lastFP := initialFP
		lastKey := initialKey
		ticker := time.NewTicker(p.watchInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			fp := p.statFingerprint()
			if fp == lastFP {
				continue
			}
			obs, err := p.Observe(ctx)
			if err != nil {
				continue
			}
			lastFP = fp
			key := obsKey(obs)
			if key != lastKey {
				lastKey = key
				p.watchMu.Lock()
				cbs := make([]func(Observation), len(p.watchCBs))
				copy(cbs, p.watchCBs)
				p.watchMu.Unlock()
				for _, cb := range cbs {
					cb(cloneObservation(obs))
				}
			}
		}
	}()
}

func (p *Publisher) stopTreeWatcher() {
	p.watchMu.Lock()
	cancel := p.watchCancel
	done := p.watchDone
	p.watchCancel = nil
	p.watchDone = nil
	p.watchCBs = nil
	p.watchMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (p *Publisher) WaitForStatus(ctx context.Context, expected string) (Observation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		p.watchMu.Lock()
		obs := p.lastObs
		notify := p.watchNotify
		p.watchMu.Unlock()

		if obs != nil && obs.Status == expected {
			return cloneObservation(*obs), nil
		}
		select {
		case <-ctx.Done():
			last := ""
			if obs != nil {
				last = obs.Status
			}
			return Observation{}, fmt.Errorf("publisher: timed out waiting for status %q (last: %q): %w", expected, last, ctx.Err())
		case <-notify:
		}
	}
}
