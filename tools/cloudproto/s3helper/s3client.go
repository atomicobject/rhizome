package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

var errObjectOversized = errors.New("downloaded object exceeds maximum ciphertext size")

// AWS Emulator caps single HTTP request bodies at 16 MiB; uploads above 8 MiB use
// standard S3 multipart upload with 8 MiB parts (above S3's 5 MiB part minimum).
const (
	singlePutMaxBytes  = 8 << 20
	multipartPartBytes = 8 << 20
)

type s3Store struct {
	client     *s3.Client
	httpClient *lockedHTTPClient
	bucket     bucketName
	secrets    []string
}

func newS3Store(ep loopbackEndpoint, region regionName, bucket bucketName, accessKeyID, secretAccessKey string, caPEM []byte) (*s3Store, error) {
	if accessKeyID == "" || secretAccessKey == "" {
		return nil, errors.New("credentials must be non-empty")
	}
	locked, err := newLockedHTTPClient(ep, bucket, caPEM)
	if err != nil {
		return nil, err
	}

	// Construct aws.Config directly so ambient env, ~/.aws files, and IMDS are never consulted.
	cfg := aws.Config{
		Region:      string(region),
		Credentials: credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, ""),
		HTTPClient:  locked.client,
		Retryer: func() aws.Retryer {
			return aws.NopRetryer{}
		},
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(ep.raw)
		o.UsePathStyle = true
	})

	return &s3Store{
		client:     client,
		httpClient: locked,
		bucket:     bucket,
		secrets:    []string{accessKeyID, secretAccessKey},
	}, nil
}

func (s *s3Store) createBucket(ctx context.Context) error {
	_, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{
		Bucket: aws.String(string(s.bucket)),
	})
	return err
}

func (s *s3Store) putObject(ctx context.Context, key objectKey, ciphertext []byte) error {
	if len(ciphertext) > maxCiphertextBytes {
		return errObjectOversized
	}
	if len(ciphertext) <= singlePutMaxBytes {
		_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:        aws.String(string(s.bucket)),
			Key:           aws.String(string(key)),
			Body:          bytes.NewReader(ciphertext),
			ContentLength: aws.Int64(int64(len(ciphertext))),
		})
		return err
	}
	return s.putMultipartObject(ctx, key, ciphertext)
}

func (s *s3Store) putMultipartObject(ctx context.Context, key objectKey, ciphertext []byte) error {
	createOut, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(string(s.bucket)),
		Key:    aws.String(string(key)),
	})
	if err != nil {
		return err
	}
	if createOut.UploadId == nil || *createOut.UploadId == "" {
		return errors.New("multipart upload returned empty upload id")
	}

	uploadID := createOut.UploadId
	abortUpload := func() {
		abortCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.client.AbortMultipartUpload(abortCtx, &s3.AbortMultipartUploadInput{
			Bucket:   aws.String(string(s.bucket)),
			Key:      aws.String(string(key)),
			UploadId: uploadID,
		})
	}

	numParts := (len(ciphertext) + multipartPartBytes - 1) / multipartPartBytes
	parts := make([]types.CompletedPart, 0, numParts)
	for i := 0; i < numParts; i++ {
		start := i * multipartPartBytes
		end := start + multipartPartBytes
		if end > len(ciphertext) {
			end = len(ciphertext)
		}
		partNum := int32(i + 1)
		upOut, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:        aws.String(string(s.bucket)),
			Key:           aws.String(string(key)),
			UploadId:      uploadID,
			PartNumber:    aws.Int32(partNum),
			Body:          bytes.NewReader(ciphertext[start:end]),
			ContentLength: aws.Int64(int64(end - start)),
		})
		if err != nil {
			abortUpload()
			return err
		}
		if upOut.ETag == nil || *upOut.ETag == "" {
			abortUpload()
			return errors.New("upload part returned empty etag")
		}
		parts = append(parts, types.CompletedPart{
			ETag:       upOut.ETag,
			PartNumber: aws.Int32(partNum),
		})
	}

	if _, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(string(s.bucket)),
		Key:      aws.String(string(key)),
		UploadId: uploadID,
		MultipartUpload: &types.CompletedMultipartUpload{
			Parts: parts,
		},
	}); err != nil {
		abortUpload()
		return err
	}
	return nil
}

func (s *s3Store) getObject(ctx context.Context, key objectKey) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(string(s.bucket)),
		Key:    aws.String(string(key)),
	})
	if err != nil {
		return nil, err
	}
	defer out.Body.Close()

	if out.ContentLength != nil && *out.ContentLength > maxCiphertextBytes {
		return nil, errObjectOversized
	}

	limited := io.LimitReader(out.Body, maxCiphertextBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(data) > maxCiphertextBytes {
		return nil, errObjectOversized
	}
	return data, nil
}

func (s *s3Store) counts() (puts, gets int64) {
	return s.httpClient.counts()
}

func (s *s3Store) close() {
	s.httpClient.close()
}

func (s *s3Store) classifyAndSanitize(err error) (errorCode, string) {
	code := classifyError(err)
	return code, sanitizeError(err.Error(), s.secrets...)
}

func classifyError(err error) errorCode {
	if errors.Is(err, errObjectOversized) {
		return errCodeOversized
	}
	var hostErr *hostPolicyError
	if errors.As(err, &hostErr) {
		return errCodeHostPolicy
	}
	if isTLSError(err) {
		return errCodeTLS
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errCodeTimeout
	}
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return errCodeNotFound
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return errCodeNotFound
		}
	}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return errCodeNotFound
	}
	return errCodeS3
}
