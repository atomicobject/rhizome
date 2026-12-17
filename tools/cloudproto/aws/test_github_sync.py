"""Offline tests for SPEC-0150 github_sync connector, webhook handler, and github_fixture."""

from __future__ import annotations

import hashlib
import hmac
import json
import os
from pathlib import Path
import stat
import subprocess
import threading
from unittest.mock import patch

import pytest

from github_fixture import GitHubFixture, commit_to_origin, create_local_bare_origin
from github_sync import (
    KIND_APP_AUTH_REVOKED,
    KIND_BRANCH_CREATED,
    KIND_BRANCH_DELETED,
    KIND_INSTALLATION_DELETED,
    KIND_INSTALLATION_PERMISSIONS,
    KIND_INSTALLATION_REPO_ADDED,
    KIND_INSTALLATION_REPO_REMOVED,
    KIND_INSTALLATION_SUSPEND,
    KIND_MEMBER_EDITED,
    KIND_MEMBER_REMOVED,
    KIND_MEMBERSHIP_REMOVED,
    KIND_META_DELETED,
    KIND_ORG_MEMBER_REMOVED,
    KIND_PUSH,
    KIND_PUSH_FORCED,
    KIND_REPO_DELETED,
    KIND_REPO_PRIVATIZED,
    KIND_REPO_RENAMED,
    KIND_REPO_TRANSFERRED,
    KIND_TEAM_DELETED,
    KIND_TEAM_EDITED,
    KIND_TEAM_REMOVED_FROM_REPO,
    ZERO_SHA,
    AppCredentials,
    Binding,
    GitHub,
    GitHubAuthorizationError,
    GitHubBindingError,
    GitHubError,
    GitHubRateLimitError,
    GitHubUnavailableError,
    UserLink,
    Webhook,
)


def _binding(branch: str = "main") -> Binding:
    return Binding(installation_id=101, owner_id=202, repo_id=303, branch=branch)


# ---------------------------------------------------------------------------
# Binding, UserLink, AppCredentials, and GitHub config validation
# ---------------------------------------------------------------------------


def test_binding_validation_and_opaque_key():
    b = _binding("release/v1.2")
    assert b.ref == "refs/heads/release/v1.2"
    key = b.opaque_key()
    assert len(key) == 32
    assert "release" not in key
    assert "303" not in key
    assert key == _binding("release/v1.2").opaque_key()
    assert key != _binding("main").opaque_key()

    for bad_args in [
        (True, 2, 3, "main"),
        (0, 2, 3, "main"),
        (-1, 2, 3, "main"),
        ("1", 2, 3, "main"),
        (1, False, 3, "main"),
        (1, 2, 0, "main"),
        (1, 2, 3, ""),
        (1, 2, 3, "refs/heads/main"),
        (1, 2, 3, "../main"),
        (1, 2, 3, "main..other"),
        (1, 2, 3, "main@{1}"),
        (1, 2, 3, "main.lock"),
        (1, 2, 3, "/main"),
        (1, 2, 3, "main/"),
        (1, 2, 3, "a//b"),
        (1, 2, 3, "-bad"),
        (1, 2, 3, "has space"),
        (1, 2, 3, "bad\x00null"),
        (1, 2, 3, "a" * 256),
    ]:
        with pytest.raises(ValueError):
            Binding(*bad_args)


def test_credentials_and_tokens_never_appear_in_repr_or_str():
    fixture = GitHubFixture(_binding())
    link = fixture.add_user("u1", 9001)
    assert link.user_token not in repr(link)
    assert link.user_token not in str(link)
    assert "BEGIN" not in repr(fixture.app_credentials)
    assert "BEGIN" not in str(fixture.app_credentials)

    gh = fixture.client()
    assert link.user_token not in repr(gh)
    assert "BEGIN" not in repr(gh)

    wh = Webhook(_binding(), fixture.webhook_secret, lambda d, k: None, lambda: None)
    assert fixture.webhook_secret.hex() not in repr(wh)
    assert str(fixture.webhook_secret) not in repr(wh)


