# GitHub webhook ingress assets (SPEC-0150)

Deployable API Gateway HTTP API v2, AWS Lambda (`provided.al2023` Go `bootstrap`), and SQS FIFO webhook intake assets for SPEC-0150. Local and mocked offline tests only are authorized in this effort. Do not deploy or enroll live GitHub installations without separate operational approval.

## Architecture and security boundaries

1. **Bounded raw-body verification before JSON parsing.** `main.go` and `adapter.go` delegate signature checks, header normalization, strict JSON parsing, and event classification to `tools/cloudproto/internal/ingress`. The adapter rejects payloads larger than `MaxBodyBytes` (up to 1 MiB) with `413` before base64 decoding, HMAC computation, or JSON parsing. It verifies `X-Hub-Signature-256` in constant time on exact raw bytes before decoding JSON, and rejects duplicate critical headers or duplicate JSON keys with `400`.
2. **No plaintext secrets in templates or Lambda environment.** `ingress-stack.yaml` accepts only `WebhookSecretArn` and grants `secretsmanager:GetSecretValue` on that exact ARN. The Go runtime loads the secret at cold start, clears the temporary secret slice after handler construction, and redacts secrets from formatted handler values and responses.
3. **Opaque SQS FIFO routing envelopes.** `ingress.SQSEnqueuer` writes only the 6-field `Envelope` (`binding_key`, `delivery_id`, `fence`, `kind`, `received_at`, `v`) with `MessageGroupId` set to `ingress.OpaqueKey(binding)` and `MessageDeduplicationId` set to `sha256(binding_key:delivery_id)`. Repository names, branches, commit payloads, user IDs, and secrets never enter the queue. When `ingress.SQSConsumer` reads a queued user-removal signal, `hosted.Delivery.UserID` is `0` with `Scope` set to `hosted.InvalidateUsers`, so the controller invalidates all users on that binding.
4. **Acknowledge only after durable enqueue.** The handler returns `202` only after `sqs:SendMessage` returns a non-empty `MessageId` and matching `MD5OfMessageBody` when present. Secret loading failures or SQS outages return `503`. [GitHub does not automatically redeliver failed deliveries](https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/redelivering-webhooks). Recover failed deliveries explicitly. A cached permission expires within one hour even if the controller never receives the event. Lambda timeout is `8s` and API Gateway integration timeout is `8.5s`, staying inside GitHub's 10-second webhook deadline.
5. **Least-privilege IAM with permissions boundary.** `IngressRole` is bounded by `IngressBoundaryPolicy` to exact resource ARNs (`WebhookQueue`, `WebhookSecretArn`, `IngressLogGroup`), enforces `aws:SourceAccount`, denies shared account mutations (`iam:*`, `organizations:*`, `s3:PutAccountPublicAccessBlock`), and pairs with a TLS-only `AWS::SQS::QueuePolicy`.

## Files

- `main.go`: AWS Lambda `provided.al2023` entrypoint (`lambda.Start`), mutex-guarded cold-start initialization, fail-closed `503` on missing configuration, and timeout-bounded AWS SDK HTTP transport.
- `adapter.go`: Environment binding loader (`LoadBindingFromEnv`), Secrets Manager loader (`FetchWebhookSecret`), injectable `BuildAdapter` for offline testing, and AWS SQS FIFO sender and consumer wrappers (`NewAWSSQSConsumer`).
- `cmd/zipbootstrap/main.go`: Deterministic ZIP packager that writes a single `bootstrap` entry at Unix mode `0755` with a fixed UTC timestamp.
- `build.sh`: Builds a static Linux `arm64` (default) or `x86_64` `bootstrap` binary (`CGO_ENABLED=0`, `-mod=readonly`, `-trimpath`, `-tags lambda.norpc`, `-ldflags="-s -w"`) and packages it into a deterministic ZIP archive.
- `ingress-stack.yaml`: Run-scoped CloudFormation template with API Gateway HTTP API v2 (`POST /webhook` only, throttled), `provided.al2023` Go Lambda (`Handler: bootstrap`), SQS FIFO queue and DLQ, TLS-only queue policy, and run-scoped permissions boundary.
- `go.mod` and `go.sum`: Isolated nested Go module pinning `aws-lambda-go` and `aws-sdk-go-v2` without modifying the repository root module.
- `lambda_handler.py`: Legacy Python handler kept intact as a fallback reference until the parent retires Python prototypes.

## Build the Lambda ZIP archive

Run the build helper from the repository root to produce a deterministic `arm64` Lambda ZIP archive:

```sh
tools/cloudproto/aws/github_ingress/build.sh /tmp/github-ingress-arm64.zip arm64
```

Pass `x86_64` as the second argument to build for `amd64`.

## Offline verification

Run the core ingress and nested Go Lambda tests with the race detector:

```sh
go test -race -count=1 ./tools/cloudproto/internal/ingress/...
(cd tools/cloudproto/aws/github_ingress && go test -race -count=1 ./...)
```
