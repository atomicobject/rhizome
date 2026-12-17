"""Single-vault controller. Slow Git, policy and guest calls never own the state lock."""

from __future__ import annotations

import re
import sqlite3
import subprocess
import threading
import time

from publication import Journal


class HostedVault:
    def __init__(
        self,
        journal: Journal,
        vault,
        github,
        identity,
        publisher,
        pool,
        *,
        clock=time.monotonic,
        idle=900,
        recent=3600,
        interval=60,
    ):
        self.db = journal
        self.vault = vault
        self.github = github
        self.identity = identity
        self.publisher = publisher
        self.pool = pool
        self.clock, self.idle, self.recent, self.interval = (
            clock,
            idle,
            recent,
            interval,
        )
        self._gate = threading.RLock()
        self._build = threading.Lock()
        self._active = None
        self._visits = {}
        self._last_sync = float("-inf")
        self._wake = threading.Event()
        self._stop = threading.Event()
        self._worker = None
        self.last_error = None

    def enqueue(self, delivery_id, kind):
        if self.db.enqueue(delivery_id, kind):
            self._wake.set()

    def fence(self):
        self._retire("access_changed")
        self._wake.set()

    def revoke(self, subject):
        with self._gate:
            self.db.revoke(subject)
            self._visits.pop(subject, None)
        self.identity.revoke(subject)

    def _retire(self, reason, *, rewrite=False, expected=None):
        with self._gate:
            if expected is not None and expected is not self._active:
                return
            self.db.fence(reason, rewrite=rewrite)
            old, self._active = self._active, None
        if old:
            old.release()

    def _descends(self, old, new):
        return not old or old == new or self.publisher.checkout.is_ancestor(old, new)

    def _check(self, subject, epoch, operation, revision, base):
        if epoch:
            raise PermissionError("subject fenced")
        self.identity.authorize(subject, self.vault, operation)
        self.github.authorize(subject, revision)
        if not self._descends(revision, self.github.tip()):
            raise PermissionError("revision no longer reachable")
        with self._gate:
            current = self.db.version()
            if self._stop.is_set() or epoch != self.db.subject_epoch(subject):
                raise PermissionError("revoked")
            if (base.fence, base.generation) != (current.fence, current.generation):
                raise RuntimeError("stale reader")

    def _prepare(self, subject, epoch, base, artifact):
        lease = self.db.reserve(base)
        claim = self.pool.acquire(self.vault, replacing=bool(base.lease), timeout=30)
        try:
            guest = claim.guest
            self.db.register(
                lease, guest.fingerprint, guest.challenge, artifact.revision
            )
            key, data = self.db.load(artifact)

            def authorize():
                self._check(subject, epoch, "read", artifact.revision, base)

            authorize()
            guest.open(
                self.vault,
                artifact.revision,
                base.generation + 1,
                lease,
                key,
                data,
                authorize,
            )
            return lease, claim
        except BaseException:
            claim.release()
            raise

    def refresh(self, subject, *, resident=True, relocate=False):
        """Coalesce concurrent opens and take a fresh tip even after a missed notification."""
        with self._build:
            epoch = self.db.subject_epoch(subject)
            if epoch:
                raise PermissionError("subject fenced")
            self.identity.authorize(subject, self.vault, "read")
            ticket = self.db.scalar("SELECT dirty FROM binding")
            tip = self.github.tip()
            if not re.fullmatch("[0-9a-f]{40}", tip):
                raise PermissionError("unverified tip")
            self.github.authorize(subject, tip)
            self.db.desired(tip, ticket)
            base = self.db.version()
            if (
                not self._descends(base.revision, tip)
                and base.reason != "history_rewritten"
            ):
                self._retire("history_rewritten", rewrite=True)
                base = self.db.version()
            self._last_sync = self.clock()
            if (
                base.revision == tip
                and not relocate
                and (base.lease or not resident)
                and not base.reason
            ):
                return
            claim = None
            try:
                if base.revision == tip:
                    artifact = self.db.current()
                else:
                    artifact = self.db.stage(tip, *self.publisher.build(tip))
                lease = ""
                if resident or base.lease:
                    lease, claim = self._prepare(subject, epoch, base, artifact)
                self._check(subject, epoch, "read", tip, base)
                with self._gate:
                    if self._stop.is_set():
                        raise RuntimeError("controller stopped")
                    self.db.commit(base, artifact, lease, subject, epoch)
                    old, self._active = self._active, claim
                    claim = None
            except BaseException:
                self.db.abort(base, base.reason or "refresh_failed")
                if claim:
                    claim.release()
                raise
            if old:
                old.release()

    def status(self, subject):
        if not self.db.version().lease:
            self.refresh(subject)
        base = self.db.version()
        epoch = self.db.subject_epoch(subject)
        if not base.lease:
            raise PermissionError("reader unavailable")
        self._check(subject, epoch, "read", base.revision, base)
        with self._gate:
            if self.db.version() != base or self.db.subject_epoch(subject) != epoch:
                raise RuntimeError("stale status")
            if (
                self.db.scalar(
                    "SELECT revision FROM outbox WHERE generation=?", (base.generation,)
                )
                != base.revision
            ):
                raise RuntimeError("missing publication")
            self._visits[subject] = self.clock()
            return {
                "generation": base.generation,
                "revision": base.revision,
                "stale": bool(base.reason),
                "reason": base.reason,
            }

    def _request(self, subject, generation, operation, value):
        with self._gate:
            base, claim = self.db.version(), self._active
            epoch = self.db.subject_epoch(subject)
            if not claim or base.generation != generation:
                raise RuntimeError("stale generation")

        def authorize():
            self._check(subject, epoch, operation, base.revision, base)

        authorize()
        try:
            result = claim.guest.request(subject, operation, value, authorize)
        except (EOFError, ConnectionError):
            self._retire("disconnected", expected=claim)
            raise RuntimeError("reader disconnected") from None
        authorize()
        with self._gate:
            if claim is not self._active or self.db.subject_epoch(subject) != epoch:
                raise RuntimeError("stale response")
            self._visits[subject] = self.clock()
        return result

    def search(self, subject, generation, query):
        return self._request(subject, generation, "search", query)

    def read(self, subject, generation, handle):
        return self._request(subject, generation, "read", handle)

    def maintain(self):
        with self._gate:
            now = self.clock()
            self._visits = {
                s: t for s, t in self._visits.items() if now - t < self.recent
            }
            visitors = sorted(self._visits, key=self._visits.get, reverse=True)
            resident = bool(visitors and now - self._visits[visitors[0]] < self.idle)
            idle = self._active if not resident else None
        if idle:
            self._retire("idle", expected=idle)
        moves = self.pool.maintain()
        relocate = resident and self.vault in moves
        if not visitors or (
            not relocate
            and not self.db.scalar("SELECT dirty FROM binding")
            and now - self._last_sync < self.interval
        ):
            return
        for subject in visitors:
            try:
                self.refresh(subject, resident=resident, relocate=relocate)
                return
            except PermissionError:
                continue

    def start(self):
        def work():
            while not self._stop.is_set():
                self._wake.clear()
                try:
                    self.maintain()
                    self.last_error = None
                except (
                    ValueError,
                    RuntimeError,
                    OSError,
                    sqlite3.Error,
                    subprocess.SubprocessError,
                ) as exc:
                    self.last_error = type(exc).__name__
                    # Keep the last verified generation. Do not log SDK errors or payloads.
                    self._stop.wait(1)
                self._wake.wait(min(1.0, self.interval))

        self._worker = threading.Thread(target=work, daemon=True)
        self._worker.start()

    def close(self):
        self._stop.set()
        self._wake.set()
        if self._worker:
            self._worker.join()
        with self._build:
            self._retire("closed")
            self.publisher.close()