def test_github_rejects_non_https_and_embedded_credentials():
    fixture = GitHubFixture(_binding())
    with pytest.raises(ValueError):
        GitHub(
            _binding(),
            fixture.app_credentials,
            api_base_url="http://127.0.0.1:8080",
            allow_loopback_http=False,
        )
    with pytest.raises(ValueError):
        GitHub(
            _binding(),
            fixture.app_credentials,
            api_base_url="http://example.invalid",
            allow_loopback_http=True,
        )
    with pytest.raises(ValueError):
        GitHub(
            _binding(),
            fixture.app_credentials,
            api_base_url="https://user:pass@api.github.com",
        )
    with pytest.raises(ValueError):
        AppCredentials(1001, b"not-a-valid-pem")


# ---------------------------------------------------------------------------
# GitHub.tip() and GitHub.authorize() with strict in-memory & loopback fixture
# ---------------------------------------------------------------------------


@pytest.mark.parametrize("use_loopback", [False, True])
def test_tip_and_authorize_happy_path_and_fast_forward(use_loopback: bool):
    fixture = GitHubFixture(_binding())
    if use_loopback:
        fixture.start()
    try:
        sha1 = fixture.head
        assert sha1 is not None
        fixture.add_user("u1", 5001)
        fixture.add_user("u2", 5002)
        gh = fixture.client()

        assert gh.tip() == sha1
        gh.authorize("u1", sha1)
        gh.authorize("u2", sha1)

        # Fast-forward head: stale reader holding sha1 remains authorized during rebuild.
        sha2 = "b" * 40
        fixture.set_head(sha2, force=False)
        assert gh.tip() == sha2
        gh.authorize("u1", sha1)
        gh.authorize("u1", sha2)

        # Revoking u1 denies u1 without affecting u2.
        fixture.revoke_user("u1", mode="github")
        with pytest.raises(PermissionError):
            gh.authorize("u1", sha2)
        gh.authorize("u2", sha2)

        # History rewrite (force push): old sha1 is immediately denied even for u2.
        sha3 = "c" * 40
        fixture.set_head(sha3, force=True)
        assert gh.tip() == sha3
        with pytest.raises(PermissionError):
            gh.authorize("u2", sha1)
        gh.authorize("u2", sha3)

        metrics = gh.metrics_snapshot()
        assert metrics.tip_checks == 3
        assert metrics.authorize_checks == 8
        assert metrics.authorize_allowed == 6
        assert metrics.authorize_denied == 2
        assert metrics.calls_total > 0
        assert metrics.last_rate_limit_limit == 5000
        assert metrics.last_check_latency_ms is not None
    finally:
        fixture.close()


def test_authorize_fails_closed_on_all_denial_and_unavailability_modes():
    now = [1_700_000_000.0]
    fixture = GitHubFixture(_binding(), clock=lambda: now[0])
    sha = fixture.head
    assert sha is not None
    fixture.add_user("u1", 7001, expires_at=now[0] + 60.0)
    gh = fixture.client()
    gh.authorize("u1", sha)

    # Unknown subject and invalid SHA.
    with pytest.raises(PermissionError):
        gh.authorize("unknown", sha)
    with pytest.raises(PermissionError):
        gh.authorize("", sha)
    with pytest.raises(PermissionError):
        gh.authorize("u1", "not-a-sha")

    # Local expiry via deterministic clock.
    now[0] += 120.0
    with pytest.raises(PermissionError):
        gh.authorize("u1", sha)
    now[0] -= 120.0
    gh.authorize("u1", sha)

    # Local link revocation.
    fixture.revoke_user("u1", mode="local")
    with pytest.raises(PermissionError):
        gh.authorize("u1", sha)

    # Fresh user for server-side failure probes.
    fixture.add_user("u2", 7002)
    gh.authorize("u2", sha)

    # Identity transfer (token resolves to a different numeric GitHub ID).
    fixture.transfer_user_identity("u2", 9999)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.transfer_user_identity("u2", 7002)

    # Non-App classic OAuth token rejected.
    fixture.set_user_oauth_scopes("u2", "repo")
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.set_user_oauth_scopes("u2", None)

    # Exact Contents permission enforcement (missing, none, write, unknown all rejected).
    for bad_contents in (None, "none", "write", "admin"):
        fixture.set_user_permission("u2", contents=bad_contents)
        with pytest.raises(PermissionError):
            gh.authorize("u2", sha)
    fixture.set_user_permission("u2", contents="read")
    gh.authorize("u2", sha)

    # User suspended on GitHub.
    fixture.set_user_permission("u2", suspended=True)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.set_user_permission("u2", suspended=False)

    # App authorization revoked by user.
    fixture.revoke_user("u2", mode="app_auth")
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.set_user_permission("u2", in_installation=True)

    # Token revoked / expired on GitHub.
    fixture.add_user("u3", 7003)
    fixture.revoke_user("u3", mode="token")
    with pytest.raises(PermissionError):
        gh.authorize("u3", sha)
    fixture.add_user("u4", 7004)
    fixture.expire_user_token("u4")
    with pytest.raises(PermissionError):
        gh.authorize("u4", sha)

    # Installation suspended, lost Contents permission, repo removed, transferred, disabled, branch deleted.
    fixture.suspend_installation()
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.unsuspend_installation()

    fixture.set_installation_contents_permission(None)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.set_installation_contents_permission("read")

    fixture.remove_repo_from_installation()
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.add_repo_to_installation()

    fixture.transfer_repo(8888)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.transfer_repo(_binding().owner_id)

    fixture.disable_repo(True)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.disable_repo(False)

    fixture.delete_branch()
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    fixture.restore_branch(sha)
    gh.authorize("u2", sha)

    # API 500, 302 redirect, malformed JSON, rate limit 429 all raise PermissionError.
    fixture.inject_fault("/repositories/", status=500, count=1)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)

    fixture.inject_fault(
        "/user", status=302, headers={"Location": "https://evil.invalid/steal"}, count=1
    )
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)

    fixture.inject_fault("/user", status=200, body=b"{not-json", count=1)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)

    fixture.set_rate_limit(5000, 0)
    with pytest.raises(PermissionError):
        gh.authorize("u2", sha)
    assert gh.metrics_snapshot().rate_limit_hits >= 1


