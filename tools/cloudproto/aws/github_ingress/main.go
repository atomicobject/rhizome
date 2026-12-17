package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

const (
	defaultConnectTimeout = 2 * time.Second
	defaultReadTimeout    = 3 * time.Second
	defaultClientTimeout  = 5 * time.Second
	defaultMaxAttempts    = 2
)

type runtimeHandler struct {
	mu      sync.Mutex
	adapter *ingress.LambdaAdapter
	initFn  func(context.Context) (*ingress.LambdaAdapter, error)
}

func newRuntimeHandler(initFn func(context.Context) (*ingress.LambdaAdapter, error)) *runtimeHandler {
	return &runtimeHandler{initFn: initFn}
}

func (h *runtimeHandler) Handle(ctx context.Context, raw json.RawMessage) (ingress.LambdaResponse, error) {
	adapter, err := h.getAdapter(ctx)
	if err != nil {
		return ingress.LambdaStatusResponse(http.StatusServiceUnavailable), nil
	}
	return adapter.HandleEvent(ctx, raw), nil
}

func (h *runtimeHandler) getAdapter(ctx context.Context) (*ingress.LambdaAdapter, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.adapter != nil {
		return h.adapter, nil
	}
	adapter, err := h.initFn(ctx)
	if err != nil {
		return nil, err
	}
	h.adapter = adapter
	return h.adapter, nil
}

func newDefaultHTTPClient() *http.Client {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: defaultConnectTimeout}).DialContext,
		TLSHandshakeTimeout:   defaultConnectTimeout,
		ResponseHeaderTimeout: defaultReadTimeout,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   4,
	}
	return &http.Client{
		Timeout:   defaultClientTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func newDefaultAdapter(ctx context.Context) (*ingress.LambdaAdapter, error) {
	initCtx, cancel := context.WithTimeout(ctx, defaultClientTimeout)
	defer cancel()

	cfg, err := config.LoadDefaultConfig(
		initCtx,
		config.WithHTTPClient(newDefaultHTTPClient()),
		config.WithRetryMode(aws.RetryModeStandard),
		config.WithRetryMaxAttempts(defaultMaxAttempts),
	)
	if err != nil {
		return nil, err
	}
	sqsClient := sqs.NewFromConfig(cfg)
	secretsClient := secretsmanager.NewFromConfig(cfg)
	return BuildAdapter(initCtx, os.LookupEnv, sqsClient, secretsClient, time.Now)
}

func main() {
	rt := newRuntimeHandler(newDefaultAdapter)
	lambda.Start(rt.Handle)
}
