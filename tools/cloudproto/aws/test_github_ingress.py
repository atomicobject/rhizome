"""Offline tests for SPEC-0150 HTTP, Lambda, SQS FIFO, and CloudFormation webhook ingress."""

from __future__ import annotations

import base64
import hashlib
import http.client
import json
import subprocess
import sys
import urllib.parse
import zipfile
from pathlib import Path

import pytest
import yaml
from github_fixture import GitHubFixture
from github_ingress import lambda_handler as ingress_lambda
from github_sync import (
    KIND_MEMBER_REMOVED,
    KIND_PUSH,
    KIND_PUSH_FORCED,
    Binding,
    HTTPWebhookServer,
    QueueEnvelope,
    SQSConsumerAdapter,
    SQSEnqueueAdapter,
    Webhook,
)

TEMPLATE_PATH = Path(__file__).resolve().parent / "github_ingress" / "ingress-stack.yaml"


class _FakeSQSFIFO:
    """In-memory SQS FIFO simulator enforcing dedupe, group ordering, and ack-on-delete."""

    def __init__(self, queue_url: str) -> None:
        self.queue_url = queue_url
        self.fail_send = False
        self.corrupt_md5 = False
        self.messages: list[dict[str, str]] = []
        self.sent_dedup_ids: dict[str, str] = {}
        self._seq = 0

    def send_message(
        self,
        *,
        QueueUrl: str,
        MessageBody: str,
        MessageGroupId: str,
        MessageDeduplicationId: str,
    ) -> dict[str, str]:
        assert QueueUrl == self.queue_url
        if self.fail_send:
            raise RuntimeError("simulated SQS outage")
        md5 = hashlib.md5(MessageBody.encode("utf-8"), usedforsecurity=False).hexdigest()
        if self.corrupt_md5:
            md5 = "0" * 32
        # SQS FIFO deduplicates identical MessageDeduplicationId within window.
        if MessageDeduplicationId in self.sent_dedup_ids:
            return {
                "MessageId": self.sent_dedup_ids[MessageDeduplicationId],
                "MD5OfMessageBody": md5,
            }
        self._seq += 1
        msg_id = f"msg-{self._seq}"
        self.sent_dedup_ids[MessageDeduplicationId] = msg_id
        self.messages.append(
            {
                "MessageId": msg_id,
                "ReceiptHandle": f"rcpt-{self._seq}",
                "Body": MessageBody,
                "MessageGroupId": MessageGroupId,
                "MessageDeduplicationId": MessageDeduplicationId,
            }
        )
        return {"MessageId": msg_id, "MD5OfMessageBody": md5}

    def receive_message(
        self,
        *,
        QueueUrl: str,
        MaxNumberOfMessages: int = 10,
        WaitTimeSeconds: int = 0,
    ) -> dict[str, list[dict[str, str]]]:
        assert QueueUrl == self.queue_url
        del WaitTimeSeconds
        return {"Messages": list(self.messages[:MaxNumberOfMessages])}

    def delete_message(self, *, QueueUrl: str, ReceiptHandle: str) -> None:
        assert QueueUrl == self.queue_url
        self.messages = [m for m in self.messages if m["ReceiptHandle"] != ReceiptHandle]


class _FakeSecretsManager:
    def __init__(self, secret_arn: str, value: str | bytes, *, binary: bool = False) -> None:
        self.secret_arn = secret_arn
        self.value = value
        self.binary = binary
        self.calls = 0

    def get_secret_value(self, *, SecretId: str) -> dict[str, str | bytes]:
        self.calls += 1
        if SecretId != self.secret_arn:
            raise PermissionError("wrong secret ARN")
        if self.binary:
            return {"SecretBinary": self.value}
        return {"SecretString": self.value}


def _binding() -> Binding:
    return Binding(installation_id=101, owner_id=202, repo_id=303, branch="main")