def test_tip_fails_closed_on_overprivileged_token_transfer_and_rate_limit():
    fixture = GitHubFixture(_binding())
    gh = fixture.client()
    assert gh.tip() == fixture.head

    # Overprivileged minted installation token rejected.
    gh.invalidate_installation_token()
    fixture.set_minted_token_override(permissions={"contents": "write", "metadata": "read"})
    with pytest.raises(GitHubBindingError):
        gh.tip()

    # Multi-repo installation token rejected.
    fixture.set_minted_token_override(
        permissions={"contents": "read"},
        repositories=[
            {"id": 303, "owner": {"id": 202}},
            {"id": 999, "owner": {"id": 202}},
        ],
    )
    with pytest.raises(GitHubBindingError):
        gh.tip()
    fixture.set_minted_token_override(permissions=None, repositories=None)

    # Repo transfer rejected by tip().
    fixture.transfer_repo(7777)
    with pytest.raises(GitHubBindingError):
        gh.tip()
    fixture.transfer_repo(202)

    # Rate limit raises GitHubRateLimitError.
    fixture.set_rate_limit(5000, 0)
    with pytest.raises(GitHubRateLimitError):
        gh.tip()


def test_user_installations_pagination_and_unsafe_link_rejection():
    fixture = GitHubFixture(_binding())
    sha = fixture.head
    assert sha is not None
    fixture.add_user("u1", 6001)
    fixture.configure_installations_pagination(
        extra_installations=[
            {"id": 900 + i, "app_id": 1001, "account": {"id": 900 + i}, "permissions": {"contents": "read"}}
            for i in range(3)
        ],
        page_size=2,
    )
    gh = fixture.client()
    # Bound installation appears on page 2 -> succeeds safely.
    gh.authorize("u1", sha)

    # Malicious cross-host Link rel="next" header is rejected fail-closed.
    fixture.configure_installations_pagination(
        extra_installations=[
            {"id": 999, "app_id": 1001, "account": {"id": 999}, "permissions": {"contents": "read"}}
        ],
        page_size=1,
        malicious_next_link="https://attacker.invalid/user/installations?page=2",
    )
    with pytest.raises(PermissionError):
        gh.authorize("u1", sha)


