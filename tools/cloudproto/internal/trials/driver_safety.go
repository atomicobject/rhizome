package trials

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// CheckTransport verifies no raw or base64-encoded canary leaks into wire or log bytes.
func CheckTransport(payload []byte, canaries [][]byte) error {
	for _, token := range canaries {
		if len(token) == 0 {
			continue
		}
		if bytes.Contains(payload, token) {
			return fmt.Errorf("%w: canary in relay traffic", ErrCanaryLeak)
		}
		encoded := make([]byte, base64.StdEncoding.EncodedLen(len(token)))
		base64.StdEncoding.Encode(encoded, token)
		if bytes.Contains(payload, encoded) {
			return fmt.Errorf("%w: canary in relay traffic", ErrCanaryLeak)
		}
	}
	return nil
}

type LogGroupInfo struct {
	Name string
	ARN  string
}

// LogClient inspects run-owned cloud log groups for canary leaks.
type LogClient interface {
	FindLogGroup(ctx context.Context, name string) (LogGroupInfo, error)
	LogGroupTags(ctx context.Context, arn string) (map[string]string, error)
	ScanLogEvents(ctx context.Context, name string, visit func(message string) error) error
}

func CheckLogs(ctx context.Context, logs LogClient, runID string, fixtures []Fixture) (int, error) {
	if logs == nil || strings.TrimSpace(runID) == "" {
		return 0, fmt.Errorf("%w: log client and run ID are required", ErrInvalidInput)
	}
	groups := []string{
		runID + "-authorizer-logs",
		runID + "-authorizer-always-allow-logs",
		"/aws/lambda/" + runID + "-expiry-cleanup",
	}
	var markers [][]byte
	for _, fix := range fixtures {
		keyCopy := make([]byte, len(fix.Key))
		copy(keyCopy, fix.Key[:])
		markers = append(markers, keyCopy)
		if len(fix.Probes) > 0 {
			markers = append(markers, fix.Probes[0].Body, []byte(fix.Probes[0].Query))
		}
	}

	scanned := 0
	for _, name := range groups {
		entry, err := logs.FindLogGroup(ctx, name)
		if err != nil {
			return scanned, err
		}
		if entry.Name != name {
			return scanned, errors.New("unexpected log group name")
		}
		arn := strings.TrimSuffix(entry.ARN, ":*")
		tags, err := logs.LogGroupTags(ctx, arn)
		if err != nil {
			return scanned, err
		}
		if tags["RunId"] != runID {
			return scanned, errors.New("unexpected log group owner")
		}
		err = logs.ScanLogEvents(ctx, name, func(message string) error {
			if checkErr := CheckTransport([]byte(message), markers); checkErr != nil {
				return checkErr
			}
			scanned++
			return nil
		})
		if err != nil {
			return scanned, err
		}
	}
	return scanned, nil
}

type TransferMetrics struct {
	Exchanges          int64
	S3Gets             int64
	S3Puts             int64
	BindMS             float64
	InPutMS            float64
	OutPollMS          float64
	SubstitutedRefs    int64
	SubstitutedBytes   int64
	RelayGuestMS       float64
	RelayObjectFetchMS float64
	RelayObjectBytes   int64
	RelayTotalMS       float64
}

// CheckTransferDelta verifies snapshot transfer chunk and byte counts across
// cold opens (expectedBytes > 0) and warm reads (expectedBytes == 0).
func CheckTransferDelta(before, after TransferMetrics, expectedBytes int64) (TransferMetrics, error) {
	if expectedBytes < 0 {
		return TransferMetrics{}, fmt.Errorf("%w: expected bytes must be >= 0", ErrInvalidInput)
	}
	refs := after.SubstitutedRefs - before.SubstitutedRefs
	size := after.SubstitutedBytes - before.SubstitutedBytes
	wantRefs := int64(0)
	if expectedBytes > 0 {
		wantRefs = (expectedBytes + DefaultChunkBytes - 1) / DefaultChunkBytes
	}
	if refs != wantRefs || size != expectedBytes {
		return TransferMetrics{}, fmt.Errorf("%w: unexpected snapshot transfer", ErrVerification)
	}
	return TransferMetrics{
		Exchanges:          after.Exchanges - before.Exchanges,
		S3Gets:             after.S3Gets - before.S3Gets,
		S3Puts:             after.S3Puts - before.S3Puts,
		BindMS:             round3(after.BindMS - before.BindMS),
		InPutMS:            round3(after.InPutMS - before.InPutMS),
		OutPollMS:          round3(after.OutPollMS - before.OutPollMS),
		SubstitutedRefs:    refs,
		SubstitutedBytes:   size,
		RelayGuestMS:       round3(after.RelayGuestMS - before.RelayGuestMS),
		RelayObjectFetchMS: round3(after.RelayObjectFetchMS - before.RelayObjectFetchMS),
		RelayObjectBytes:   after.RelayObjectBytes - before.RelayObjectBytes,
		RelayTotalMS:       round3(after.RelayTotalMS - before.RelayTotalMS),
	}, nil
}