def _api_gw_v2_event(
    headers: dict[str, str],
    body: bytes,
    *,
    method: str = "POST",
    path: str = "/webhook",
    as_base64: bool = False,
) -> dict[str, object]:
    return {
        "version": "2.0",
        "rawPath": path,
        "headers": headers,
        "requestContext": {"http": {"method": method, "path": path}},
        "isBase64Encoded": as_base64,
        "body": base64.b64encode(body).decode("ascii") if as_base64 else body.decode("utf-8"),
    }


# ---------------------------------------------------------------------------
# SQS FIFO opaque envelope enqueue & consumer durability / tamper rejection
# ---------------------------------------------------------------------------


def test_sqs_enqueue_opaque_metadata_dedupe_and_consumer_retry():
    binding = _binding()
    fixture = GitHubFixture(binding, owner_login="secret-org", repo_name="private-vault")
    queue_url = "https://sqs.us-east-1.amazonaws.com/000000000000/rzm-0123456789ab-github-webhook.fifo"
    sqs = _FakeSQSFIFO(queue_url)

    with pytest.raises(ValueError):
        SQSEnqueueAdapter(sqs, "https://sqs.us-east-1.amazonaws.com/000000000000/not-fifo", binding)

    enqueuer = SQSEnqueueAdapter(sqs, queue_url, binding, clock=lambda: 1_700_000_000.0)
    wh = Webhook(binding, fixture.webhook_secret, enqueuer, lambda: None)

    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, delivery_id="del-1")
    assert wh(hdr, body) == 202
    # Idempotent redelivery produces zero duplicate messages in SQS FIFO.
    assert wh(hdr, body) == 202
    assert len(sqs.messages) == 1

    queued_body = sqs.messages[0]["Body"]
    assert sqs.messages[0]["MessageGroupId"] == binding.opaque_key()
    # Strictly opaque routing metadata: no repo/owner/branch/commit/secret leaks.
    for forbidden in ("secret-org", "private-vault", "main", "2" * 40, "1" * 40):
        assert forbidden not in queued_body
    parsed = json.loads(queued_body)
    assert set(parsed.keys()) == {"v", "delivery_id", "kind", "binding_key", "fence", "received_at"}
    assert parsed["fence"] is False

    # Access-removal event marks fence=True in the queue envelope.
    hdr_rm, body_rm = fixture.sign_webhook(
        "member",
        {
            "action": "removed",
            "installation": {"id": 101},
            "repository": {"id": 303, "owner": {"id": 202}},
        },
        delivery_id="del-rm",
    )
    assert wh(hdr_rm, body_rm) == 202
    assert len(sqs.messages) == 2
    assert json.loads(sqs.messages[1]["Body"])["fence"] is True

    # Consumer keeps message on worker failure (worker death -> redelivery) and deletes only on success.
    handled: list[tuple[str, str]] = []
    fenced = [0]
    fail_first = [True]

    def on_event(delivery_id: str, kind: str) -> None:
        if fail_first[0]:
            fail_first[0] = False
            raise RuntimeError("simulated worker crash")
        handled.append((delivery_id, kind))

    consumer = SQSConsumerAdapter(
        sqs, queue_url, binding, on_event, lambda: fenced.__setitem__(0, fenced[0] + 1)
    )
    # First message fails (stays in queue); second message succeeds and fences.
    assert consumer.poll_once() == 1
    assert consumer.failed_deliveries == 1
    assert handled == [("del-rm", KIND_MEMBER_REMOVED)]
    assert fenced[0] == 1
    assert len(sqs.messages) == 1

    # Next poll redelivers first message and deletes it upon durable completion.
    assert consumer.poll_once() == 1
    assert handled == [("del-rm", KIND_MEMBER_REMOVED), ("del-1", KIND_PUSH)]
    assert sqs.messages == []


