# GitHub Webhook Ingress Assets (SPEC-0150)

Deployable HTTP API v2, AWS Lambda (Python 3.12), and SQS FIFO webhook intake assets for SPEC-0150. Local and mocked offline tests only are authorized in this effort; do not deploy or enroll live GitHub installations without separate operational approval.

## Architecture and Security Boundaries

1. **Bounded raw-body verification before JSON parsing.** `lambda_handler.py` delegates directly to `github_sync.Webhook` and `github_sync.LambdaWebhookAdapter`. Oversized payloads (`> MaxBodyBytes`, max 1 MiB) are rejected with `413` before Base64 decoding, HMAC computation, or JSON parsing. `X-Hub-Signature-256` is verified with `hmac.compare_digest` on exact raw bytes before decoding JSON.
2. **No plaintext secrets in templates or Lambda environment.** `ingress-stack.yaml` accepts only `WebhookSecretArn` and grants `secretsmanager:GetSecretValue` on that exact ARN. The secret is loaded into memory at cold start and never logged or echoed.
3. **Opaque SQS FIFO routing envelopes.** `SQSEnqueueAdapter` writes only `QueueEnvelope` (`v`, `delivery_id`, `kind`, `binding_key`, `fence`, `received_at`) with `MessageGroupId = binding.opaque_key()` and `MessageDeduplicationId = sha256(binding_key:delivery_id)`. Repository names, branches, commit payloads, user identities, and credentials never enter the queue.
4. **Acknowledge only after durable enqueue.** `Webhook` returns `202` only after `sqs:SendMessage` succeeds with a verified `MessageId` (and matching `MD5OfMessageBody` when present). Queue or secret errors return `503`. [GitHub does not automatically redeliver failed deliveries](https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/redelivering-webhooks). Recover failed deliveries explicitly. A cached permission expires within one hour even if the controller never receives the event. Lambda timeout is `8s` (API Gateway integration timeout `8.5s`), staying inside GitHub's 10-second webhook deadline.
5. **Least-privilege IAM with permissions boundary.** `IngressRole` is bounded by `IngressBoundaryPolicy` to exact resource ARNs (`WebhookQueue`, `WebhookSecretArn`, `IngressLogGroup`), enforces `aws:SourceAccount`, denies shared account mutations (`iam:*`, `organizations:*`, `s3:PutAccountPublicAccessBlock`), and pairs with a TLS-only `AWS::SQS::QueuePolicy`.

## Files

- `lambda_handler.py`: AWS Lambda entrypoint (`lambda_handler`), injectable `build_adapter(...)` for offline testing, and deterministic `package_ingress_zip()` packager (bundles `github_sync.py` and `lambda_handler.py` with zero third-party dependencies).
- `ingress-stack.yaml`: Run-scoped CloudFormation template with API Gateway HTTP API v2 (`POST /webhook` only, throttled), Python 3.12 Lambda, SQS FIFO queue + DLQ, TLS-only queue policy, and run-scoped permissions boundary.

## Offline Verification

```sh
uv run --no-project --python 3.12 --with-requirements tools/cloudproto/aws/requirements.txt \
  python -B -m pytest -p no:cacheprovider -q tools/cloudproto/aws/test_github_sync.py tools/cloudproto/aws/test_github_ingress.py
```
