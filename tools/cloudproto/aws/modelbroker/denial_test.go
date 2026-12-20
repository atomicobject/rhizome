package modelbroker

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

type hookSecrets struct {
	fakeSecrets
	onDescribe func()
}

func (s hookSecrets) DescribeSecret(ctx context.Context, in *secretsmanager.DescribeSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error) {
	if s.onDescribe != nil {
		s.onDescribe()
	}
	return s.fakeSecrets.DescribeSecret(ctx, in, opts...)
}

func TestRejectBeforeForward(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		mutate  func(*fixture, *envelope)
		resign  bool
		approve bool
	}{
		{"guest forgery", func(_ *fixture, e *envelope) { e.Guest[0] ^= 1 }, false, true},
		{"issuer forgery", func(_ *fixture, e *envelope) { e.Issuer[0] ^= 1 }, false, true},
		{"copied grant", func(_ *fixture, e *envelope) { e.Guest = nil }, false, true},
		{"changed question", func(_ *fixture, e *envelope) { e.Grant.Turn.Question += "!" }, false, true},
		{"changed context", func(_ *fixture, e *envelope) { e.Grant.Turn.Context += "!" }, false, true},
		{"wrong audience", func(_ *fixture, e *envelope) { e.Grant.Audience += "!" }, true, true},
		{"replaced guest key with issuer", func(f *fixture, e *envelope) { e.Grant.Turn.GuestKey = f.b.issuer }, true, true},
		{"expired", func(_ *fixture, e *envelope) { e.Grant.Issued -= 31; e.Grant.Expires -= 31 }, true, true},
		{"future", func(_ *fixture, e *envelope) { e.Grant.Issued += 30; e.Grant.Expires += 30 }, true, true},
		{"long ttl", func(_ *fixture, e *envelope) { e.Grant.Expires++ }, true, true},
		{"wrong key", func(f *fixture, _ *envelope) { f.b.secrets = fakeSecrets{f.b.secret, "wrong"} }, false, true},
		{"subject exhausted", func(f *fixture, _ *envelope) { f.db.spent["user/"+fingerprint(f.turn.Subject)] = f.b.subjectLimit }, false, true},
		{"global exhausted", func(f *fixture, _ *envelope) { f.db.spent["global"] = f.b.globalLimit }, false, true},
		{"cost exceeds limit", func(f *fixture, _ *envelope) { f.b.subjectLimit = 1 }, false, true},
		{"absent authority", func(_ *fixture, _ *envelope) {}, false, false},
		{"preexisting challenge row", func(f *fixture, e *envelope) {
			f.db.authority[challengeKey(e.Grant.Nonce)] = attributes{"pk": str(challengeKey(e.Grant.Nonce))}
		}, false, false},
		{"tampered grant digest", func(f *fixture, e *envelope) {
			f.db.putHook = func(_ string, item attributes) {
				item["grantDigest"] = str(strings.Repeat("a", 64))
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(approvalUntilMs(time.Now(), e.Grant.Expires))
			}
		}, false, false},
		{"tampered challenge value", func(f *fixture, e *envelope) {
			f.db.putHook = func(_ string, item attributes) {
				item["challenge"] = str(strings.Repeat("b", 64))
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(approvalUntilMs(time.Now(), e.Grant.Expires))
			}
		}, false, false},
		{"approved false", func(f *fixture, e *envelope) {
			f.db.putHook = func(_ string, item attributes) {
				item["approved"] = &types.AttributeValueMemberBOOL{Value: false}
				item["approvedUntilMs"] = number(approvalUntilMs(time.Now(), e.Grant.Expires))
			}
		}, false, false},
		{"tampered approval exceeds 3s", func(f *fixture, _ *envelope) {
			f.db.putHook = func(_ string, item attributes) {
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(time.Now().Add(4 * time.Second).UnixMilli())
			}
		}, false, false},
		{"tampered approval exceeds grant expiry", func(f *fixture, e *envelope) {
			base := time.Unix(e.Grant.Expires-1, 0)
			f.b.now = func() time.Time { return base }
			f.db.putHook = func(_ string, item attributes) {
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(e.Grant.Expires*1000 + 1)
			}
		}, false, false},
		{"stale approval", func(f *fixture, _ *envelope) {
			f.db.putHook = func(_ string, item attributes) {
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(time.Now().Add(-10 * time.Millisecond).UnixMilli())
			}
		}, false, false},
		{"approval expired before reserve", func(f *fixture, _ *envelope) {
			now := time.Now()
			var clock atomic.Int64
			clock.Store(now.UnixMilli())
			f.b.now = func() time.Time { return time.UnixMilli(clock.Load()) }
			f.db.putHook = func(_ string, item attributes) {
				item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
				item["approvedUntilMs"] = number(now.Add(2 * time.Second).UnixMilli())
			}
			f.b.secrets = hookSecrets{
				fakeSecrets: fakeSecrets{f.b.secret, f.b.key},
				onDescribe:  func() { clock.Store(now.Add(3 * time.Second).UnixMilli()) },
			}
		}, false, false},
		{"challenge deleted before reserve", func(f *fixture, e *envelope) {
			f.approveOnPut(time.Now(), e.Grant.Expires)
			f.db.beforeTransact = func() {
				f.db.mu.Lock()
				delete(f.db.authority, challengeKey(e.Grant.Nonce))
				f.db.mu.Unlock()
			}
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			e := f.captureGrant()
			if tc.approve {
				f.approveOnPut(time.Now(), e.Grant.Expires)
			}
			tc.mutate(f, &e)
			if tc.resign {
				digest := e.Grant.digest(payload(e.Grant.Turn))
				e.Issuer = ed25519.Sign(f.issuer, append([]byte(issuerDomain), digest[:]...))
				e.Guest, _ = f.sign(t.Context(), digest)
			}
			raw, _ := json.Marshal(e)
			if answer, err := f.b.Handle(lambdaContext(t.Context()), raw); err != denied || answer != "" || f.calls.Load() != 0 || len(f.db.seen) != 0 {
				t.Fatalf("accepted invalid turn: answer=%q err=%v calls=%d seen=%d", answer, err, f.calls.Load(), len(f.db.seen))
			}
		})
	}
}