def test_sqs_enqueue_failure_returns_503_and_consumer_rejects_tampered_envelopes():
    binding = _binding()
    other_binding = Binding(101, 202, 999, "main")
    fixture = GitHubFixture(binding)
    queue_url = "https://sqs.us-east-1.amazonaws.com/000000000000/rzm-0123456789ab-github-webhook.fifo"
    sqs = _FakeSQSFIFO(queue_url)
    enqueuer = SQSEnqueueAdapter(sqs, queue_url, binding)
    wh = Webhook(binding, fixture.webhook_secret, enqueuer, lambda: None)

    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, delivery_id="del-outage")
    sqs.fail_send = True
    assert wh(hdr, body) == 503
    sqs.fail_send = False
    sqs.corrupt_md5 = True
    assert wh(hdr, body) == 503
    sqs.corrupt_md5 = False
    sqs.messages.clear()

    # Inject cross-binding and schema-tampered messages directly into queue.
    cross_env = QueueEnvelope(
        version=1,
        delivery_id="del-other",
        kind=KIND_PUSH,
        binding_key=other_binding.opaque_key(),
        fence=False,
        received_at=100,
    ).to_json()
    tampered_extra = json.dumps(
        {
            "v": 1,
            "delivery_id": "del-x",
            "kind": KIND_PUSH,
            "binding_key": binding.opaque_key(),
            "fence": False,
            "received_at": 100,
            "upstream_url": "https://evil.invalid/repo.git",
        }
    )
    sqs.messages.append({"ReceiptHandle": "r-cross", "Body": cross_env})
    sqs.messages.append({"ReceiptHandle": "r-extra", "Body": tampered_extra})

    handled: list[tuple[str, str]] = []
    consumer = SQSConsumerAdapter(sqs, queue_url, binding, lambda d, k: handled.append((d, k)), lambda: None)
    assert consumer.poll_once() == 0
    assert handled == []
    # Poison messages remain unacknowledged for DLQ redrive.
    assert len(sqs.messages) == 2


# ---------------------------------------------------------------------------
# HTTPWebhookServer local loopback adapter
# ---------------------------------------------------------------------------


def test_http_webhook_server_end_to_end_and_limits():
    binding = _binding()
    fixture = GitHubFixture(binding)
    seen: list[tuple[str, str]] = []
    fenced = [0]
    wh = Webhook(
        binding,
        fixture.webhook_secret,
        lambda d, k: seen.append((d, k)),
        lambda: fenced.__setitem__(0, fenced[0] + 1),
        max_body_bytes=2048,
    )

    with HTTPWebhookServer(wh) as srv:
        parsed = urllib.parse.urlsplit(srv.url)
        host, port = parsed.hostname, parsed.port
        assert host is not None and port is not None

        def send(method: str, path: str, headers: dict[str, str], body: bytes) -> tuple[int, bytes]:
            conn = http.client.HTTPConnection(host, port, timeout=5.0)
            try:
                conn.request(method, path, body=body, headers=headers)
                resp = conn.getresponse()
                return resp.status, resp.read()
            finally:
                conn.close()

        # Valid signed force-push -> 202.
        hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, forced=True, delivery_id="http-1")
        status, resp_body = send("POST", "/webhook", hdr, body)
        assert status == 202
        assert json.loads(resp_body) == {"status": 202}
        assert seen == [("http-1", KIND_PUSH_FORCED)]
        assert fenced[0] == 1

        # Tampered signature -> 401.
        status, _ = send("POST", "/webhook", hdr, body + b"!")
        assert status == 401

        # Oversized body -> 413.
        status, _ = send("POST", "/webhook", hdr, b"x" * 3000)
        assert status == 413

        # Wrong method -> 405, wrong path -> 404.
        status, _ = send("GET", "/webhook", {}, b"")
        assert status == 405
        status, _ = send("POST", "/other", hdr, body)
        assert status == 404


# ---------------------------------------------------------------------------
# AWS Lambda adapter, lambda_handler, and standalone zip deployability
# ---------------------------------------------------------------------------


