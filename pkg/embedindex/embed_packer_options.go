package embedindex

import "time"

const (
	defaultCodeEmbedPackerMaxTexts = 256
	defaultCodeEmbedPackerMaxBytes = 192 << 10
	defaultCodeEmbedPackerMinTexts = 128
	defaultCodeEmbedPackerMaxWait  = 200 * time.Millisecond
)

// FullScanAdaptivePackerFloor is the default adaptive dispatch floor for full scans.
const FullScanAdaptivePackerFloor = 512

// EmbedPackerOptions controls staged embedding request packing.
type EmbedPackerOptions struct {
	// FlushOnSubmit packs a complete derived plan to request limits and flushes
	// its final packet when submitted, including at the shared physical node.
	FlushOnSubmit bool
	// MaxTexts is the hard text-count ceiling for one provider request.
	MaxTexts int
	// MaxBytes is the hard approximate byte ceiling for one provider request.
	MaxBytes int
	// MinTexts is the normal dispatch floor while slots are available.
	MinTexts int
	// AdaptiveMinTexts is the larger floor used after warmup on full-scan lanes.
	AdaptiveMinTexts int
	// MaxWait bounds latency when a batch cannot reach MinTexts.
	MaxWait time.Duration
}

func normalizeEmbedPackerOptions(opts EmbedPackerOptions) EmbedPackerOptions {
	if opts.MaxTexts <= 0 {
		opts.MaxTexts = defaultCodeEmbedPackerMaxTexts
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultCodeEmbedPackerMaxBytes
	}
	if opts.MinTexts <= 0 {
		opts.MinTexts = defaultCodeEmbedPackerMinTexts
	}
	if opts.MinTexts > opts.MaxTexts {
		opts.MinTexts = opts.MaxTexts
	}
	if opts.AdaptiveMinTexts < 0 {
		opts.AdaptiveMinTexts = 0
	}
	if opts.MaxWait <= 0 {
		opts.MaxWait = defaultCodeEmbedPackerMaxWait
	}
	return opts
}

// Leave one request per provider slot ready for the next wave. Keep the
// existing backlog ceilings, allowing at least one complete request so a
// flush-on-submit packer can always make progress.
func (opts EmbedPackerOptions) readyFull(slots, texts, bytes int) bool {
	return texts >= max(opts.MaxTexts, min(16384, slots*opts.MaxTexts)) ||
		bytes >= max(opts.MaxBytes, min(32<<20, slots*opts.MaxBytes))
}
