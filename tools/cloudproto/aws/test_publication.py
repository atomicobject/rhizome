"""Failure injection against durable controller state. No cloud services."""

from concurrent.futures import ThreadPoolExecutor
from types import SimpleNamespace
from unittest.mock import Mock

import pytest

from hosted import HostedVault
from publication import Journal

A, B, C, REWRITE = (ch * 40 for ch in "abcd")


def test_one_recipient_survives_restart_between_envelopes(tmp_path):
    db = Journal(tmp_path, "repo")
    lease = db.reserve(db.version())

    def register(i):
        try:
            db.register(lease, str(i), str(i), A)
            return i
        except PermissionError:
            return None

    with ThreadPoolExecutor(2) as workers:
        winners = [i for i in workers.map(register, range(2)) if i is not None]
    assert len(winners) == 1
    with pytest.raises(BlockingIOError):
        Journal(tmp_path, "repo")
    db.close()
    with pytest.raises(PermissionError):
        Journal(tmp_path, "other")
    db = Journal(tmp_path, "repo")
    with pytest.raises(PermissionError):
        db.register(lease, "fresh", "fresh", A)
    new = db.reserve(db.version())
    with pytest.raises(PermissionError):
        db.register(new, str(winners[0]), "fresh", A)
    db.close()


class Guest:
    def __init__(self, n):
        self.fingerprint = self.challenge = str(n)
        self.after_request = lambda: None

    def open(self, vault, revision, generation, lease, key, data, authorize):
        authorize()
        assert data == revision.encode() and key == b"k" * 32
        self.revision = revision

    def request(self, subject, op, value, authorize):
        authorize()
        self.after_request()
        authorize()
        return self.revision.encode()


class Pool:
    def __init__(self):
        self.live = set()
        self.boots = 0

    def acquire(self, vault, **kwargs):
        self.boots += 1
        guest = Guest(self.boots)
        self.live.add(guest)
        return SimpleNamespace(
            guest=guest, healthy=True, release=lambda: self.live.remove(guest)
        )

    def maintain(self):
        return []


class Source:
    head = A

    def __init__(self):
        self.checkout = self
        self.built = []

    def tip(self):
        return self.head

    def authorize(self, subject, revision):
        if subject not in {"u1", "u2"} or not self.head:
            raise PermissionError()

        if self.head != revision and not self.is_ancestor(revision, self.head):
            raise PermissionError("wrong lineage")

    def fetch(self, revision):
        pass

    def is_ancestor(self, a, b):
        return a < b and b != REWRITE

    def build(self, revision):
        self.built.append(revision)
        return b"k" * 32, revision.encode()

    def close(self):
        pass


@pytest.fixture
def service(tmp_path):
    db = Journal(tmp_path, "repo")
    source = Source()
    vault = HostedVault(db, "vault", source, Mock(), source, Pool())
    try:
        yield vault
    finally:
        vault.close()
        assert not vault.pool.live
        db.close()


def test_shared_open_notification_and_resume(service):
    with ThreadPoolExecutor(4) as workers:
        statuses = list(workers.map(service.status, ["u1", "u2"] * 2))
    assert {s["generation"] for s in statuses} == {1}
    assert service.pool.boots == 1
    assert service.read("u1", 1, "id") == A.encode()
    service.enqueue("abc", "push")
    service.enqueue("abc", "push")
    with pytest.raises(ValueError):
        service.enqueue("abc", "removal")
    service.github.head = B
    service.maintain()
    assert service.db.scalar("SELECT count(*) FROM outbox") == 2
    assert service.status("u2")["generation"] == 2
    with pytest.raises(RuntimeError):
        service.read("u1", 1, "id")
    service.close()
    folder = service.db.root
    service.db.close()
    service.db = Journal(folder, "repo")
    resumed = HostedVault(
        service.db, "vault", service.github, Mock(), service.publisher, service.pool
    )
    assert resumed.status("u2")["revision"] == B
    assert resumed.publisher.built == [A, B]
    resumed.close()


def test_revocation_during_answer_leaves_peer_live(service):
    service.status("u1")
    (guest,) = service.pool.live
    guest.after_request = lambda: service.revoke("u1")
    with pytest.raises(PermissionError):
        service.read("u1", 1, "id")
    guest.after_request = lambda: None
    with pytest.raises(PermissionError):
        service.read("u1", 1, "id")
    assert service.read("u2", 1, "id") == A.encode()
    assert service.pool.boots == 1


def test_handoff_during_answer_fences_old_generation(service):
    service.status("u1")
    (guest,) = service.pool.live
    service.github.head = B
    guest.after_request = lambda: service.refresh("u2", relocate=True)
    with pytest.raises(RuntimeError):
        service.read("u1", 1, "id")
    assert service.read("u2", 2, "id") == B.encode()
    assert len(service.pool.live) == 1


def test_failed_replacement_preserves_reader_unless_rewrite(service, monkeypatch):
    service.status("u1")
    service.github.head = B
    with monkeypatch.context() as patch:
        patch.setattr(service.pool, "acquire", Mock(side_effect=TimeoutError()))
        with pytest.raises(TimeoutError):
            service.refresh("u1")
        assert service.status("u2")["stale"]
        assert service.read("u2", 1, "id") == A.encode()
        service.github.head = REWRITE
        with pytest.raises(PermissionError):
            service.read("u2", 1, "id")
        with pytest.raises(TimeoutError):
            service.refresh("u1")
        assert not service.pool.live
    assert service.status("u1")["revision"] == REWRITE
    assert service.db.version().lineage == 1