def test_lambda_adapter_and_ingress_handler_plain_and_base64():
    binding = _binding()
    fixture = GitHubFixture(binding)
    queue_url = "https://sqs.us-east-1.amazonaws.com/000000000000/rzm-0123456789ab-github-webhook.fifo"
    secret_arn = "arn:aws:secretsmanager:us-east-1:000000000000:secret:test-webhook"
    sqs = _FakeSQSFIFO(queue_url)
    sm = _FakeSecretsManager(secret_arn, fixture.webhook_secret, binary=True)
    env = {
        "GITHUB_INSTALLATION_ID": "101",
        "GITHUB_OWNER_ID": "202",
        "GITHUB_REPO_ID": "303",
        "GITHUB_BRANCH": "main",
        "WEBHOOK_QUEUE_URL": queue_url,
        "WEBHOOK_SECRET_ARN": secret_arn,
        "WEBHOOK_MAX_BODY_BYTES": "4096",
    }
    adapter = ingress_lambda.build_adapter(environ=env, sqs_client=sqs, secrets_client=sm)
    assert sm.calls == 1

    # Plain UTF-8 API Gateway v2 event.
    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, delivery_id="lam-1")
    resp = adapter.handle_event(_api_gw_v2_event(hdr, body, as_base64=False))
    assert resp["statusCode"] == 202
    assert resp["headers"]["cache-control"] == "no-store"

    # Base64-encoded API Gateway v2 event.
    hdr2, body2 = fixture.make_push_webhook("2" * 40, "3" * 40, delivery_id="lam-2")
    resp2 = adapter.handle_event(_api_gw_v2_event(hdr2, body2, as_base64=True))
    assert resp2["statusCode"] == 202
    assert len(sqs.messages) == 2

    # Oversized base64 rejected BEFORE full decode -> 413.
    big_event = _api_gw_v2_event(hdr, b"a" * 5000, as_base64=True)
    assert adapter.handle_event(big_event)["statusCode"] == 413

    # Invalid base64 -> 400.
    bad_b64 = _api_gw_v2_event(hdr, b"ok", as_base64=True)
    bad_b64["body"] = "!!!not-base64!!!"
    assert adapter.handle_event(bad_b64)["statusCode"] == 400

    # Wrong method -> 405, wrong path -> 404.
    assert adapter.handle_event(_api_gw_v2_event(hdr, body, method="GET"))["statusCode"] == 405
    assert adapter.handle_event(_api_gw_v2_event(hdr, body, path="/admin"))["statusCode"] == 404

    # Duplicate critical multiValueHeaders -> 400.
    mv_event = {
        "httpMethod": "POST",
        "path": "/webhook",
        "multiValueHeaders": {
            "X-Hub-Signature-256": [hdr["X-Hub-Signature-256"], hdr["X-Hub-Signature-256"]],
            "X-GitHub-Event": ["push"],
            "X-GitHub-Delivery": ["mv-1"],
        },
        "isBase64Encoded": False,
        "body": body.decode("utf-8"),
    }
    assert adapter.handle_event(mv_event)["statusCode"] == 400

    # SQS outage -> 503.
    sqs.fail_send = True
    assert adapter.handle_event(_api_gw_v2_event(hdr, body))["statusCode"] == 503
    sqs.fail_send = False

    # Missing config in lambda_handler fails closed with 503.
    ingress_lambda.reset_cached_adapter()
    with pytest.MonkeyPatch.context() as mp:
        for key in env:
            mp.delenv(key, raising=False)
        assert ingress_lambda.lambda_handler(_api_gw_v2_event(hdr, body))["statusCode"] == 503
    ingress_lambda.reset_cached_adapter()


def test_package_ingress_zip_is_deterministic_and_stdlib_only(tmp_path: Path):
    z1 = ingress_lambda.package_ingress_zip()
    z2 = ingress_lambda.package_ingress_zip()
    assert z1 == z2

    zip_path = tmp_path / "ingress.zip"
    zip_path.write_bytes(z1)
    with zipfile.ZipFile(zip_path) as zf:
        assert sorted(zf.namelist()) == ["github_sync.py", "lambda_handler.py"]

    # Prove zip imports cleanly with stock Python 3.12 (-I isolated mode, no venv/cryptography).
    probe = (
        f"import sys; sys.path.insert(0, {str(zip_path)!r}); "
        "import lambda_handler, github_sync; "
        "assert callable(lambda_handler.lambda_handler); "
        "assert hasattr(github_sync, 'Webhook')"
    )
    proc = subprocess.run([sys.executable, "-I", "-c", probe], capture_output=True, text=True, check=False)
    assert proc.returncode == 0, proc.stderr


