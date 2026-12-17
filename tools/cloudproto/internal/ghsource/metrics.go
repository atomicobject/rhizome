package ghsource

import (
	"maps"
	"time"
)

func (c *Client) Calls() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.callsByEndpoint))
	maps.Copy(out, c.callsByEndpoint)
	return out
}

func (c *Client) Metrics() Metrics {
	c.mu.Lock()
	defer c.mu.Unlock()
	byKind := make(map[string]int, len(c.callsByKind))
	maps.Copy(byKind, c.callsByKind)
	byEndpoint := make(map[string]int, len(c.callsByEndpoint))
	maps.Copy(byEndpoint, c.callsByEndpoint)
	return Metrics{
		CallsTotal:          c.callsTotal,
		CallsByKind:         byKind,
		CallsByEndpoint:     byEndpoint,
		AuthorizeChecks:     c.authorizeChecks,
		AuthorizeAllowed:    c.authorizeAllowed,
		AuthorizeDenied:     c.authorizeDenied,
		AuthorizeErrors:     c.authorizeErrors,
		TipChecks:           c.tipChecks,
		FetchCalls:          c.fetchCalls,
		RateLimitHits:       c.rateLimitHits,
		LastRateLimitLimit:  c.lastRLLimit,
		HasRateLimitLimit:   c.hasRLLimit,
		LastRateLimitRemain: c.lastRLRemain,
		HasRateLimitRemain:  c.hasRLRemain,
		LastRateLimitReset:  c.lastRLReset,
		HasRateLimitReset:   c.hasRLReset,
		LastCheckLatency:    c.lastCheckLatency,
		HasLastCheckLatency: c.hasCheckLatency,
		TotalCheckLatency:   c.totalCheckLatency,
	}
}

func (c *Client) ResetMetrics() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.callsTotal = 0
	clear(c.callsByKind)
	clear(c.callsByEndpoint)
	c.authorizeChecks = 0
	c.authorizeAllowed = 0
	c.authorizeDenied = 0
	c.authorizeErrors = 0
	c.tipChecks = 0
	c.fetchCalls = 0
	c.rateLimitHits = 0
	c.lastRLLimit = 0
	c.hasRLLimit = false
	c.lastRLRemain = 0
	c.hasRLRemain = false
	c.lastRLReset = 0
	c.hasRLReset = false
	c.lastCheckLatency = 0
	c.hasCheckLatency = false
	c.totalCheckLatency = 0
}

func (c *Client) recordAuthorizeOutcome(elapsed time.Duration, err error, isUnavailable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastCheckLatency = elapsed
	c.hasCheckLatency = true
	c.totalCheckLatency += elapsed
	if err == nil {
		c.authorizeAllowed++
		return
	}
	c.authorizeDenied++
	if isUnavailable {
		c.authorizeErrors++
	}
}