def test_burst_while_building_makes_progress(service, monkeypatch):
    service.status("u1")
    service.github.head = B
    build = service.publisher.build

    def advance(revision):
        service.github.head = C
        service.enqueue("c", "push")
        return build(revision)

    monkeypatch.setattr(service.publisher, "build", advance)
    service.refresh("u1")
    assert service.status("u1")["revision"] == B
    service.maintain()
    assert service.status("u1")["revision"] == C


def test_dormant_vault_does_not_boot_on_webhook(service):
    service.enqueue("a", "push")
    service.maintain()
    assert not service.pool.boots and not service.github.built
    service.status("u1")
    now = service.clock()
    service.clock = lambda: now + 1000
    service.github.head = B
    service.maintain()
    assert service.publisher.built == [A, B]
    assert not service.pool.live
    service.github.head = C
    service.clock = lambda: now + 4000
    service.maintain()
    assert service.publisher.built == [A, B]
    assert service.status("u1")["revision"] == C


def test_replacement_does_not_survive_a_fence_between_envelopes(service, monkeypatch):
    service.status("u1")
    service.github.head = B
    original = Guest.open

    def interrupt(self, *args):
        service.fence()
        original(self, *args)

    monkeypatch.setattr(Guest, "open", interrupt)
    with pytest.raises(RuntimeError):
        service.refresh("u1")
    assert not service.pool.live
    assert service.db.version().generation == 1
    assert service.db.scalar("SELECT count(*) FROM outbox") == 1


def test_corrupt_sealed_artifact_fails_closed(service):
    service.status("u1")
    service.fence()
    (service.db.root / service.db.version().digest).write_bytes(b"bad")
    with pytest.raises(ValueError):
        service.status("u1")
    assert not service.pool.live


def test_missing_branch_or_link_cannot_use_a_cached_guest(service):
    service.status("u1")
    with pytest.raises(PermissionError):
        service.search("unlinked", 1, "x")
    service.github.head = None
    with pytest.raises(PermissionError):
        service.status("u1")
    with pytest.raises(PermissionError):
        service.search("u1", 1, "x")


def test_broken_session_is_destroyed_before_next_read(service, monkeypatch):
    service.status("u1")
    (guest,) = service.pool.live
    monkeypatch.setattr(guest, "request", Mock(side_effect=EOFError()))
    with pytest.raises(RuntimeError):
        service.read("u1", 1, "id")
    assert not service.pool.live
    assert service.status("u1")["generation"] == 2
    assert guest not in service.pool.live
    assert service.pool.boots == 2


def test_rewrite_fences_queued_build(service, monkeypatch):
    service.status("u1")
    service.github.head = B
    build = service.publisher.build

    def rewrite(revision):
        service.github.head = REWRITE
        return build(revision)

    monkeypatch.setattr(service.publisher, "build", rewrite)
    with pytest.raises(PermissionError):
        service.refresh("u1")
    assert service.db.version().revision == A
    with pytest.raises(PermissionError):
        service.status("u1")
    service.refresh("u2")
    assert service.status("u1")["revision"] == REWRITE
    assert service.db.version().lineage == 1


def test_real_pool_consolidates_then_replaces_lost_host(tmp_path):
    from contextlib import ExitStack
    from itertools import count

    from warm_pool import Pool

    guests = count()
    clock = [0.0]
    with ExitStack() as stack:
        pool = Pool(
            lambda h, i: Guest(next(guests)),
            lambda g: None,
            background=False,
            clock=lambda: clock[0],
        )
        stack.callback(pool.close)
        services = []
        for i in range(5):
            vault = f"vault{i}"
            db = Journal(tmp_path / vault, vault)
            stack.callback(db.close)
            source = Source()
            svc = HostedVault(
                db,
                vault,
                source,
                Mock(),
                source,
                pool,
                idle=1800,
                clock=lambda: clock[0],
            )
            stack.callback(svc.close)
            services.append(svc)
            pool.maintain()
            svc.status("u1")
        assert pool.stats().ready_hosts == 2
        for svc in services[:3]:
            svc.close()
        keep = services[-1]
        clock[0] = 901
        for svc in services[3:]:
            svc.maintain()
        pool.maintain()
        assert pool.stats().active_claims == 2
        assert pool.stats().ready_hosts == 1
        assert max(svc.db.version().generation for svc in services[3:]) == 2
        gen = keep.status("u1")["generation"]
        pool.mark_host_unhealthy(keep._active.host_id)
        with pytest.raises(RuntimeError):
            keep.read("u1", gen, "old")
        assert keep.status("u1")["generation"] > gen


def test_silent_subscriptions_do_not_burn_access_budget(service):
    first = service.status("u1")
    state = tuple(first[name] for name in ("generation", "revision", "stale", "reason"))
    service.identity.reset_mock()
    assert not service.subscription_changed("u1", state)
    service.identity.authorize.assert_not_called()
    service.revoke("u1")
    with pytest.raises(PermissionError):
        service.subscription_changed("u1", state)