def test_concurrent_authorize_with_revocation():
    fixture = GitHubFixture(_binding())
    sha = fixture.head
    assert sha is not None
    fixture.add_user("u1", 8001)
    fixture.add_user("u2", 8002)
    gh = fixture.client()
    errors: list[Exception] = []

    def worker(subject: str, expect_ok: bool) -> None:
        for _ in range(15):
            try:
                gh.authorize(subject, sha)
            except PermissionError:
                if expect_ok:
                    errors.append(RuntimeError(f"unexpected denial for {subject}"))
            except Exception as exc:
                errors.append(exc)

    threads = [
        threading.Thread(target=worker, args=("u2", True)),
        threading.Thread(target=worker, args=("u2", True)),
        threading.Thread(target=worker, args=("u1", False)),
    ]
    for t in threads:
        t.start()
    fixture.revoke_user("u1", mode="github")
    for t in threads:
        t.join(timeout=10.0)

    assert not errors
    with pytest.raises(PermissionError):
        gh.authorize("u1", sha)
    gh.authorize("u2", sha)


# ---------------------------------------------------------------------------
# Private installation credential acquisition into local bare mirror
# ---------------------------------------------------------------------------


def test_fetch_mirror_with_disposable_local_git_origin_no_credential_exposure(tmp_path: Path):
    origin_dir, sha1 = create_local_bare_origin(
        tmp_path / "origin.git",
        branch="main",
        files={"note.md": "# First revision\n"},
    )
    binding = _binding("main")
    with GitHubFixture(binding, origin_dir=origin_dir, follow_origin=True) as fixture:
        fixture.add_user("u1", 4001)
        gh = fixture.client()
        assert gh.tip() == sha1
        gh.authorize("u1", sha1)

        mirror_dir = tmp_path / "mirror.git"
        captured_cmds: list[list[str]] = []
        captured_envs: list[dict[str, str]] = []
        real_run = subprocess.run

        def spy_run(cmd, *args, **kwargs):
            captured_cmds.append(list(cmd))
            if "env" in kwargs and isinstance(kwargs["env"], dict):
                captured_envs.append(dict(kwargs["env"]))
            return real_run(cmd, *args, **kwargs)

        with patch("github_sync.subprocess.run", side_effect=spy_run):
            result = gh.fetch_mirror(mirror_dir)

        assert result.revision == sha1
        assert result.tip == sha1
        assert result.mirror_dir == mirror_dir.resolve()
        assert result.ref == "refs/heads/main"
        assert stat.S_IMODE(mirror_dir.stat().st_mode) == 0o700

        # Verify Git Smart HTTP actually required Basic auth (401 -> 200).
        git_statuses = [status for _, path, _, status in fixture.request_log if path.startswith("/git/")]
        assert 401 in git_statuses
        assert 200 in git_statuses

        # Verify zero installation tokens leaked into argv, env, or mirror files.
        minted_tokens = list(fixture._inst_tokens.keys())
        assert len(minted_tokens) == 1
        token = minted_tokens[0]
        for cmd in captured_cmds:
            joined = " ".join(cmd)
            assert token not in joined
            assert "http.extraHeader" not in joined
        for env in captured_envs:
            for val in env.values():
                assert token not in val
        config_text = (mirror_dir / "config").read_text(encoding="utf-8")
        assert token not in config_text
        assert "x-access-token" not in config_text

        # Verify fetched blob content inside bare mirror.
        blob = subprocess.check_output(
            ["git", "--git-dir", str(mirror_dir), "show", f"{sha1}:note.md"], text=True
        )
        assert blob == "# First revision\n"

        # Fast-forward commit on origin: fetch updates mirror and preserves ancestry.
        sha2 = commit_to_origin(
            origin_dir,
            branch="main",
            files={"note.md": "# Second revision\n"},
            message="second",
        )
        assert gh.tip() == sha2
        gh.authorize("u1", sha1)  # Ancestor still authorized while catching up.
        gh.authorize("u1", sha2)
        res2 = gh.fetch_mirror(mirror_dir, expected_revision=sha1)
        assert res2.revision == sha1
        assert res2.tip == sha2

        # History rewrite (orphan force push): old revision fails both authorize() and expected_revision check.
        sha3 = commit_to_origin(
            origin_dir,
            branch="main",
            files={"note.md": "# Rewritten lineage\n"},
            message="rewrite",
            orphan=True,
            force=True,
        )
        assert gh.tip() == sha3
        with pytest.raises(PermissionError):
            gh.authorize("u1", sha1)
        gh.authorize("u1", sha3)
        with pytest.raises(GitHubBindingError):
            gh.fetch_mirror(mirror_dir, expected_revision=sha1)
        res3 = gh.fetch_mirror(mirror_dir, expected_revision=sha3)
        assert res3.tip == sha3

        # Reject symlinked mirror_dir.
        sym_mirror = tmp_path / "sym-mirror.git"
        sym_mirror.symlink_to(mirror_dir)
        with pytest.raises(GitHubBindingError):
            gh.fetch_mirror(sym_mirror)

        # Suspended installation blocks acquisition.
        fixture.suspend_installation()
        with pytest.raises(GitHubError):
            gh.fetch_mirror(mirror_dir)


