package experiment

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/mailbox"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestMailboxUsesSharedBudgetAndExpectedOwner(t *testing.T) {
	const account = "000000000000"
	const bucket = "rzm-000000000000-000000000000-work"
	b := NewBudget(time.Now())
	var calls int
	b.client.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Amz-Expected-Bucket-Owner") != account || !strings.HasPrefix(r.URL.Host, bucket+".s3.") {
			t.Fatal("wrong owner or endpoint")
		}
		calls++
		body := ""
		status := 200
		switch {
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/objects/alpha/"):
			data, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(data, []byte("encrypted")) {
				t.Fatal("altered upload")
			}
		case r.Method == "PUT" && r.URL.Path == "/mail/alpha/in/boot":
		case r.Method == "GET" && r.URL.Path == "/mail/alpha/out/not-yet":
			body = "<Error><Code>NoSuchKey</Code></Error>"
			status = 404
		default:
			t.Fatal("unexpected mailbox operation", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Header: make(http.Header)}, nil
	})
	cfg := aws.Config{Region: Region, HTTPClient: b, Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "fixture", SecretAccessKey: "fixture"}, nil
	})}
	f := trials.Fixture{Vault: "alpha", Ciphertext: []byte("encrypted")}
	m, err := newTarget(t.Context(), cfg, bucket, account, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.reset(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := storeFromConfig(cfg, account, bucket)
	if _, err = s.GetObject(t.Context(), mailbox.GetObjectInput{Bucket: bucket, Key: "mail/alpha/out/not-yet"}); !errors.Is(err, mailbox.ErrObjectNotFound) {
		t.Fatal(err)
	}
	if _, err = s.GetObject(t.Context(), mailbox.GetObjectInput{Bucket: "other", Key: "x"}); !errors.Is(err, ErrSafety) {
		t.Fatal(err)
	}
	if b.Usage().Attempts != 3 || calls != 3 {
		t.Fatal(b.Usage(), calls)
	}
}
