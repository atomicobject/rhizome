package modelbroker

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestRejectBeforeForward(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*fixture, *envelope)
		resign bool
	}{
		{"guest forgery", func(_ *fixture, e *envelope) { e.Guest[0] ^= 1 }, false},
		{"issuer forgery", func(_ *fixture, e *envelope) { e.Issuer[0] ^= 1 }, false},
		{"copied grant", func(_ *fixture, e *envelope) { e.Guest = nil }, false},
		{"changed question", func(_ *fixture, e *envelope) { e.Grant.Turn.Question += "!" }, false},
		{"changed context", func(_ *fixture, e *envelope) { e.Grant.Turn.Context += "!" }, false},
		{"cross vault", func(_ *fixture, e *envelope) { e.Grant.Turn.Vault += "!" }, true},
		{"wrong audience", func(_ *fixture, e *envelope) { e.Grant.Audience += "!" }, true},
		{"stale revision", func(_ *fixture, e *envelope) { e.Grant.Turn.Revision += "!" }, true},
		{"replaced lease", func(_ *fixture, e *envelope) { e.Grant.Turn.Lease += "!" }, true},
		{"replaced guest", func(f *fixture, e *envelope) {
			t := f.turn
			t.GuestKey = f.b.issuer
			f.db.bindings = AuthorityBindings(t)
		}, false},
		{"subject revoked", func(_ *fixture, e *envelope) { e.Grant.Turn.Epoch++ }, true},
		{"session expired", func(_ *fixture, e *envelope) { e.Grant.Turn.Session += "!" }, true},
		{"consent revoked", func(f *fixture, _ *envelope) {
			for pk := range f.db.bindings {
				if strings.HasPrefix(pk, "session/") {
					delete(f.db.bindings, pk)
				}
			}
		}, false},
		{"expired", func(_ *fixture, e *envelope) { e.Grant.Issued -= 31; e.Grant.Expires -= 31 }, true},
		{"future", func(_ *fixture, e *envelope) { e.Grant.Issued += 30; e.Grant.Expires += 30 }, true},
		{"long ttl", func(_ *fixture, e *envelope) { e.Grant.Expires++ }, true},
		{"wrong key", func(f *fixture, _ *envelope) { f.b.secrets = fakeSecrets{f.b.secret, "wrong"} }, false},
		{"subject exhausted", func(f *fixture, _ *envelope) { f.db.spent["user/"+fingerprint(f.turn.Subject)] = f.b.subjectLimit }, false},
		{"global exhausted", func(f *fixture, _ *envelope) { f.db.spent["global"] = f.b.globalLimit }, false},
		{"cost exceeds limit", func(f *fixture, _ *envelope) { f.b.subjectLimit = 1 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			e := f.captureGrant()
			tc.mutate(f, &e)
			if tc.resign {
				digest := e.Grant.digest(payload(e.Grant.Turn))
				e.Issuer = ed25519.Sign(f.issuer, append([]byte(issuerDomain), digest[:]...))
				e.Guest, _ = f.sign(t.Context(), digest)
			}
			raw, _ := json.Marshal(e)
			if answer, err := f.b.Handle(lambdaContext(t.Context()), raw); err != denied || answer != "" || f.calls.Load() != 0 || len(f.db.seen) != 0 {
				t.Fatal("accepted invalid turn")
			}
		})
	}
}

func TestRejectOverridesAndDirectInvocation(t *testing.T) {
	f := setup(t)
	f.captureGrant()
	if _, err := f.b.Handle(t.Context(), f.raw); err == nil {
		t.Fatal("missing alias")
	}
	for _, field := range []string{"model", "effort", "endpoint", "tools", "store", "Grant"} {
		altered := append([]byte(`{"`+field+`":"override",`), f.raw[1:]...)
		if _, err := f.b.Handle(lambdaContext(t.Context()), altered); err == nil {
			t.Fatal(field)
		}
	}
	if f.calls.Load() != 0 {
		t.Fatal("forwarded")
	}
}

func TestConcurrentReplayAndSpend(t *testing.T) {
	for _, mode := range []string{"replay", "subject", "global"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.captureGrant()
			first := f.raw
			switch mode {
			case "subject":
				f.b.subjectLimit = reserveCost(len(payload(f.turn)))
				f.captureGrant()
			case "global":
				f.b.globalLimit = reserveCost(len(payload(f.turn)))
				f.b.subjectLimit = f.b.globalLimit
				f.turn.Subject = "ao-another"
				f.turn.Session = "session-02"
				for k, v := range AuthorityBindings(f.turn) {
					f.db.bindings[k] = v
				}
				f.captureGrant()
			}
			var wg sync.WaitGroup
			for _, raw := range [][]byte{first, f.raw} {
				wg.Go(func() { _, _ = f.b.Handle(lambdaContext(t.Context()), raw) })
			}
			wg.Wait()
			if f.calls.Load() != 1 || len(f.db.seen) != 1 {
				t.Fatalf("forwarded %d", f.calls.Load())
			}
		})
	}
}

func TestRejectProviderResponses(t *testing.T) {
	for name, reply := range map[string]string{
		"redirect":       syntheticResponse,
		"error":          "private evidence",
		"oversize":       strings.Repeat("x", 256<<10+1),
		"overlong":       strings.Replace(syntheticResponse, "A & B", strings.Repeat("x", 32<<10+1), 1),
		"wrong model":    strings.Replace(syntheticResponse, model, "other", 1),
		"tool":           strings.Replace(syntheticResponse, "reasoning", "function_call", 1),
		"missing usage":  strings.Replace(syntheticResponse, "usage", "unknown", 1),
		"input ceiling":  strings.NewReplacer("37", "100000", "41", "100004").Replace(syntheticResponse),
		"output ceiling": strings.NewReplacer(":4,", ":4097,", ":41}", ":4134}").Replace(syntheticResponse),
		"partial":        strings.Replace(syntheticResponse, "completed", "incomplete", 1),
		"control":        strings.Replace(syntheticResponse, "A & B", `a\u0000`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.reply = reply
			if name == "redirect" {
				f.status = 307
			}
			if name == "error" {
				f.status = 500
			}
			answer, err := f.client.Ask(context.Background(), f.turn, f.sign, allow)
			if err != denied || answer != "" || f.calls.Load() != 1 || len(f.db.seen) != 1 {
				t.Fatal("unexpected response or retry")
			}
		})
	}
}