# ---------------------------------------------------------------------------
# Webhook verification, routing, tamper resistance, and durable intake
# ---------------------------------------------------------------------------


def test_webhook_push_force_push_delete_create_and_ping():
    binding = _binding("main")
    fixture = GitHubFixture(binding)
    enqueued: list[tuple[str, str]] = []
    fences: list[str] = []
    order: list[str] = []

    def on_enqueue(delivery_id: str, kind: str) -> None:
        order.append(f"enqueue:{kind}")
        enqueued.append((delivery_id, kind))

    def on_fence() -> None:
        order.append("fence")
        fences.append("fenced")

    wh = Webhook(binding, fixture.webhook_secret, on_enqueue, on_fence)

    # Ping -> 200, no side effects.
    hdr, body = fixture.sign_webhook("ping", {"zen": "keep it simple"}, delivery_id="d-ping")
    assert wh(hdr, body) == 200
    assert enqueued == [] and fences == []

    # Normal push -> 202, enqueue only (no fence).
    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, delivery_id="d-push-1")
    assert wh(hdr, body) == 202
    assert enqueued == [("d-push-1", KIND_PUSH)]
    assert fences == []

    # Force push -> 202, fence BEFORE enqueue.
    order.clear()
    hdr, body = fixture.make_push_webhook("2" * 40, "3" * 40, forced=True, delivery_id="d-force-1")
    assert wh(hdr, body) == 202
    assert order == ["fence", f"enqueue:{KIND_PUSH_FORCED}"]

    # Branch deletion via push (deleted=True or ZERO_SHA) -> 202, fence + enqueue.
    order.clear()
    hdr, body = fixture.make_push_webhook("3" * 40, ZERO_SHA, deleted=True, delivery_id="d-del-push")
    assert wh(hdr, body) == 202
    assert order == ["fence", f"enqueue:{KIND_BRANCH_DELETED}"]

    # Branch deletion via delete event -> 202, fence + enqueue.
    order.clear()
    hdr, body = fixture.sign_webhook(
        "delete",
        {
            "ref_type": "branch",
            "ref": "main",
            "installation": {"id": 101},
            "repository": {"id": 303, "owner": {"id": 202}},
        },
        delivery_id="d-del-ev",
    )
    assert wh(hdr, body) == 202
    assert order == ["fence", f"enqueue:{KIND_BRANCH_DELETED}"]

    # Tag deletion with same name as branch -> 204 ignored.
    hdr, body = fixture.sign_webhook(
        "delete",
        {
            "ref_type": "tag",
            "ref": "main",
            "installation": {"id": 101},
            "repository": {"id": 303, "owner": {"id": 202}},
        },
        delivery_id="d-del-tag",
    )
    assert wh(hdr, body) == 204

    # Branch recreation via create event -> 202 enqueue without fence.
    order.clear()
    hdr, body = fixture.sign_webhook(
        "create",
        {
            "ref_type": "branch",
            "ref": "main",
            "installation": {"id": 101},
            "repository": {"id": 303, "owner": {"id": 202}},
        },
        delivery_id="d-create",
    )
    assert wh(hdr, body) == 202
    assert order == [f"enqueue:{KIND_BRANCH_CREATED}"]


