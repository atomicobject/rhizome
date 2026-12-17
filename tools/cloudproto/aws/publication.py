"""Single-controller journal for one binding. Never hold a transaction across I/O."""

from __future__ import annotations

import fcntl
import hashlib
import json
import os
import secrets
import sqlite3
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from threading import RLock

from cryptography.hazmat.primitives.ciphers.aead import AESGCM


@dataclass(frozen=True)
class Version:
    generation: int
    lineage: int
    revision: str
    digest: str
    lease: str
    fence: int
    reason: str


@dataclass(frozen=True)
class Artifact:
    revision: str
    digest: str
    wrapped_key: bytes


_SCHEMA = """
CREATE TABLE IF NOT EXISTS binding(
    singleton INTEGER PRIMARY KEY CHECK(singleton=1), identity TEXT NOT NULL,
    desired TEXT DEFAULT '', revision TEXT DEFAULT '', digest TEXT DEFAULT '',
    wrapped_key BLOB, generation INTEGER DEFAULT 0, lineage INTEGER DEFAULT 0,
    lease TEXT DEFAULT '', pending TEXT DEFAULT '', fence INTEGER DEFAULT 0,
    reason TEXT DEFAULT '', dirty INTEGER DEFAULT 1
);
CREATE TABLE IF NOT EXISTS recipients(
    lease TEXT PRIMARY KEY, fingerprint TEXT UNIQUE NOT NULL,
    challenge TEXT UNIQUE NOT NULL, lineage INTEGER NOT NULL, revision TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS blocked(subject TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS subjects(subject TEXT PRIMARY KEY, epoch INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS outbox(generation INTEGER PRIMARY KEY, revision TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS deliveries(id TEXT PRIMARY KEY, kind TEXT NOT NULL);
"""


def private_file(path: Path, data: bytes):
    fd = os.open(path, os.O_CREAT | os.O_WRONLY | os.O_EXCL, 0o600)
    with os.fdopen(fd, "wb") as stream:
        stream.write(data)
        stream.flush()
        os.fsync(fd)
    directory = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(directory)
    finally:
        os.close(directory)


