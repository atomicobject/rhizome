package hostagent

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type awsS3Downloader struct{}

func NewAWSS3Downloader() S3Downloader {
	return &awsS3Downloader{}
}

func newHardenedS3HTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("S3 HTTP redirects are disabled")
		},
	}
}

func (d *awsS3Downloader) GetObject(ctx context.Context, bucket, key, region string) (io.ReadCloser, error) {
	if bucket == "" || key == "" || region == "" {
		return nil, errors.New("bucket, key, and region are required")
	}
	cfg, err := config.LoadDefaultConfig(
		ctx,
		config.WithRegion(region),
		config.WithHTTPClient(newHardenedS3HTTPClient()),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg)
	out, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func DownloadVerifiedS3(ctx context.Context, dl S3Downloader, bucket, key, region, destPath, expectedSHA256 string, mode os.FileMode) (string, error) {
	if err := ValidateSHA256(expectedSHA256); err != nil {
		return "", err
	}
	if dl == nil {
		return "", &StartError{Stage: "image_fetch"}
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", &StartError{Stage: "image_fetch"}
	}
	if st, err := os.Lstat(destPath); err == nil && st.Mode().IsRegular() {
		if actual, err := SHA256File(destPath); err == nil && actual == expectedSHA256 {
			if mode != 0 {
				_ = os.Chmod(destPath, mode)
			}
			return destPath, nil
		}
	}

	dlCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	body, err := dl.GetObject(dlCtx, bucket, key, region)
	if err != nil {
		return "", &StartError{Stage: "image_fetch"}
	}
	defer func() { _ = body.Close() }()

	tmp := destPath + ".tmp"
	if mode == 0 {
		mode = 0o600
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return "", &StartError{Stage: "image_fetch"}
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), body)
	syncErr := f.Sync()
	closeErr := f.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return "", &StartError{Stage: "image_fetch"}
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expectedSHA256 {
		_ = os.Remove(tmp)
		return "", &StartError{Stage: "image_digest"}
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return "", &StartError{Stage: "image_fetch"}
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(tmp)
		return "", &StartError{Stage: "image_fetch"}
	}
	return destPath, nil
}

func VerifyLocalEIF(eifPath, expectedSHA256 string) (string, error) {
	if err := ValidateSHA256(expectedSHA256); err != nil {
		return "", err
	}
	st, err := os.Lstat(eifPath)
	if err != nil || (st.Mode()&os.ModeSymlink) != 0 || !st.Mode().IsRegular() {
		return "", &StartError{Stage: "image_fetch"}
	}
	actual, err := SHA256File(eifPath)
	if err != nil {
		return "", &StartError{Stage: "image_fetch"}
	}
	if actual != expectedSHA256 {
		return "", &StartError{Stage: "image_digest"}
	}
	return eifPath, nil
}

func (r *Runtime) FetchArtifact(ctx context.Context, req FetchRequest) (FetchResult, error) {
	if req.Bucket == "" || req.Region == "" || req.Key == "" || req.Dest == "" {
		return FetchResult{}, errors.New("bucket, region, key, and dest are required")
	}
	dl := r.S3Downloader
	if dl == nil {
		dl = NewAWSS3Downloader()
	}
	path, err := DownloadVerifiedS3(ctx, dl, req.Bucket, req.Key, req.Region, req.Dest, req.ExpectedSHA256, req.Mode)
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{
		OK:     true,
		Path:   path,
		SHA256: req.ExpectedSHA256,
	}, nil
}