func TestClientRejectsTamperedChallengeAndCancellation(t *testing.T) {
	t.Parallel()
	t.Run("tampered digest in challenge row", func(t *testing.T) {
		f := setup(t)
		var authCalls atomic.Int32
		f.db.putHook = func(_ string, item attributes) {
			item["grantDigest"] = str(strings.Repeat("f", 64))
		}
		answer, err := f.client.Ask(t.Context(), f.turn, f.sign, func(context.Context) error {
			authCalls.Add(1)
			return nil
		})
		if err != denied || answer != "" || f.calls.Load() != 0 || len(f.db.seen) != 0 {
			t.Fatalf("expected denial, got answer=%q err=%v calls=%d", answer, err, f.calls.Load())
		}
		// Should stop at digest check before calling authorize(ctx) a 3rd time.
		if authCalls.Load() != 2 {
			t.Fatalf("expected 2 authorize calls before tampered digest check, got %d", authCalls.Load())
		}
	})

	t.Run("pre-approved challenge row rejected by client", func(t *testing.T) {
		f := setup(t)
		f.db.putHook = func(_ string, item attributes) {
			item["approved"] = &types.AttributeValueMemberBOOL{Value: true}
			item["approvedUntilMs"] = number(time.Now().Add(time.Second).UnixMilli())
		}
		answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
		if err != denied || answer != "" {
			t.Fatalf("expected client to reject pre-approved challenge, got answer=%q err=%v", answer, err)
		}
	})

	t.Run("spoofed 200 without challenge", func(t *testing.T) {
		f := setup(t)
		f.invokeOverride = func(_ context.Context, _ *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
			return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte(`"A & B"`)}, nil
		}
		answer, err := f.client.Ask(t.Context(), f.turn, f.sign, allow)
		if err != denied || answer != "" || f.calls.Load() != 0 {
			t.Fatalf("accepted spoofed invocation without challenge: answer=%q err=%v", answer, err)
		}
	})

	t.Run("cancelled context mid-invocation", func(t *testing.T) {
		f := setup(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var authCalls atomic.Int32
		answer, err := f.client.Ask(ctx, f.turn, f.sign, func(callCtx context.Context) error {
			if authCalls.Add(1) == 3 {
				cancel()
				return callCtx.Err()
			}
			return nil
		})
		if err != denied || answer != "" || f.calls.Load() != 0 || len(f.db.seen) != 0 {
			t.Fatalf("accepted cancelled invocation: answer=%q err=%v calls=%d", answer, err, f.calls.Load())
		}
	})
}

func TestRejectOverridesAndDirectInvocation(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	t.Run("replay", func(t *testing.T) {
		f := setup(t)
		e := f.captureGrant()
		f.approveOnPut(time.Now(), e.Grant.Expires)
		raw := f.raw
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { _, _ = f.b.Handle(lambdaContext(t.Context()), raw) })
		}
		wg.Wait()
		if f.calls.Load() != 1 || len(f.db.seen) != 1 {
			t.Fatalf("forwarded %d", f.calls.Load())
		}
		// Delayed replay of the same signed grant must also fail even if re-approved.
		if _, err := f.b.Handle(lambdaContext(t.Context()), raw); err != denied || f.calls.Load() != 1 {
			t.Fatalf("accepted delayed replay: err=%v calls=%d", err, f.calls.Load())
		}
	})

	for _, mode := range []string{"subject", "global"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			cost := reserveCost(len(payload(f.turn)))
			turn2 := f.turn
			if mode == "subject" {
				f.b.subjectLimit = cost
			} else {
				f.b.globalLimit = cost
				f.b.subjectLimit = cost
				turn2.Subject = "ao-another"
				turn2.Session = "session-02"
			}
			var wg sync.WaitGroup
			for _, turn := range []modelcall.Turn{f.turn, turn2} {
				wg.Go(func() { _, _ = f.client.Ask(t.Context(), turn, f.sign, allow) })
			}
			wg.Wait()
			if f.calls.Load() != 1 || len(f.db.seen) != 1 {
				t.Fatalf("forwarded %d", f.calls.Load())
			}
		})
	}
}

func TestRejectProviderResponses(t *testing.T) {
	t.Parallel()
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