# ---------------------------------------------------------------------------
# CloudFormation ingress-stack.yaml static security contract checks
# ---------------------------------------------------------------------------


class _CFNLoader(yaml.SafeLoader):
    pass


for _tag in ("!Ref", "!Sub", "!GetAtt"):
    _CFNLoader.add_constructor(
        _tag, lambda loader, node, t=_tag: {t: loader.construct_scalar(node)}
    )


def test_ingress_cloudformation_template_security_contract():
    doc = yaml.load(TEMPLATE_PATH.read_text(encoding="utf-8"), Loader=_CFNLoader)
    assert doc["AWSTemplateFormatVersion"] == "2010-09-09"
    resources = doc["Resources"]

    # FIFO queues with SSE, explicit dedupe, DLQ redrive, and DeletionPolicy=Delete.
    for q_name in ("WebhookQueue", "WebhookDeadLetterQueue"):
        q = resources[q_name]
        assert q["DeletionPolicy"] == "Delete"
        props = q["Properties"]
        assert props["FifoQueue"] is True
        assert props["ContentBasedDeduplication"] is False
        assert props["SqsManagedSseEnabled"] is True
        assert any(t["Key"] == "RunId" for t in props["Tags"])
    assert "RedrivePolicy" in resources["WebhookQueue"]["Properties"]

    # TLS-only SQS queue policy covers both main queue and DLQ.
    q_policy = resources["WebhookQueuePolicy"]["Properties"]
    assert len(q_policy["Queues"]) == 2
    deny_tls = [
        s for s in q_policy["PolicyDocument"]["Statement"] if s["Sid"] == "DenyInsecureTransport"
    ]
    assert len(deny_tls) == 1
    assert deny_tls[0]["Effect"] == "Deny"
    assert deny_tls[0]["Condition"]["Bool"]["aws:SecureTransport"] == "false"

    # Lambda config: Python 3.12, timeout <= 8s (inside GitHub 10s deadline), no plaintext secret env.
    fn = resources["IngressFunction"]["Properties"]
    assert fn["Runtime"] == "python3.12"
    assert fn["Handler"] == "lambda_handler.lambda_handler"
    assert fn["Timeout"] <= 8
    env_vars = fn["Environment"]["Variables"]
    assert "WEBHOOK_SECRET_ARN" in env_vars
    assert "WEBHOOK_SECRET" not in env_vars

    # IAM role uses PermissionsBoundary, SourceAccount trust condition, and denies shared account mutation.
    role = resources["IngressRole"]["Properties"]
    assert role["PermissionsBoundary"] == {"!Ref": "IngressBoundaryPolicy"}
    trust = role["AssumeRolePolicyDocument"]["Statement"][0]
    assert trust["Condition"]["StringEquals"]["aws:SourceAccount"] == {"!Ref": "AWS::AccountId"}

    boundary_stmts = resources["IngressBoundaryPolicy"]["Properties"]["PolicyDocument"]["Statement"]
    allow_stmts = [s for s in boundary_stmts if s["Effect"] == "Allow"]
    for stmt in allow_stmts:
        assert stmt["Resource"] != "*"
    deny_stmts = [s for s in boundary_stmts if s["Effect"] == "Deny"]
    assert any("iam:*" in s["Action"] for s in deny_stmts)

    # HTTP API exposes ONLY POST /webhook with stage throttling.
    assert resources["WebhookRoute"]["Properties"]["RouteKey"] == "POST /webhook"
    stage_defaults = resources["WebhookStage"]["Properties"]["DefaultRouteSettings"]
    assert "ThrottlingRateLimit" in stage_defaults and "ThrottlingBurstLimit" in stage_defaults
    perm = resources["WebhookApiInvokePermission"]["Properties"]
    assert "$default/POST/webhook" in perm["SourceArn"]["!Sub"]
