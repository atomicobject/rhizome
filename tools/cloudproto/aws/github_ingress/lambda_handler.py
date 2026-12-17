"""Deployable AWS Lambda HTTP API v2 webhook ingress -> SQS FIFO handler.

Single source of truth: delegates signature verification, bounded JSON parsing,
binding checks, and opaque SQS FIFO queueing directly to ``github_sync``.
Never stores the webhook secret in environment variables or logs raw payloads.
"""

from __future__ import annotations

import io
import os
import sys
import threading
import time
import zipfile
from collections.abc import Callable, Mapping
from pathlib import Path
from typing import Any

# Allow importing sibling github_sync both inside a flat Lambda zip and from the repo tree.
_THIS_DIR = Path(__file__).resolve().parent
_AWS_DIR = _THIS_DIR.parent
for _candidate in (str(_THIS_DIR), str(_AWS_DIR)):
    if _candidate not in sys.path:
        sys.path.insert(0, _candidate)

from github_sync import (  # noqa: E402
    DEFAULT_MAX_WEBHOOK_BODY_BYTES,
    Binding,
    LambdaWebhookAdapter,
    SQSEnqueueAdapter,
    Webhook,
)

DEFAULT_CONNECT_TIMEOUT_SECONDS = 2.0
DEFAULT_READ_TIMEOUT_SECONDS = 3.0
DEFAULT_MAX_ATTEMPTS = 2

_INIT_LOCK = threading.Lock()
_CACHED_ADAPTER: LambdaWebhookAdapter | None = None


def load_binding_from_env(environ: Mapping[str, str]) -> Binding:
    """Parse and strictly validate the GitHub Binding from Lambda environment variables."""
    try:
        installation_id = int(environ["GITHUB_INSTALLATION_ID"])
        owner_id = int(environ["GITHUB_OWNER_ID"])
        repo_id = int(environ["GITHUB_REPO_ID"])
        branch = environ["GITHUB_BRANCH"]
    except (KeyError, ValueError) as exc:
        raise ValueError("missing or invalid GitHub binding environment configuration") from exc
    return Binding(
        installation_id=installation_id,
        owner_id=owner_id,
        repo_id=repo_id,
        branch=branch,
    )


def fetch_webhook_secret(secrets_client: Any, secret_arn: str) -> bytes:
    """Load the webhook HMAC secret bytes from AWS Secrets Manager."""
    if not isinstance(secret_arn, str) or not secret_arn.startswith("arn:aws:secretsmanager:"):
        raise ValueError("WEBHOOK_SECRET_ARN must be an AWS Secrets Manager ARN")
    resp = secrets_client.get_secret_value(SecretId=secret_arn)
    if not isinstance(resp, Mapping):
        raise RuntimeError("unexpected Secrets Manager response")
    if isinstance(resp.get("SecretBinary"), (bytes, bytearray)) and resp["SecretBinary"]:
        return bytes(resp["SecretBinary"])
    secret_str = resp.get("SecretString")
    if isinstance(secret_str, str) and secret_str:
        return secret_str.encode("utf-8")
    raise RuntimeError("webhook secret value is empty")


def build_adapter(
    *,
    environ: Mapping[str, str],
    sqs_client: Any,
    secrets_client: Any,
    fence: Callable[[], Any] | None = None,
    clock: Callable[[], float] = time.time,
) -> LambdaWebhookAdapter:
    """Build a fail-closed LambdaWebhookAdapter from env vars and injected AWS clients."""
    binding = load_binding_from_env(environ)
    queue_url = environ.get("WEBHOOK_QUEUE_URL", "")
    secret_arn = environ.get("WEBHOOK_SECRET_ARN", "")
    expected_path = environ.get("WEBHOOK_PATH", "/webhook")
    raw_max_bytes = environ.get("WEBHOOK_MAX_BODY_BYTES")
    max_body_bytes = (
        int(raw_max_bytes) if raw_max_bytes is not None else DEFAULT_MAX_WEBHOOK_BODY_BYTES
    )
    if not (1 <= max_body_bytes <= DEFAULT_MAX_WEBHOOK_BODY_BYTES):
        raise ValueError("WEBHOOK_MAX_BODY_BYTES out of permitted range")

    secret = fetch_webhook_secret(secrets_client, secret_arn)
    enqueue = SQSEnqueueAdapter(sqs_client, queue_url, binding, clock=clock)
    # In stateless Lambda ingress, access-removal events set fence=True in the
    # durable SQS FIFO QueueEnvelope so the VPC controller fences on consumption.
    fence_cb = fence if fence is not None else (lambda: None)
    webhook = Webhook(
        binding=binding,
        secret=secret,
        enqueue=enqueue,
        fence=fence_cb,
        max_body_bytes=max_body_bytes,
    )
    return LambdaWebhookAdapter(webhook, expected_path=expected_path)


def _get_default_adapter() -> LambdaWebhookAdapter:
    global _CACHED_ADAPTER
    with _INIT_LOCK:
        if _CACHED_ADAPTER is not None:
            return _CACHED_ADAPTER
        import boto3
        from botocore.config import Config

        cfg = Config(
            connect_timeout=DEFAULT_CONNECT_TIMEOUT_SECONDS,
            read_timeout=DEFAULT_READ_TIMEOUT_SECONDS,
            retries={"max_attempts": DEFAULT_MAX_ATTEMPTS, "mode": "standard"},
        )
        sqs_client = boto3.client("sqs", config=cfg)
        secrets_client = boto3.client("secretsmanager", config=cfg)
        _CACHED_ADAPTER = build_adapter(
            environ=os.environ,
            sqs_client=sqs_client,
            secrets_client=secrets_client,
        )
        return _CACHED_ADAPTER


def reset_cached_adapter() -> None:
    """Clear the module-level Lambda adapter cache (for tests)."""
    global _CACHED_ADAPTER
    with _INIT_LOCK:
        _CACHED_ADAPTER = None


def lambda_handler(event: Mapping[str, Any], context: Any = None) -> dict[str, Any]:
    """AWS Lambda entrypoint for API Gateway HTTP API v2 POST /webhook."""
    del context
    try:
        adapter = _get_default_adapter()
    except Exception:
        return LambdaWebhookAdapter._response(503)
    return adapter.handle_event(event)


def package_ingress_zip() -> bytes:
    """Build a deterministic Lambda zip archive containing lambda_handler.py and github_sync.py."""
    buf = io.BytesIO()
    sources = [
        ("github_sync.py", _AWS_DIR / "github_sync.py"),
        ("lambda_handler.py", _THIS_DIR / "lambda_handler.py"),
    ]
    with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        for arcname, src_path in sources:
            info = zipfile.ZipInfo(arcname, date_time=(2026, 1, 1, 0, 0, 0))
            info.external_attr = 0o644 << 16
            zf.writestr(info, src_path.read_bytes())
    return buf.getvalue()
