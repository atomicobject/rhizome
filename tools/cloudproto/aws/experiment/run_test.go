package experiment

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

type recorder struct {
	phases []string
	fail   string
	cancel context.CancelFunc
	budget *Budget
}

func (r *recorder) at(ctx context.Context, phase string) error {
	r.phases = append(r.phases, phase)
	if phase == r.fail {
		r.cancel()
		return ErrLimit
	}
	return ctx.Err()
}
func (r *recorder) Install(ctx context.Context) error { return r.at(ctx, "install") }
func (r *recorder) Rehearse(ctx context.Context) (Inventory, error) {
	return Inventory{Pending: []string{"2026-12-31"}}, r.at(ctx, "rehearse")
}
func (r *recorder) Create(ctx context.Context) error { return r.at(ctx, "create") }
func (r *recorder) Close(ctx context.Context) (Inventory, error) {
	if err := r.budget.limits.Check(trials.BudgetCheck{Size: trials.MaxBytes + 1}); err != nil {
		return Inventory{}, err
	}
	return Inventory{Removed: r.fail != "residue"}, r.at(ctx, "close")
}

func TestLifecycle(t *testing.T) {
	for _, stage := range []string{"preflight", "install", "rehearse", "create", "work", "close", "residue", ""} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := &recorder{fail: stage, cancel: cancel}
			var events []Event
			trial := Trial{
				Preflight: func(ctx context.Context, o Options, b *Budget) error { return r.at(ctx, "preflight") },
				Guard:     func(id string, b *Budget) (Guard, error) { r.budget = b; return r, nil },
				Work: func(ctx context.Context, id string, b *Budget) error {
					if !runID.MatchString(id) {
						t.Fatal(id)
					}
					return r.at(ctx, "work")
				},
				Record: func(e Event) error { events = append(events, e); return nil },
			}
			if err := trial.Run(ctx, Options{Account: "000000000000", Runtime: "direct"}); (err == nil) != (stage == "") {
				t.Fatal(err)
			}
			var want []string
			for _, p := range []string{"preflight", "install", "rehearse", "create", "work"} {
				want = append(want, p)
				if stage == p {
					break
				}
			}
			if stage != "preflight" {
				want = append(want, "close")
				if events[len(events)-1].Phase != "cleanup" {
					t.Fatal(events)
				}
			}
			if !reflect.DeepEqual(want, r.phases) {
				t.Fatal(r.phases)
			}
		})
	}
}

type mockTransport func(*http.Request) (*http.Response, error)

func (m mockTransport) RoundTrip(req *http.Request) (*http.Response, error) { return m(req) }

func TestSharedBudget(t *testing.T) {
	b := NewBudget(time.Now())
	calls := 0
	b.client.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, ContentLength: 2, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	b.limits = trials.NewLimits(trials.LimitsConfig{MaxRequests: 2})
	call := func(host string) error {
		req, _ := http.NewRequestWithContext(t.Context(), "POST", "https://"+host+"/", strings.NewReader("a"))
		res, err := b.Do(req)
		if res != nil {
			_ = res.Body.Close()
		}
		return err
	}
	for _, h := range []string{"example.invalid", "s3.eu-west-1.amazonaws.com", "sts.us-east-1.amazonaws.com.evil.invalid"} {
		if !errors.Is(call(h), ErrSafety) {
			t.Fatal(h)
		}
	}
	for _, h := range []string{"sts.us-east-1.amazonaws.com", "bucket.s3.us-east-1.amazonaws.com"} {
		if err := call(h); err != nil {
			t.Fatal(err)
		}
	}
	if call("iam.amazonaws.com") == nil || calls != 2 || b.Usage().Bytes < 6 {
		t.Fatal(calls, b.Usage())
	}
	b.beginCleanup()
	if call("iam.amazonaws.com") != nil || b.StartReader(t.Context()) == nil {
		t.Fatal("cleanup mode")
	}
	if NewBudget(time.Now().Add(-Lifetime)).StartReader(t.Context()) == nil {
		t.Fatal("limits")
	}
}

func TestAdmissionAndPrivateRecovery(t *testing.T) {
	const a = "000000000000"
	const endpoint = "https://sts.us-east-1.amazonaws.com"
	const principal = "arn:aws:iam::000000000000:user/test"
	if VerifyPrincipal(a, a, principal, Region, endpoint) != nil || ComparisonCents() >= 2500 {
		t.Fatal("preflight")
	}
	for _, bad := range []string{"arn:aws:iam::000000000000:root", "arn:aws:iam::100000000000:user/test", ""} {
		if VerifyPrincipal(a, a, bad, Region, endpoint) == nil {
			t.Fatal(bad)
		}
	}
	if VerifyPrincipal(a, a, principal, Region, endpoint+".invalid") == nil || VerifyPrincipal(a, a, principal, "eu-west-1", endpoint) == nil {
		t.Fatal("endpoint bypass")
	}
	path := filepath.Join(t.TempDir(), "trial")
	if ValidateArtifacts(path) == nil {
		t.Fatal("empty directory accepted")
	}
	e := Event{Run: "rzm-1234567890ab", Phase: "starting"}
	log := Journal(path)
	if err := log(e); err != nil {
		t.Fatal(err)
	}
	if err := log(Event{Run: "../x"}); err == nil {
		t.Fatal("invalid ID")
	}
	name := filepath.Join(path, e.Run+".jsonl")
	f, err := os.Stat(name)
	if err != nil || f.Mode().Perm() != 0600 {
		t.Fatal(err)
	}
	if err = os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("outside", name); err != nil {
		t.Fatal(err)
	}
	if err = log(e); err == nil {
		t.Fatal("symlink")
	}
}

func TestDockerConfigurationDoesNotInheritRegistryCredentials(t *testing.T) {
	source := t.TempDir()
	t.Setenv("DOCKER_CONFIG", source)
	if err := os.WriteFile(filepath.Join(source, "config.json"), []byte(`{"credsStore":"host"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "private")
	if err := dockerConfig(dst, "000000000000"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "config.json"))
	if err != nil || string(data) != `{"auths":{"000000000000.dkr.ecr.us-east-1.amazonaws.com":{}}}` || os.Getenv("DOCKER_CONFIG") != source {
		t.Fatal("registry not isolated")
	}
}