class Journal:
    def __init__(self, root: Path, identity: str):
        root.mkdir(parents=True, mode=0o700, exist_ok=True)
        if (
            root.is_symlink()
            or root.stat().st_mode & 0o077
            or root.stat().st_uid != os.getuid()
        ):
            raise PermissionError("private controller directory required")
        self.root = root
        self._lock = RLock()
        self._owner = (root / "owner").open("a")
        try:
            fcntl.flock(self._owner, fcntl.LOCK_EX | fcntl.LOCK_NB)
            self._db = sqlite3.connect(root / "journal.sqlite", check_same_thread=False)
            self._db.executescript(_SCHEMA)
            with self.write() as db:
                db.execute(
                    "INSERT OR IGNORE INTO binding(singleton,identity) VALUES(1,?)",
                    (identity,),
                )
                if self.scalar("SELECT identity FROM binding") != identity:
                    raise PermissionError("repository binding changed")
                db.execute(
                    "UPDATE binding SET pending='',lease='',fence=fence+1,dirty=1"
                )
            # Local simulation only. The cloud adapter wraps under an attestation-bound KMS key.
            key = root / "local-wrapping-key"
            if not key.exists() and not self.version().digest:
                private_file(key, AESGCM.generate_key(bit_length=256))
            self._wrapper = AESGCM(key.read_bytes())
        except BaseException:
            if hasattr(self, "_db"):
                self._db.close()
            self._owner.close()
            raise

    def close(self):
        with self._lock:
            self._db.close()
            self._owner.close()

    @contextmanager
    def write(self):
        with self._lock, self._db:
            self._db.execute("BEGIN IMMEDIATE")
            yield self._db

    def scalar(self, sql, args=()):
        with self._lock:
            row = self._db.execute(sql, args).fetchone()
            return None if row is None else row[0]

    def version(self):
        with self._lock:
            return Version(
                *self._db.execute(
                    "SELECT generation,lineage,revision,digest,lease,fence,reason FROM binding"
                ).fetchone()
            )

    def stage(self, revision, key, ciphertext, manifest=None):
        digest = hashlib.sha256(ciphertext).hexdigest()
        path = self.root / digest
        if not path.exists():
            private_file(path, ciphertext)
        nonce = os.urandom(12)
        wrapped = self._wrapper.encrypt(
            nonce,
            key + json.dumps(manifest or []).encode(),
            (revision + digest).encode(),
        )
        return Artifact(revision, digest, nonce + wrapped)

    def current(self):
        with self._lock:
            return Artifact(
                *self._db.execute(
                    "SELECT revision,digest,wrapped_key FROM binding"
                ).fetchone()
            )

    def load(self, artifact):
        data = (self.root / artifact.digest).read_bytes()
        if hashlib.sha256(data).hexdigest() != artifact.digest:
            raise ValueError("invalid sealed object")
        wrapped = self._unwrap(artifact)
        labels = {
            "s_" + e["id"]: e["path"].removeprefix("notes/")
            for e in json.loads(wrapped[32:])
        }
        return wrapped[:32], data, labels

    def manifest(self):
        artifact = self.current()
        return json.loads(self._unwrap(artifact)[32:]) if artifact.digest else []

    def _unwrap(self, artifact):
        blob = artifact.wrapped_key
        return self._wrapper.decrypt(
            blob[:12], blob[12:], (artifact.revision + artifact.digest).encode()
        )

    def enqueue(self, delivery_id, kind, *, invalidate=False, subjects=()):
        with self.write() as db:
            previous = self.scalar(
                "SELECT kind FROM deliveries WHERE id=?", (delivery_id,)
            )
            if previous is not None:
                if previous != kind:
                    raise ValueError("delivery collision")
                return False
            db.execute("INSERT INTO deliveries VALUES(?,?)", (delivery_id, kind))
            if invalidate:
                db.execute(
                    "UPDATE binding SET fence=fence+1,pending='',lease='',reason='access_changed'"
                )
            for subject in subjects:
                db.execute(
                    "INSERT INTO subjects VALUES(?,1) ON CONFLICT(subject) DO UPDATE SET epoch=epoch+1",
                    (subject,),
                )
            db.execute("UPDATE binding SET dirty=dirty+1")
            return True

    def desired(self, revision, ticket):
        with self.write() as db:
            db.execute(
                "UPDATE binding SET desired=?,dirty=dirty-? WHERE dirty>=?",
                (revision, ticket, ticket),
            )

    def fence(self, reason="access_changed", *, rewrite=False):
        with self.write() as db:
            db.execute(
                "UPDATE binding SET fence=fence+1,pending='',lease='',dirty=dirty+1,"
                "reason=?,lineage=lineage+?",
                (reason, int(rewrite)),
            )

    def subject_epoch(self, subject):
        return (
            self.scalar("SELECT epoch FROM subjects WHERE subject=?", (subject,)) or 0
        )

    def blocked(self, subject):
        return bool(self.scalar("SELECT 1 FROM blocked WHERE subject=?", (subject,)))

    def revoke(self, subject):
        with self.write() as db:
            db.execute("INSERT OR IGNORE INTO blocked VALUES(?)", (subject,))
            db.execute(
                "INSERT INTO subjects VALUES(?,1) ON CONFLICT(subject) DO UPDATE SET epoch=epoch+1",
                (subject,),
            )

    def reserve(self, base: Version):
        lease = secrets.token_hex(16)
        with self.write() as db:
            if self.version() != base or self.scalar("SELECT pending FROM binding"):
                raise RuntimeError("stale preparation")
            db.execute("UPDATE binding SET pending=?", (lease,))
        return lease

    def register(self, lease, fingerprint, challenge, revision):
        with self.write() as db:
            if (
                not fingerprint
                or not challenge
                or lease != self.scalar("SELECT pending FROM binding")
            ):
                raise PermissionError("inactive assignment")
            try:
                db.execute(
                    "INSERT INTO recipients VALUES(?,?,?,?,?)",
                    (lease, fingerprint, challenge, self.version().lineage, revision),
                )
            except sqlite3.IntegrityError:
                raise PermissionError("recipient already assigned") from None

    def abort(self, base: Version, reason: str):
        with self.write() as db:
            if self.version() == base:
                db.execute(
                    "UPDATE binding SET pending='',reason=?,dirty=dirty+1", (reason,)
                )

    def commit(
        self, base: Version, artifact: Artifact, lease: str, subject: str, epoch: int
    ):
        with self.write() as db:
            if self.version() != base or self.subject_epoch(subject) != epoch:
                raise RuntimeError("stale handoff")
            if lease != self.scalar("SELECT pending FROM binding"):
                raise RuntimeError("lease replaced")
            if lease and not self.scalar(
                "SELECT 1 FROM recipients WHERE lease=? AND lineage=? AND revision=?",
                (lease, base.lineage, artifact.revision),
            ):
                raise PermissionError("unregistered recipient")
            generation = base.generation + 1
            db.execute(
                "UPDATE binding SET revision=?,digest=?,wrapped_key=?,generation=?,lease=?,"
                "pending='',reason=''",
                (
                    artifact.revision,
                    artifact.digest,
                    artifact.wrapped_key,
                    generation,
                    lease,
                ),
            )
            db.execute(
                "INSERT INTO outbox VALUES(?,?)", (generation, artifact.revision)
            )
            db.execute("DELETE FROM outbox WHERE generation<=?", (generation - 64,))
            return generation