def test_webhook_access_signals_and_repository_transfer():
    binding = _binding("main")
    fixture = GitHubFixture(binding)
    events: list[tuple[str, str]] = []
    fences = [0]

    def on_enqueue(d: str, k: str) -> None:
        events.append((d, k))

    def on_fence() -> None:
        fences[0] += 1

    wh = Webhook(binding, fixture.webhook_secret, on_enqueue, on_fence)

    cases = [
        (
            "installation",
            {"action": "deleted", "installation": {"id": 101, "account": {"id": 202}}},
            KIND_INSTALLATION_DELETED,
            True,
        ),
        (
            "installation",
            {"action": "suspend", "installation": {"id": 101, "account": {"id": 202}}},
            KIND_INSTALLATION_SUSPEND,
            True,
        ),
        (
            "installation",
            {"action": "new_permissions_accepted", "installation": {"id": 101, "account": {"id": 202}}},
            KIND_INSTALLATION_PERMISSIONS,
            True,
        ),
        (
            "installation_repositories",
            {
                "action": "removed",
                "installation": {"id": 101},
                "repositories_removed": [{"id": 999}, {"id": 303}],
            },
            KIND_INSTALLATION_REPO_REMOVED,
            True,
        ),
        (
            "installation_repositories",
            {
                "action": "added",
                "installation": {"id": 101},
                "repositories_added": [{"id": 303}],
            },
            KIND_INSTALLATION_REPO_ADDED,
            False,
        ),
        (
            "repository",
            {
                "action": "transferred",
                "installation": {"id": 101},
                # Repository owner is now the NEW owner (999), previous owner was 202.
                "repository": {"id": 303, "owner": {"id": 999}},
                "changes": {"owner": {"from": {"organization": {"id": 202}}}},
            },
            KIND_REPO_TRANSFERRED,
            True,
        ),
        (
            "repository",
            {
                "action": "deleted",
                "installation": {"id": 101},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_REPO_DELETED,
            True,
        ),
        (
            "repository",
            {
                "action": "privatized",
                "installation": {"id": 101},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_REPO_PRIVATIZED,
            True,
        ),
        (
            "repository",
            {
                "action": "renamed",
                "installation": {"id": 101},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_REPO_RENAMED,
            False,
        ),
        (
            "member",
            {
                "action": "removed",
                "installation": {"id": 101},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_MEMBER_REMOVED,
            True,
        ),
        (
            "member",
            {
                "action": "edited",
                "installation": {"id": 101},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_MEMBER_EDITED,
            True,
        ),
        (
            "membership",
            {"action": "removed", "installation": {"id": 101}, "organization": {"id": 202}},
            KIND_MEMBERSHIP_REMOVED,
            True,
        ),
        (
            "organization",
            {"action": "member_removed", "installation": {"id": 101}, "organization": {"id": 202}},
            KIND_ORG_MEMBER_REMOVED,
            True,
        ),
        (
            "team",
            {
                "action": "removed_from_repository",
                "installation": {"id": 101},
                "organization": {"id": 202},
                "repository": {"id": 303, "owner": {"id": 202}},
            },
            KIND_TEAM_REMOVED_FROM_REPO,
            True,
        ),
        (
            "team",
            {"action": "edited", "installation": {"id": 101}, "organization": {"id": 202}},
            KIND_TEAM_EDITED,
            True,
        ),
        (
            "team",
            {"action": "deleted", "installation": {"id": 101}, "organization": {"id": 202}},
            KIND_TEAM_DELETED,
            True,
        ),
        (
            "github_app_authorization",
            {"action": "revoked", "sender": {"id": 5001}},
            KIND_APP_AUTH_REVOKED,
            True,
        ),
        (
            "meta",
            {"action": "deleted"},
            KIND_META_DELETED,
            True,
        ),
    ]

    expected_fences = 0
    for idx, (ev, payload, expected_kind, should_fence) in enumerate(cases):
        hdr, body = fixture.sign_webhook(ev, payload, delivery_id=f"del-case-{idx}")
        assert wh(hdr, body) == 202, f"case {ev}:{payload.get('action')}"
        assert events[-1] == (f"del-case-{idx}", expected_kind)
        if should_fence:
            expected_fences += 1
        assert fences[0] == expected_fences


def test_webhook_strict_signature_tamper_id_branch_and_limits():
    binding = _binding("main")
    fixture = GitHubFixture(binding)
    enqueued: list[tuple[str, str]] = []
    fences = [0]
    wh = Webhook(
        binding,
        fixture.webhook_secret,
        lambda d, k: enqueued.append((d, k)),
        lambda: fences.__setitem__(0, fences[0] + 1),
        max_body_bytes=4096,
        max_json_depth=8,
    )

    # Empty body -> 400.
    assert wh({}, b"") == 400

    # Oversized body -> 413 BEFORE signature or JSON check.
    assert wh({}, b"x" * 4097) == 413

    # Signature verified BEFORE JSON parsing: invalid signature on invalid JSON -> 401 (not 400).
    assert (
        wh(
            {
                "X-Hub-Signature-256": "sha256=" + "0" * 64,
                "X-GitHub-Event": "push",
                "X-GitHub-Delivery": "d-1",
            },
            b"{not-json",
        )
        == 401
    )

    # Tampered 1 byte after signing -> 401.
    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40)
    assert wh(hdr, body + b" ") == 401

    # Wrong secret -> 401.
    bad_hdr, bad_body = fixture.sign_webhook("ping", {}, secret=b"wrong-secret")
    assert wh(bad_hdr, bad_body) == 401

    # Uppercase hex signature or SHA-1 header only -> 401.
    sig = hdr["X-Hub-Signature-256"]
    assert wh({**hdr, "X-Hub-Signature-256": sig.upper()}, body) == 401
    assert wh({"X-Hub-Signature": "sha1=" + "a" * 40, "X-GitHub-Event": "push", "X-GitHub-Delivery": "d"}, body) == 401

    # Non-JSON Content-Type -> 415.
    form_hdr, form_body = fixture.sign_webhook(
        "push", {"ref": "refs/heads/main"}, content_type="application/x-www-form-urlencoded"
    )
    assert wh(form_hdr, form_body) == 415

    # Duplicate conflicting critical header (case collision) -> 400.
    dup_hdr = dict(hdr)
    dup_hdr["x-hub-signature-256"] = hdr["X-Hub-Signature-256"]
    assert wh(dup_hdr, body) == 400

    # Duplicate JSON key smuggling -> 400.
    raw_dup = b'{"ref":"refs/heads/other","ref":"refs/heads/main"}'
    sig_dup = "sha256=" + hmac.new(fixture.webhook_secret, raw_dup, hashlib.sha256).hexdigest()
    assert (
        wh(
            {
                "X-Hub-Signature-256": sig_dup,
                "X-GitHub-Event": "push",
                "X-GitHub-Delivery": "d-dup-key",
            },
            raw_dup,
        )
        == 400
    )

    # Excessive JSON nesting depth -> 400.
    raw_deep = b'{"a":' * 12 + b"1" + b"}" * 12
    sig_deep = "sha256=" + hmac.new(fixture.webhook_secret, raw_deep, hashlib.sha256).hexdigest()
    assert (
        wh(
            {
                "X-Hub-Signature-256": sig_deep,
                "X-GitHub-Event": "push",
                "X-GitHub-Delivery": "d-deep",
            },
            raw_deep,
        )
        == 400
    )

    # NaN constant -> 400.
    raw_nan = b'{"x":NaN}'
    sig_nan = "sha256=" + hmac.new(fixture.webhook_secret, raw_nan, hashlib.sha256).hexdigest()
    assert (
        wh(
            {
                "X-Hub-Signature-256": sig_nan,
                "X-GitHub-Event": "push",
                "X-GitHub-Delivery": "d-nan",
            },
            raw_nan,
        )
        == 400
    )

    # Branch prefix collision & wrong numeric IDs -> 204 ignored.
    for kwargs in [
        {"branch": "main-2"},
        {"branch": "main/extra"},
        {"installation_id": 999},
        {"owner_id": 999},
        {"repo_id": 999},
    ]:
        h, b = fixture.make_push_webhook("1" * 40, "2" * 40, **kwargs)
        assert wh(h, b) == 204

    # Malformed numeric IDs (bool, string, <=0) -> 400.
    for bad_payload in [
        {"ref": "refs/heads/main", "installation": {"id": True}, "repository": {"id": 303, "owner": {"id": 202}}},
        {"ref": "refs/heads/main", "installation": {"id": "101"}, "repository": {"id": 303, "owner": {"id": 202}}},
        {"ref": "refs/heads/main", "installation": {"id": 101}, "repository": {"id": 0, "owner": {"id": 202}}},
        {"ref": "refs/heads/main", "installation": {"id": 101}, "repository": {"id": 303, "owner": {"id": 202}}, "forced": "yes"},
    ]:
        h, b = fixture.sign_webhook("push", bad_payload)
        assert wh(h, b) == 400

    assert enqueued == []
    assert fences[0] == 0


def test_webhook_never_acknowledges_failed_enqueue_or_fence_and_tolerates_redelivery():
    binding = _binding("main")
    fixture = GitHubFixture(binding)
    seen: list[tuple[str, str]] = []
    fail_enqueue = [True]
    fail_fence = [False]

    def enqueue(delivery_id: str, kind: str) -> None:
        if fail_enqueue[0]:
            raise RuntimeError("disk full")
        seen.append((delivery_id, kind))

    def fence() -> None:
        if fail_fence[0]:
            raise RuntimeError("fence lock failed")

    wh = Webhook(binding, fixture.webhook_secret, enqueue, fence)

    hdr, body = fixture.make_push_webhook("1" * 40, "2" * 40, delivery_id="del-retry-1")
    assert wh(hdr, body) == 503
    assert seen == []

    # Retry succeeds and redelivery passes through to controller dedupe.
    fail_enqueue[0] = False
    assert wh(hdr, body) == 202
    assert wh(hdr, body) == 202
    assert seen == [("del-retry-1", KIND_PUSH), ("del-retry-1", KIND_PUSH)]

    # If fence fails, returns 503 and does NOT enqueue.
    fail_fence[0] = True
    hdr_f, body_f = fixture.make_push_webhook("2" * 40, "3" * 40, forced=True, delivery_id="del-fence-fail")
    assert wh(hdr_f, body_f) == 503
    assert len(seen) == 2


def test_slash_branch_wrong_app_key_and_dict_user_links(tmp_path: Path):
    binding = _binding("release/v1.0")
    origin_dir, sha1 = create_local_bare_origin(
        tmp_path / "slash-origin.git",
        branch="release/v1.0",
        files={"doc.md": "# Release branch\n"},
    )
    with GitHubFixture(binding, origin_dir=origin_dir, follow_origin=True) as fixture:
        link = fixture.add_user("u1", 9101)
        # Plain dict mapping works as user_links.
        gh = fixture.client(user_links={"u1": link})
        assert gh.tip() == sha1
        gh.authorize("u1", sha1)
        res = gh.fetch_mirror(tmp_path / "slash-mirror.git")
        assert res.tip == sha1
        assert res.ref == "refs/heads/release/v1.0"

        # Revoking cached installation token fails closed and invalidates cache; next call mints fresh token.
        fixture.revoke_installation_tokens()
        with pytest.raises(GitHubError):
            gh.tip()
        assert gh.tip() == sha1

        # Wrong App private key (forged RS256 JWT) is cryptographically rejected by fixture.
        other_fixture = GitHubFixture(binding, app_id=1001)
        bad_gh = fixture.client(app_credentials=other_fixture.app_credentials)
        with pytest.raises(GitHubAuthorizationError):
            bad_gh.tip()
        with pytest.raises(PermissionError):
            bad_gh.authorize("u1", sha1)

        # Missing or failing user_links resolver fails closed with PermissionError.
        no_links_gh = fixture.client(user_links=None)
        with pytest.raises(PermissionError):
            no_links_gh.authorize("u1", sha1)

        def boom(_subject: str) -> UserLink | None:
            raise RuntimeError("sqlite busy")

        err_links_gh = fixture.client(user_links=boom)
        with pytest.raises(PermissionError):
            err_links_gh.authorize("u1", sha1)

        # Webhook matches exact slash branch and rejects prefix collision.
        enqueued: list[tuple[str, str]] = []
        wh = Webhook(binding, fixture.webhook_secret, lambda d, k: enqueued.append((d, k)), lambda: None)
        h_ok, b_ok = fixture.make_push_webhook("1" * 40, sha1, branch="release/v1.0", delivery_id="slash-1")
        h_bad, b_bad = fixture.make_push_webhook("1" * 40, sha1, branch="release/v1.0-extra", delivery_id="slash-2")
        assert wh(h_ok, b_ok) == 202
        assert wh(h_bad, b_bad) == 204
        assert enqueued == [("slash-1", KIND_PUSH)]
