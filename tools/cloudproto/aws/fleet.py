"""Single-driver ownership of a temporary reader fleet."""

from collections.abc import Callable
from contextlib import contextmanager
from dataclasses import dataclass, field
from enum import Enum, auto
from threading import Event, Lock, Thread
from time import monotonic


class State(Enum):
    ABSENT = auto()
    STARTING = auto()
    READY = auto()
    DRAINING = auto()


@dataclass
class Lease:
    # Serialize the ordered mailbox for one vault. Other vaults run independently.
    lock: Lock = field(default_factory=Lock)
    generation: int = 0
    state: State = State.ABSENT
    handle: str | None = None
    reader: object | None = None
    last_use: float = 0


class Fleet:
    def __init__(
        self,
        backend,
        identity,
        vaults,
        connect: Callable,
        *,
        clock=monotonic,
        timeout=300,
        idle=900,
        before_start=None,
    ):
        self.backend = backend
        self.identity = identity
        self.connect = connect
        self.before_start = before_start
        self.clock = clock
        self.timeout = timeout
        self.idle = idle
        self.leases = {v: Lease() for v in vaults}
        self._fence = Lock()
        self._revoked = set()
        self._placement = Lock()

    def revoke(self, subject):
        with self._fence:
            self._revoked.add(subject)
        self.identity.revoke(subject)

    def invalidate(self, vault):
        """Invalidate in-flight operations without waiting for the transport."""
        with self._fence:
            lease = self.leases[vault]
            lease.generation += 1
            lease.state = State.DRAINING

    def _stop(self, lease):
        with self._fence:
            lease.generation += 1
            lease.state = State.DRAINING
            lease.reader = None
        if lease.handle is not None:
            with self._placement:
                self.backend.stop(lease.handle)
            lease.handle = None
        with self._fence:
            lease.state = State.ABSENT

    def drain(self, vault):
        self.invalidate(vault)
        lease = self.leases[vault]
        with lease.lock:
            self._stop(lease)

    @contextmanager
    def maintain(self, interval=5):
        """Keep reclaiming unused readers while the driver is alive."""
        stop = Event()
        errors = []

        def sweep():
            while not stop.wait(interval):
                try:
                    self.expire()
                except Exception as exc:  # noqa: BLE001
                    errors.append(exc)
                    for vault in self.leases:
                        self.invalidate(vault)
                    return

        worker = Thread(target=sweep, name="reader-expiry")
        worker.start()
        try:
            yield
        finally:
            stop.set()
            worker.join()
            if errors:
                raise RuntimeError("idle reader cleanup failed") from errors[0]

    def expire(self):
        for lease in self.leases.values():
            if not lease.lock.acquire(blocking=False):
                continue
            try:
                if lease.state == State.DRAINING or (
                    lease.state == State.READY
                    and self.clock() - lease.last_use >= self.idle
                ):
                    self._stop(lease)
            finally:
                lease.lock.release()

    def request(self, subject, vault, operation, value):
        if vault not in self.leases or operation not in ("search", "read"):
            raise PermissionError("invalid request")
        deadline = self.clock() + self.timeout
        lease = self.leases[vault]

        def check_locked(generation):
            if subject in self._revoked or lease.generation != generation:
                raise PermissionError("invalidated request")
            if self.clock() >= deadline:
                raise TimeoutError("reader deadline")

        def authorize():
            with self._fence:
                check_locked(generation)
            self.identity.authorize(subject, vault, operation)
            with self._fence:
                check_locked(generation)

        if not lease.lock.acquire(timeout=self.timeout):
            raise TimeoutError("reader queue")
        try:
            with self._fence:
                generation = lease.generation
            authorize()
            # SSM health probes add a management round trip. Active readers
            # already prove liveness with each authenticated reply.
            if (
                lease.state == State.READY
                and self.clock() - lease.last_use >= 30
                and not self.backend.healthy(lease.handle)
            ):
                self._stop(lease)
                if operation == "read":
                    raise LookupError("stale note handle")
                with self._fence:
                    generation = lease.generation
                authorize()
            with self._fence:
                check_locked(generation)
                launching = lease.state == State.ABSENT
                if launching:
                    if operation == "read":
                        raise LookupError("stale note handle")
                    lease.state = State.STARTING
                    lease.generation += 1
                    generation = lease.generation
                elif lease.state != State.READY:
                    raise PermissionError("draining")
            if launching:
                try:
                    with self._placement:
                        authorize()
                        if self.before_start:
                            self.before_start(vault)
                            authorize()
                        lease.handle = self.backend.start(vault)
                    authorize()
                    lease.reader = self.connect(vault, generation, authorize)
                    with self._fence:
                        check_locked(generation)
                        lease.state = State.READY
                except BaseException:
                    self._stop(lease)
                    raise
            try:
                result = lease.reader.request(subject, operation, value, authorize)
            except PermissionError:
                raise
            except Exception:
                self.invalidate(vault)
                raise
            with self._fence:
                check_locked(generation)
                lease.last_use = self.clock()
                return result
        finally:
            lease.lock.release()
