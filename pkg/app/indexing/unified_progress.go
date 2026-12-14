package indexing

import (
	"strings"
	"sync"
)

const (
	unifiedProgressTotal = 1000
	mainPhaseEnd         = 950
	finalDrainEnd        = 978
	streamFlushEnd       = 982
	anchorScopesEnd      = 986
	metadataSyncEnd      = 989
	ontologyEnd          = 992
	graphEnd             = 994
	finalPhaseEnd        = unifiedProgressTotal
)

type integratedProgress struct {
	base    ProgressBar
	verbose bool

	mu       sync.Mutex
	segStart int
	segEnd   int
	lastDone int
}

func newIntegratedProgress(base ProgressBar, verbose bool) *integratedProgress {
	p := &integratedProgress{
		base:    withProgressBar(base),
		verbose: verbose,
		segEnd:  mainPhaseEnd,
	}
	p.updateLabelAndProgress("Indexing code", 0, unifiedProgressTotal)
	return p
}

func (p *integratedProgress) Println(msg string) {
	if p == nil {
		return
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	if p.verbose || strings.Contains(strings.ToLower(msg), "warning") {
		p.base.Println(msg)
	}
}

func (p *integratedProgress) Update(done, total int) {
	if p == nil {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	overall := p.segStart
	if total > 0 && p.segEnd > p.segStart {
		span := p.segEnd - p.segStart
		if done < 0 {
			done = 0
		}
		if done > total {
			done = total
		}
		overall = p.segStart + (done*span)/total
	}
	if overall < p.lastDone {
		overall = p.lastDone
	}
	p.lastDone = overall
	p.base.Update(overall, unifiedProgressTotal)
}

func (p *integratedProgress) setLabel(label string) {
	if setter, ok := p.base.(interface{ SetLabel(string) }); ok {
		setter.SetLabel(label)
	}
}

func (p *integratedProgress) updateLabelAndProgress(label string, done, total int) {
	label = strings.TrimSpace(label)
	if updater, ok := p.base.(interface{ SetLabelAndUpdate(string, int, int) }); ok {
		updater.SetLabelAndUpdate(label, done, total)
		return
	}
	if label != "" {
		p.setLabel(label)
	}
	p.base.Update(done, total)
}

func (p *integratedProgress) SetStage(label string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updateLabelAndProgress(label, p.lastDone, unifiedProgressTotal)
}

func (p *integratedProgress) SetSegment(start, end int) {
	if p == nil {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > unifiedProgressTotal {
		end = unifiedProgressTotal
	}
	p.segStart = start
	p.segEnd = end
	if p.lastDone < start {
		p.lastDone = start
		p.base.Update(p.lastDone, unifiedProgressTotal)
	}
}

func (p *integratedProgress) Finish(label string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.segStart = finalPhaseEnd
	p.segEnd = finalPhaseEnd
	p.lastDone = unifiedProgressTotal
	p.updateLabelAndProgress(label, unifiedProgressTotal, unifiedProgressTotal)
}

func (p *integratedProgress) AdvanceTo(label string, value int) {
	if p == nil {
		return
	}
	if value < 0 {
		value = 0
	}
	if value > unifiedProgressTotal {
		value = unifiedProgressTotal
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastDone < value {
		p.lastDone = value
	}
	done := p.lastDone
	p.segStart = done
	p.segEnd = done
	p.updateLabelAndProgress(label, done, unifiedProgressTotal)
}
