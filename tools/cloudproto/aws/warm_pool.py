"""SPEC-0150 batch 1 spare VM and host capacity pool.

Provider-neutral host/slot/spare lifecycle manager supporting local Docker
subprocess guest creation via ``boot(host_id, slot)`` and ``destroy(guest)``
callbacks as well as optional pluggable host launch/terminate/reconcile
callbacks with persisted idempotent launch tokens.
"""

from __future__ import annotations

import json
import math
import os
import secrets
import tempfile
import threading
import time
from collections.abc import Callable, Iterable, Sequence
from concurrent.futures import Future, ThreadPoolExecutor
from contextlib import contextmanager
from dataclasses import asdict, dataclass, field
from enum import Enum
from pathlib import Path
from typing import Any, Protocol, Self

DEFAULT_FLOOR = 1
DEFAULT_MAX_HOSTS = 2
DEFAULT_SLOTS_PER_HOST = 4
DEFAULT_TARGET_SPARES = 2
DEFAULT_SCALE_OUT_THRESHOLD = 1
# Retire spares before the relay reaches its 15-minute idle timeout.
SPARE_LIFETIME_SECONDS = 12 * 60
DEFAULT_DRAIN_HEADROOM = 2
DEFAULT_SURPLUS_WINDOW_SECONDS = 900.0
DEFAULT_MAX_QUEUE = 16
DEFAULT_ACQUIRE_TIMEOUT_SECONDS = 30.0

DEFAULT_GUEST_MEM_MIB = 1024
DEFAULT_GUEST_OVERHEAD_MIB = 18  # 2 MiB control page + 16 MiB vsock DMB
DEFAULT_GUEST_VCPUS = 1
DEFAULT_HOST_MEMPOOL_MIB = 5888
DEFAULT_HOST_VCPUS = 4

_ACTIVE_PROVIDER_STATES = frozenset({"running", "ready"})
_PENDING_PROVIDER_STATES = frozenset({"pending", "launching"})
_TERMINATING_PROVIDER_STATES = frozenset(
    {"stopping", "stopped", "shutting-down", "terminating"}
)
_TERMINATED_PROVIDER_STATES = frozenset({"terminated"})


class PoolError(RuntimeError):
    """Base error for warm pool operations."""


class PoolClosedError(PoolError):
    """Raised when acquiring from or waiting on a closed pool."""


class PoolCapacityError(PoolError):
    """Raised when queue backpressure or terminal launch refusal blocks an open."""


class HostUnavailableError(PoolError):
    """Raised by boot callbacks or host operations when a host has failed."""


class HostLaunchRefusedError(PoolError):
    """Raised by launch_host for a terminal refusal (distinct from a lost response)."""


class HostState(str, Enum):
    LAUNCHING = "launching"
    READY = "ready"
    DRAINING = "draining"
    TERMINATING = "terminating"
    UNHEALTHY = "unhealthy"


class _SlotState(Enum):
    FREE = "free"
    BOOTING_SPARE = "booting_spare"
    READY_SPARE = "ready_spare"
    BOOTING_CLAIM = "booting_claim"
    CLAIMED = "claimed"
    DESTROYING = "destroying"
    DESTROY_FAILED = "destroy_failed"


@dataclass(frozen=True)
class GuestSpec:
    mem_mib: int = DEFAULT_GUEST_MEM_MIB
    overhead_mib: int = DEFAULT_GUEST_OVERHEAD_MIB
    vcpus: int = DEFAULT_GUEST_VCPUS

    def __post_init__(self) -> None:
        _require_int(self.mem_mib, "mem_mib", minimum=1)
        _require_int(self.overhead_mib, "overhead_mib", minimum=0)
        _require_int(self.vcpus, "vcpus", minimum=1)


@dataclass(frozen=True)
class HostCapacity:
    slots: int = DEFAULT_SLOTS_PER_HOST
    mempool_mib: int = DEFAULT_HOST_MEMPOOL_MIB
    vcpus: int = DEFAULT_HOST_VCPUS

    def __post_init__(self) -> None:
        _require_int(self.slots, "slots", minimum=1)
        _require_int(self.mempool_mib, "mempool_mib", minimum=1)
        _require_int(self.vcpus, "vcpus", minimum=1)

    def effective_slots(self, guest: GuestSpec) -> int:
        mem_needed = guest.mem_mib + guest.overhead_mib
        return min(
            self.slots,
            self.mempool_mib // mem_needed,
            self.vcpus // guest.vcpus,
        )


@dataclass(frozen=True)
class HostInfo:
    host_id: str
    state: str = "ready"
    client_token: str | None = None
    capacity: HostCapacity | None = None


@dataclass
class LaunchTokenRecord:
    client_token: str
    created_at: float
    status: str = "dispatched"  # dispatched | confirmed | failed | terminated
    host_id: str | None = None


class HostFactory(Protocol):
    def launch_host(self, client_token: str) -> str | HostInfo: ...

    def terminate_host(self, host_id: str) -> None: ...

    def list_hosts(self) -> Sequence[HostInfo | dict[str, Any]]: ...


class LocalHostFactory:
    """In-memory simulated host factory for local/Docker pool execution."""

    def __init__(
        self,
        *,
        capacity: HostCapacity | None = None,
        prefix: str = "host",
    ) -> None:
        self._capacity = capacity
        self._prefix = prefix
        self._lock = threading.Lock()
        self._seq = 0
        self._by_token: dict[str, str] = {}
        self._hosts: dict[str, HostInfo] = {}

    def launch_host(self, client_token: str) -> HostInfo:
        with self._lock:
            existing_id = self._by_token.get(client_token)
            if existing_id is not None and existing_id in self._hosts:
                return self._hosts[existing_id]
            self._seq += 1
            host_id = f"{self._prefix}-{self._seq}"
            info = HostInfo(
                host_id=host_id,
                state="ready",
                client_token=client_token,
                capacity=self._capacity,
            )
            self._by_token[client_token] = host_id
            self._hosts[host_id] = info
            return info

    def terminate_host(self, host_id: str) -> None:
        with self._lock:
            info = self._hosts.get(host_id)
            if info is not None:
                self._hosts[host_id] = HostInfo(
                    host_id=info.host_id,
                    state="terminated",
                    client_token=info.client_token,
                    capacity=info.capacity,
                )

    def list_hosts(self) -> list[HostInfo]:
        with self._lock:
            return list(self._hosts.values())


class LaunchTokenStore:
    """Atomic JSON persistence for host launch tokens and sequence numbers."""

    def __init__(self, path: str | Path | None = None) -> None:
        self.path = Path(path) if path is not None else None
        self._io_lock = threading.Lock()

    def load(self) -> tuple[int, dict[str, LaunchTokenRecord]]:
        if self.path is None:
            return 0, {}
        with self._io_lock:
            if not self.path.is_file():
                return 0, {}
            raw = json.loads(self.path.read_text(encoding="utf-8"))
            seq = int(raw.get("launch_seq", 0))
            records: dict[str, LaunchTokenRecord] = {}
            for token, item in raw.get("launches", {}).items():
                records[str(token)] = LaunchTokenRecord(
                    client_token=str(item["client_token"]),
                    created_at=float(item.get("created_at", 0.0)),
                    status=str(item.get("status", "dispatched")),
                    host_id=(
                        str(item["host_id"])
                        if item.get("host_id") is not None
                        else None
                    ),
                )
            return seq, records

    def save(self, launch_seq: int, records: dict[str, LaunchTokenRecord]) -> None:
        if self.path is None:
            return
        payload = json.dumps(
            {
                "launch_seq": launch_seq,
                "launches": {k: asdict(v) for k, v in sorted(records.items())},
            },
            indent=2,
            sort_keys=True,
        )
        with self._io_lock:
            self.path.parent.mkdir(parents=True, exist_ok=True)
            fd, tmp_name = tempfile.mkstemp(
                prefix=f".{self.path.name}.",
                suffix=".tmp",
                dir=str(self.path.parent),
            )
            try:
                with os.fdopen(fd, "w", encoding="utf-8") as fh:
                    fh.write(payload)
                    fh.flush()
                    os.fsync(fh.fileno())
                os.replace(tmp_name, self.path)
            except BaseException:
                try:
                    os.unlink(tmp_name)
                except OSError:
                    pass
                raise


@dataclass(frozen=True)
class PoolStats:
    ready_hosts: int
    launching_hosts: int
    draining_hosts: int
    terminating_hosts: int
    unhealthy_hosts: int
    unresolved_launches: int
    cap_hosts: int
    max_hosts: int
    floor: int

    eligible_total_slots: int
    eligible_free_slots: int
    ready_spares: int
    booting_spares: int
    usable_slots: int
    usable_for_normal: int

    active_claims: int
    active_claims_on_draining: int
    booting_claims: int
    destroying_slots: int
    destroy_failed_slots: int
    queued_opens: int
    queued_replacements: int

    at_host_cap: bool
    last_slot_reserved: bool
    surplus_since: float | None
    draining_host_ids: tuple[str, ...]
    ready_host_ids: tuple[str, ...]
    pending_relocations: tuple[str, ...]

    acquires_total: int
    spare_hits: int
    cold_boots: int
    replacements_total: int
    releases_total: int
    idle_expirations: int
    boot_failures: int
    destroy_failures: int
    host_launches_started: int
    host_launches_confirmed: int
    host_launches_reconciled: int
    host_launches_failed: int
    host_terminations: int
    drains_started: int
    drains_cancelled: int
    backpressure_rejections: int
    acquire_timeouts: int
    closed: bool

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class _Slot:
    index: int
    ready_at: float = 0.0
    state: _SlotState = _SlotState.FREE
    guest: Any = None
    claim: Claim | None = None
    vault: str | None = None
    replacing: bool = False


@dataclass
class _Host:
    host_id: str
    created_seq: int
    state: HostState
    capacity: HostCapacity
    effective_slots: int
    client_token: str | None = None
    slots: list[_Slot] = field(default_factory=list)
    terminating_in_flight: bool = False
    terminate_requested: bool = False

    def __post_init__(self) -> None:
        if not self.slots:
            self.slots = [_Slot(index=i) for i in range(self.effective_slots)]

    def count_state(self, state: _SlotState) -> int:
        return sum(1 for s in self.slots if s.state is state)

    def active_claim_count(self) -> int:
        return sum(
            1
            for s in self.slots
            if s.state in (_SlotState.CLAIMED, _SlotState.BOOTING_CLAIM)
        )

    def all_free(self) -> bool:
        return all(s.state is _SlotState.FREE for s in self.slots)


@dataclass
class _Waiter:
    vault: str
    replacing: bool
    exclude_hosts: frozenset[str]
    waiting_on_booting_spare: bool = False


class Claim:
    """Exclusive handle to one claimed guest VM on a specific host and slot."""

    def __init__(
        self,
        pool: Pool,
        *,
        claim_id: str,
        vault: str,
        host_id: str,
        slot: int,
        guest: Any,
        replacing: bool,
        acquired_at: float,
    ) -> None:
        self._pool = pool
        self.claim_id = claim_id
        self.vault = vault
        self.host_id = host_id
        self.slot = slot
        self.guest = guest
        self.replacing = replacing
        self.acquired_at = acquired_at
        self.last_used_at = acquired_at
        self.released = False
        self.expired = False
        self.host_lost = False

    @property
    def healthy(self) -> bool:
        return not self.released and not self.host_lost

    @contextmanager
    def activation(self):
        """Block loss or release only for the controller's local commit."""
        with self._pool._cond:
            if not self.healthy or self._pool._claims.get(self.claim_id) is not self:
                raise HostUnavailableError("replacement is no longer owned")
            yield

    def touch(self) -> None:
        """Record recent reader activity for idle expiration tracking."""
        self._pool._touch_claim(self)

    def release(self) -> None:
        """Idempotently release the claim and destroy its guest outside the global lock."""
        self._pool._release_claim(self)

    def __enter__(self) -> Self:
        return self

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self.release()


def _require_int(value: Any, name: str, *, minimum: int, maximum: int | None = None) -> int:
    if isinstance(value, bool) or not isinstance(value, int):
        raise ValueError(f"{name} must be an integer, got {value!r}")
    if value < minimum:
        raise ValueError(f"{name} must be >= {minimum}, got {value}")
    if maximum is not None and value > maximum:
        raise ValueError(f"{name} must be <= {maximum}, got {value}")
    return value


def _require_non_negative_float(value: Any, name: str) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError(f"{name} must be a number, got {value!r}")
    val = float(value)
    if val < 0 or not math.isfinite(val):
        raise ValueError(f"{name} must be >= 0, got {value!r}")
    return val


def _parse_host_info(
    raw: HostInfo | dict[str, Any],
    default_capacity: HostCapacity,
) -> HostInfo:
    if isinstance(raw, HostInfo):
        return HostInfo(
            host_id=raw.host_id,
            state=raw.state.lower(),
            client_token=raw.client_token,
            capacity=raw.capacity or default_capacity,
        )
    if isinstance(raw, dict):
        host_id = raw.get("host_id") or raw.get("InstanceId")
        if not isinstance(host_id, str) or not host_id:
            raise ValueError(f"host entry missing host_id: {raw!r}")
        raw_state = raw.get("state")
        if raw_state is None and isinstance(raw.get("State"), dict):
            raw_state = raw["State"].get("Name")
        state = str(raw_state or "ready").lower()
        token = raw.get("client_token") or raw.get("ClientToken")
        cap = raw.get("capacity")
        if isinstance(cap, dict):
            cap = HostCapacity(**cap)
        elif cap is None:
            cap = default_capacity
        return HostInfo(
            host_id=host_id,
            state=state,
            client_token=str(token) if token is not None else None,
            capacity=cap,
        )
    raise TypeError(f"unsupported host info entry: {raw!r}")


class Pool:
    """Bounded host and prebooted spare VM pool for SPEC-0150 batch 1."""

    def __init__(
        self,
        boot: Callable[[str, int], Any],
        destroy: Callable[[Any], None],
        *,
        floor: int = DEFAULT_FLOOR,
        max_hosts: int = DEFAULT_MAX_HOSTS,
        slots_per_host: int = DEFAULT_SLOTS_PER_HOST,
        target_spares: int = DEFAULT_TARGET_SPARES,
        scale_out_threshold: int = DEFAULT_SCALE_OUT_THRESHOLD,
        drain_headroom: int = DEFAULT_DRAIN_HEADROOM,
        surplus_window: float = DEFAULT_SURPLUS_WINDOW_SECONDS,
        idle_timeout: float | None = None,
        max_queue: int = DEFAULT_MAX_QUEUE,
        acquire_timeout: float = DEFAULT_ACQUIRE_TIMEOUT_SECONDS,
        launch_host: Callable[[str], str | HostInfo] | None = None,
        terminate_host: Callable[[str], None] | None = None,
        list_hosts: Callable[[], Sequence[HostInfo | dict[str, Any]]] | None = None,
        host_factory: HostFactory | None = None,
        host_capacity: HostCapacity | None = None,
        guest_spec: GuestSpec | None = None,
        state_path: str | Path | None = None,
        clock: Callable[[], float] = time.monotonic,
        background: bool = True,
        on_expire: Callable[[Claim], None] | None = None,
    ) -> None:
        if not callable(boot):
            raise TypeError("boot must be callable")
        if not callable(destroy):
            raise TypeError("destroy must be callable")
        if on_expire is not None and not callable(on_expire):
            raise TypeError("on_expire must be callable or None")
        if not callable(clock):
            raise TypeError("clock must be callable")

        _require_int(max_hosts, "max_hosts", minimum=1)
        _require_int(floor, "floor", minimum=0, maximum=max_hosts)
        _require_int(slots_per_host, "slots_per_host", minimum=1)
        _require_int(target_spares, "target_spares", minimum=0)
        _require_int(scale_out_threshold, "scale_out_threshold", minimum=0)
        _require_int(drain_headroom, "drain_headroom", minimum=0)
        _require_non_negative_float(surplus_window, "surplus_window")
        if idle_timeout is not None:
            val = _require_non_negative_float(idle_timeout, "idle_timeout")
            if val <= 0:
                raise ValueError("idle_timeout must be > 0 when specified")
        _require_int(max_queue, "max_queue", minimum=0)
        _require_non_negative_float(acquire_timeout, "acquire_timeout")

        if host_factory is not None and any(
            cb is not None for cb in (launch_host, terminate_host, list_hosts)
        ):
            raise ValueError(
                "pass either host_factory or individual launch_host/terminate_host/list_hosts callbacks, not both"
            )

        self._boot = boot
        self._destroy = destroy
        self._on_expire = on_expire
        self._clock = clock
        self._background = bool(background)

        self.floor = floor
        self.max_hosts = max_hosts
        self.slots_per_host = slots_per_host
        self.target_spares = target_spares
        self.scale_out_threshold = scale_out_threshold
        self.drain_headroom = drain_headroom
        self.surplus_window = float(surplus_window)
        self.idle_timeout = float(idle_timeout) if idle_timeout is not None else None
        self.max_queue = max_queue
        self.acquire_timeout = float(acquire_timeout)

        self._guest_spec = guest_spec or GuestSpec()
        if host_capacity is not None:
            self._default_host_capacity = host_capacity
        else:
            mem_needed = self._guest_spec.mem_mib + self._guest_spec.overhead_mib
            self._default_host_capacity = HostCapacity(
                slots=slots_per_host,
                mempool_mib=max(DEFAULT_HOST_MEMPOOL_MIB, slots_per_host * mem_needed),
                vcpus=max(DEFAULT_HOST_VCPUS, slots_per_host * self._guest_spec.vcpus),
            )
        if self._default_host_capacity.effective_slots(self._guest_spec) < 1:
            raise ValueError("default host capacity cannot fit even one guest")

        if host_factory is not None:
            self._launch_host = host_factory.launch_host
            self._terminate_host = host_factory.terminate_host
            self._list_hosts: Callable[[], Sequence[HostInfo | dict[str, Any]]] | None = (
                host_factory.list_hosts
            )
            self._using_local_factory = False
        elif launch_host is not None or terminate_host is not None or list_hosts is not None:
            if launch_host is None:
                local = LocalHostFactory(capacity=self._default_host_capacity)
                self._launch_host = local.launch_host
            else:
                self._launch_host = launch_host
            self._terminate_host = terminate_host or (lambda _host_id: None)
            self._list_hosts = list_hosts
            self._using_local_factory = False
        else:
            local = LocalHostFactory(capacity=self._default_host_capacity)
            self._launch_host = local.launch_host
            self._terminate_host = local.terminate_host
            self._list_hosts = None
            self._using_local_factory = True

        self._store = LaunchTokenStore(state_path)
        loaded_seq, loaded_launches = self._store.load()

        self._lock = threading.Lock()
        self._cond = threading.Condition(self._lock)
        self._closed = False

        self._host_seq = 0
        self._hosts: dict[str, _Host] = {}
        self._launch_seq = loaded_seq
        self._launches: dict[str, LaunchTokenRecord] = loaded_launches
        self._in_flight_launches: set[str] = set()
        self._launching_placeholders: dict[str, int] = {}  # token -> created_seq
        self._claims: dict[str, Claim] = {}
        self._waiters: list[_Waiter] = []
        self._surplus_since: float | None = None
        self._last_launch_refusal: Exception | None = None
        self.last_error: Exception | None = None

        # Counters
        self._acquires_total = 0
        self._spare_hits = 0
        self._cold_boots = 0
        self._replacements_total = 0
        self._releases_total = 0
        self._idle_expirations = 0
        self._boot_failures = 0
        self._destroy_failures = 0
        self._host_launches_started = 0
        self._host_launches_confirmed = 0
        self._host_launches_reconciled = 0
        self._host_launches_failed = 0
        self._host_terminations = 0
        self._drains_started = 0
        self._drains_cancelled = 0
        self._backpressure_rejections = 0
        self._acquire_timeouts = 0

        max_workers = max(4, max_hosts * max(1, slots_per_host) + 2)
        self._executor: ThreadPoolExecutor | None = (
            ThreadPoolExecutor(max_workers=max_workers, thread_name_prefix="warm-pool")
            if self._background
            else None
        )
        self._bg_futures: set[Future[Any]] = set()

    def __enter__(self) -> Self:
        return self

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self.close()

    # ------------------------------------------------------------------
    # Public API
    # ------------------------------------------------------------------

    def acquire(
        self,
        vault: str,
        *,
        replacing: bool = False,
        timeout: float | None = None,
        exclude_hosts: Iterable[str] | None = None,
    ) -> Claim:
        """Claim a prebooted or freshly booted guest for ``vault``.

        Never holds the global lock across guest boot/destroy or host I/O.
        """
        if not isinstance(vault, str) or not vault.strip():
            raise ValueError("vault must be a non-empty string")
        effective_timeout = (
            self.acquire_timeout
            if timeout is None
            else _require_non_negative_float(timeout, "timeout")
        )
        excluded = frozenset(exclude_hosts) if exclude_hosts is not None else frozenset()

        started_fake = self._clock()
        fake_deadline = started_fake + effective_timeout
        started_wall = time.monotonic()
        wall_deadline = started_wall + effective_timeout

        waiter = _Waiter(vault=vault, replacing=replacing, exclude_hosts=excluded)
        registered_waiter = False

        try:
            while True:
                self._discard_stale_spares()
                action: str
                target_host_id: str | None = None
                target_slot_idx: int | None = None
                launch_token: str | None = None
                launch_snapshot: tuple[int, dict[str, LaunchTokenRecord]] | None = None
                claim_result: Claim | None = None
                bg_tasks: list[tuple[str, Any]] = []

                with self._cond:
                    if self._closed:
                        raise PoolClosedError("warm pool is closed")

                    now = self._clock()
                    # Renewed demand can immediately cancel an active drain.
                    self._maybe_cancel_drain_for_demand_locked(
                        now,
                        incoming_vault=vault,
                        incoming_replacing=replacing,
                        incoming_exclude=excluded,
                    )

                    if not registered_waiter:
                        # Fast path before checking queue limit: try immediate admission.
                        admitted = self._try_admit_locked(
                            vault=vault,
                            replacing=replacing,
                            exclude_hosts=excluded,
                            now=now,
                        )
                    else:
                        # Remove self temporarily while checking admission so we don't
                        # double-count our own queued entry.
                        self._waiters.remove(waiter)
                        registered_waiter = False
                        waiter.waiting_on_booting_spare = False
                        admitted = self._try_admit_locked(
                            vault=vault,
                            replacing=replacing,
                            exclude_hosts=excluded,
                            now=now,
                        )

                    action, payload = admitted

                    if action == "claimed":
                        claim_result = payload
                        self._refresh_surplus_locked(now)
                        if self._background:
                            bg_tasks = self._plan_background_work_locked(now)
                    elif action == "boot_claim":
                        target_host_id, target_slot_idx = payload
                        self._refresh_surplus_locked(now)
                        if self._background:
                            bg_tasks = self._plan_background_work_locked(now)
                    elif action == "wait":
                        # Check queue backpressure before enqueuing.
                        if not replacing:
                            normal_queued = sum(
                                1 for w in self._waiters if not w.replacing
                            )
                            if normal_queued >= self.max_queue:
                                self._backpressure_rejections += 1
                                raise PoolCapacityError(
                                    f"open queue full ({self.max_queue})"
                                )
                        else:
                            repl_limit = max(
                                self.max_queue, self.max_hosts * self.slots_per_host
                            )
                            repl_queued = sum(1 for w in self._waiters if w.replacing)
                            if repl_queued >= repl_limit:
                                self._backpressure_rejections += 1
                                raise PoolCapacityError(
                                    f"replacement queue full ({repl_limit})"
                                )

                        waiter.waiting_on_booting_spare = bool(payload)
                        self._waiters.append(waiter)
                        registered_waiter = True
                        self._refresh_surplus_locked(now)

                        # Trigger host launch if capacity is needed and allowed.
                        if self._needs_host_launch_locked():
                            if self._background:
                                bg_tasks = self._plan_background_work_locked(now)
                            else:
                                prep = self._prepare_launch_locked(now)
                                if prep is not None:
                                    launch_token, launch_snapshot = prep
                                    action = "sync_launch"

                        if action == "wait":
                            # If a terminal launch refusal left zero usable/incoming hosts,
                            # fail fast instead of spinning until timeout.
                            if (
                                self._last_launch_refusal is not None
                                and not self._ready_hosts_locked()
                                and not self._in_flight_launches
                                and not self._launching_hosts_locked()
                            ):
                                exc = self._last_launch_refusal
                                self._last_launch_refusal = None
                                raise PoolCapacityError(
                                    f"host launch refused: {exc}"
                                ) from exc

                            rem_fake = fake_deadline - self._clock()
                            rem_wall = wall_deadline - time.monotonic()
                            if rem_fake <= 0 or rem_wall <= 0:
                                self._acquire_timeouts += 1
                                raise TimeoutError(
                                    f"timed out acquiring guest for vault {vault!r}"
                                )
                            # Dispatch any background tasks outside lock before waiting.
                            if bg_tasks:
                                action = "dispatch_then_wait"
                            else:
                                wait_slice = min(rem_wall, rem_fake)
                                if self._clock is not time.monotonic:
                                    wait_slice = min(wait_slice, 0.02)
                                self._cond.wait(timeout=max(0.0, wait_slice))
                                continue

                # Outside global lock!
                if bg_tasks:
                    self._submit_bg_tasks(bg_tasks)

                if action == "claimed":
                    assert claim_result is not None
                    return claim_result

                if action == "dispatch_then_wait":
                    # A dispatched task may have finished before submit returned.
                    # Re-evaluate the predicate before releasing the lock to wait.
                    continue

                if action == "sync_launch":
                    assert launch_token is not None and launch_snapshot is not None
                    try:
                        self._execute_host_launch(launch_token, launch_snapshot)
                    except HostLaunchRefusedError as exc:
                        raise PoolCapacityError(f"host launch refused: {exc}") from exc
                    except (OSError, RuntimeError) as exc:
                        # Retain the launch token for reconciliation after a lost reply.
                        self.last_error = exc
                    continue

                if action == "boot_claim":
                    assert target_host_id is not None and target_slot_idx is not None
                    retry_claim = self._execute_boot_claim(
                        vault=vault,
                        replacing=replacing,
                        host_id=target_host_id,
                        slot_idx=target_slot_idx,
                    )
                    if retry_claim is not None:
                        return retry_claim
                    # Host became unavailable during boot; loop to retry on another host
                    # if time remains.
                    continue
        finally:
            if registered_waiter:
                with self._cond:
                    if waiter in self._waiters:
                        self._waiters.remove(waiter)
                        self._refresh_surplus_locked(self._clock())
                        self._cond.notify_all()

    def _discard_stale_spares(self) -> None:
        with self._cond:
            spares = [
                (h.host_id, s.index, s.guest, s.ready_at)
                for h in self._ready_hosts_locked()
                for s in h.slots
                if s.state is _SlotState.READY_SPARE
            ]
        for host_id, index, guest, ready_at in spares:
            probe = getattr(guest, "is_alive", None)
            if self._clock() - ready_at < SPARE_LIFETIME_SECONDS and (probe is None or probe()):
                continue
            with self._cond:
                host = self._hosts.get(host_id)
                if host is None or index >= len(host.slots):
                    continue
                slot = host.slots[index]
                if slot.state is not _SlotState.READY_SPARE or slot.guest is not guest:
                    continue
                slot.state = _SlotState.DESTROYING
                slot.guest = None
            self._destroy_slot_guest(host_id, index, guest, ignore_host_error=True)

    def maintain(self) -> list[str]:
        """Reconcile hosts, retry cleanups, expire idle claims, handle drains, and top up spares.

        Returns the list of vault names on draining/unhealthy hosts that need
        relocation by the parent controller (which calls ``acquire(vault, replacing=True)``
        and then releases the old claim after atomic handoff).
        """
        with self._lock:
            if self._closed:
                return []

        # 1. Reconcile provider hosts if list_hosts is configured.
        reconcile_ok = True
        if self._list_hosts is not None:
            reconcile_ok = self._reconcile_hosts()

        # 2. Retry any slots that previously failed destroy.
        self._retry_failed_destroys()
        self._discard_stale_spares()

        # 3. Expire idle claims if idle_timeout is configured.
        if self.idle_timeout is not None:
            self._expire_idle_claims()

        # 4. Retry any host terminations that failed on a previous tick.
        self._retry_terminations()

        # 5. Evaluate drain cancellation, sustained surplus, spare cleanup on draining hosts,
        #    and terminate completely empty draining/unhealthy hosts.
        self._reconcile_drains()

        # 6. Ensure host floor & scale-out (only when provider reconciliation succeeded).
        if reconcile_ok:
            self._ensure_hosts_sync()

        # 7. Top up unbound spares on eligible READY hosts.
        self._top_up_spares_sync()

        # 8. Compute vaults needing relocation (only when room exists for replacement + headroom).
        with self._lock:
            if self._closed:
                return []
            self._refresh_surplus_locked(self._clock())
            return self._compute_relocations_locked()

    def mark_host_unhealthy(self, host_id: str) -> None:
        """Mark a host unhealthy, evict its spares, and fail over capacity."""
        spares_to_destroy: list[tuple[str, int, Any]] = []
        bg_tasks: list[tuple[str, Any]] = []
        with self._cond:
            host = self._hosts.get(host_id)
            if host is None or host.state is HostState.TERMINATING:
                return
            host.state = HostState.UNHEALTHY
            for slot in host.slots:
                if slot.state is _SlotState.READY_SPARE:
                    guest = slot.guest
                    slot.guest = None
                    slot.state = _SlotState.DESTROYING
                    spares_to_destroy.append((host_id, slot.index, guest))
                elif slot.state is _SlotState.CLAIMED and slot.claim is not None:
                    slot.claim.host_lost = True
            now = self._clock()
            self._maybe_cancel_drain_for_demand_locked(now)
            self._refresh_surplus_locked(now)
            if self._background and not self._closed:
                bg_tasks = self._plan_background_work_locked(now)
            self._cond.notify_all()

        for hid, sidx, guest in spares_to_destroy:
            self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)

        if bg_tasks:
            self._submit_bg_tasks(bg_tasks)

    def launch_records(self) -> dict[str, LaunchTokenRecord]:
        """Return a shallow copy of tracked host launch token records."""
        with self._lock:
            return {
                k: LaunchTokenRecord(
                    client_token=v.client_token,
                    created_at=v.created_at,
                    status=v.status,
                    host_id=v.host_id,
                )
                for k, v in self._launches.items()
            }

    def stats(self) -> PoolStats:
        """Return an atomic snapshot of pool state, capacity, and counters."""
        with self._lock:
            ready = [h for h in self._hosts.values() if h.state is HostState.READY]
            launching = [
                h for h in self._hosts.values() if h.state is HostState.LAUNCHING
            ]
            draining = [
                h for h in self._hosts.values() if h.state is HostState.DRAINING
            ]
            terminating = [
                h for h in self._hosts.values() if h.state is HostState.TERMINATING
            ]
            unhealthy = [
                h for h in self._hosts.values() if h.state is HostState.UNHEALTHY
            ]

            unresolved_tokens = self._unresolved_launch_tokens_locked()
            in_flight_unconfirmed = [
                t
                for t in self._in_flight_launches
                if t in self._launches and self._launches[t].host_id is None
            ]
            launching_total = len(launching) + len(in_flight_unconfirmed)
            unresolved_only = [
                t for t in unresolved_tokens if t not in self._in_flight_launches
            ]
            cap_hosts = self._cap_host_count_locked()

            eligible_total = sum(h.effective_slots for h in ready)
            eligible_free = sum(h.count_state(_SlotState.FREE) for h in ready)
            ready_spares = sum(h.count_state(_SlotState.READY_SPARE) for h in ready)
            booting_spares = sum(
                h.count_state(_SlotState.BOOTING_SPARE) for h in ready
            )
            uncommitted = eligible_free + ready_spares + booting_spares

            queued_opens = sum(1 for w in self._waiters if not w.replacing)
            queued_replacements = sum(1 for w in self._waiters if w.replacing)
            unplaced_reservations = queued_opens + queued_replacements
            usable = max(0, uncommitted - unplaced_reservations)

            at_cap = self._at_host_cap_locked()
            last_reserved = at_cap and uncommitted <= 1
            if at_cap:
                usable_for_normal = max(0, uncommitted - queued_replacements - 1)
            else:
                usable_for_normal = max(0, uncommitted - queued_replacements)

            active_claims = len(self._claims)
            active_on_draining = sum(
                h.count_state(_SlotState.CLAIMED) for h in draining
            )
            booting_claims = sum(
                h.count_state(_SlotState.BOOTING_CLAIM) for h in self._hosts.values()
            )
            destroying = sum(
                h.count_state(_SlotState.DESTROYING) for h in self._hosts.values()
            )
            destroy_failed = sum(
                h.count_state(_SlotState.DESTROY_FAILED) for h in self._hosts.values()
            )

            relocations = tuple(self._compute_relocations_locked())

            return PoolStats(
                ready_hosts=len(ready),
                launching_hosts=launching_total,
                draining_hosts=len(draining),
                terminating_hosts=len(terminating),
                unhealthy_hosts=len(unhealthy),
                unresolved_launches=len(unresolved_only),
                cap_hosts=cap_hosts,
                max_hosts=self.max_hosts,
                floor=self.floor,
                eligible_total_slots=eligible_total,
                eligible_free_slots=eligible_free,
                ready_spares=ready_spares,
                booting_spares=booting_spares,
                usable_slots=usable,
                usable_for_normal=usable_for_normal,
                active_claims=active_claims,
                active_claims_on_draining=active_on_draining,
                booting_claims=booting_claims,
                destroying_slots=destroying,
                destroy_failed_slots=destroy_failed,
                queued_opens=queued_opens,
                queued_replacements=queued_replacements,
                at_host_cap=at_cap,
                last_slot_reserved=last_reserved,
                surplus_since=self._surplus_since,
                draining_host_ids=tuple(sorted(h.host_id for h in draining)),
                ready_host_ids=tuple(sorted(h.host_id for h in ready)),
                pending_relocations=relocations,
                acquires_total=self._acquires_total,
                spare_hits=self._spare_hits,
                cold_boots=self._cold_boots,
                replacements_total=self._replacements_total,
                releases_total=self._releases_total,
                idle_expirations=self._idle_expirations,
                boot_failures=self._boot_failures,
                destroy_failures=self._destroy_failures,
                host_launches_started=self._host_launches_started,
                host_launches_confirmed=self._host_launches_confirmed,
                host_launches_reconciled=self._host_launches_reconciled,
                host_launches_failed=self._host_launches_failed,
                host_terminations=self._host_terminations,
                drains_started=self._drains_started,
                drains_cancelled=self._drains_cancelled,
                backpressure_rejections=self._backpressure_rejections,
                acquire_timeouts=self._acquire_timeouts,
                closed=self._closed,
            )

    def close(
        self,
        *,
        destroy_active: bool = True,
        terminate_hosts: bool = False,
    ) -> None:
        """Stop background work and destroy pool-owned guests outside the global lock."""
        with self._cond:
            already_closed = self._closed
            self._closed = True
            self._cond.notify_all()
            executor = self._executor
            self._executor = None

        if executor is not None:
            executor.shutdown(wait=True)

        # Detach all spares, failed-destroy retries, and optionally active claims.
        to_destroy: list[tuple[str, int, Any, Claim | None]] = []
        with self._cond:
            for host in self._hosts.values():
                for slot in host.slots:
                    if slot.state in (_SlotState.READY_SPARE, _SlotState.DESTROY_FAILED):
                        guest = slot.guest
                        slot.guest = None
                        slot.state = _SlotState.DESTROYING
                        to_destroy.append((host.host_id, slot.index, guest, None))
                    elif destroy_active and slot.state is _SlotState.CLAIMED:
                        claim = slot.claim
                        guest = slot.guest
                        slot.claim = None
                        slot.guest = None
                        slot.vault = None
                        slot.replacing = False
                        slot.state = _SlotState.DESTROYING
                        if claim is not None:
                            claim.released = True
                            self._claims.pop(claim.claim_id, None)
                        to_destroy.append((host.host_id, slot.index, guest, claim))
            # Also clean any orphaned claims whose host was already removed.
            if destroy_active and self._claims:
                for claim in list(self._claims.values()):
                    claim.released = True
                    self._claims.pop(claim.claim_id, None)
                    to_destroy.append((claim.host_id, claim.slot, claim.guest, claim))
            self._cond.notify_all()

        errors: list[Exception] = []
        for hid, sidx, guest, _claim in to_destroy:
            err = self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)
            if err is not None:
                errors.append(err)

        if terminate_hosts:
            host_ids_to_term: list[str] = []
            with self._lock:
                for host in self._hosts.values():
                    if host.all_free() and not host.terminating_in_flight:
                        host.state = HostState.TERMINATING
                        host.terminating_in_flight = True
                        host_ids_to_term.append(host.host_id)
            for hid in host_ids_to_term:
                err = self._execute_terminate_host(hid)
                if err is not None:
                    errors.append(err)

        if not already_closed and errors:
            self.last_error = errors[0]

    # ------------------------------------------------------------------
    # Claim callbacks
    # ------------------------------------------------------------------

    def _touch_claim(self, claim: Claim) -> None:
        with self._lock:
            if not claim.released:
                claim.last_used_at = self._clock()

    def _release_claim(self, claim: Claim) -> None:
        guest_to_destroy: Any = None
        should_destroy = False
        host_id = claim.host_id
        slot_idx = claim.slot

        with self._cond:
            if claim.released:
                return
            claim.released = True
            self._claims.pop(claim.claim_id, None)
            self._releases_total += 1
            host = self._hosts.get(host_id)
            if host is not None and 0 <= slot_idx < len(host.slots):
                slot = host.slots[slot_idx]
                if slot.claim is claim:
                    guest_to_destroy = slot.guest
                    slot.claim = None
                    slot.guest = None
                    slot.vault = None
                    slot.replacing = False
                    slot.state = _SlotState.DESTROYING
                    should_destroy = True
            else:
                # Host already disappeared; still best-effort destroy the guest object.
                guest_to_destroy = claim.guest
                should_destroy = True
            self._refresh_surplus_locked(self._clock())
            self._cond.notify_all()

        if not should_destroy:
            return

        err = self._destroy_slot_guest(
            host_id, slot_idx, guest_to_destroy, ignore_host_error=False
        )

        bg_tasks: list[tuple[str, Any]] = []
        with self._cond:
            now = self._clock()
            self._refresh_surplus_locked(now)
            if self._background and not self._closed:
                bg_tasks = self._plan_background_work_locked(now)
            self._cond.notify_all()

        if bg_tasks:
            self._submit_bg_tasks(bg_tasks)

        if err is not None:
            raise err

    # ------------------------------------------------------------------
    # Internal capacity & policy helpers (called under self._lock)
    # ------------------------------------------------------------------

    def _ready_hosts_locked(self) -> list[_Host]:
        return [h for h in self._hosts.values() if h.state is HostState.READY]

    def _launching_hosts_locked(self) -> list[_Host]:
        return [h for h in self._hosts.values() if h.state is HostState.LAUNCHING]

    def _draining_hosts_locked(self) -> list[_Host]:
        return [h for h in self._hosts.values() if h.state is HostState.DRAINING]

    def _unresolved_launch_tokens_locked(self) -> list[str]:
        return [
            rec.client_token
            for rec in self._launches.values()
            if rec.status == "dispatched" and rec.host_id is None
        ]

    def _cap_host_count_locked(self) -> int:
        # Every tracked host (READY, LAUNCHING, DRAINING, TERMINATING, UNHEALTHY)
        # plus any unresolved dispatched launch token without a host_id counts
        # against the max_hosts cap.
        unresolved = self._unresolved_launch_tokens_locked()
        return len(self._hosts) + len(unresolved)

    def _active_launching_count_locked(self) -> int:
        in_flight_without_host = sum(
            1
            for t in self._in_flight_launches
            if t in self._launches and self._launches[t].host_id is None
        )
        return len(self._launching_hosts_locked()) + in_flight_without_host

    def _at_host_cap_locked(self) -> bool:
        return (
            self._cap_host_count_locked() >= self.max_hosts
            and self._active_launching_count_locked() == 0
        )

    def _uncommitted_eligible_slots_locked(
        self, exclude_hosts: frozenset[str] = frozenset()
    ) -> int:
        total = 0
        for h in self._hosts.values():
            if h.state is not HostState.READY or h.host_id in exclude_hosts:
                continue
            total += (
                h.count_state(_SlotState.FREE)
                + h.count_state(_SlotState.READY_SPARE)
                + h.count_state(_SlotState.BOOTING_SPARE)
            )
        return total

    def _steady_state_demand_locked(
        self,
        *,
        incoming_vault: str | None = None,
        incoming_replacing: bool = False,
    ) -> int:
        """Count distinct steady-state vault slots required, without double-counting
        in-flight ``replacing=True`` handoffs for already-active vaults.
        """
        non_replacing_by_vault: dict[str, int] = {}
        vaults_seen: set[str] = set()

        for claim in self._claims.values():
            vaults_seen.add(claim.vault)
            if not claim.replacing:
                non_replacing_by_vault[claim.vault] = (
                    non_replacing_by_vault.get(claim.vault, 0) + 1
                )

        for host in self._hosts.values():
            for slot in host.slots:
                if slot.state is _SlotState.BOOTING_CLAIM and slot.vault is not None:
                    vaults_seen.add(slot.vault)
                    if not slot.replacing:
                        non_replacing_by_vault[slot.vault] = (
                            non_replacing_by_vault.get(slot.vault, 0) + 1
                        )

        for w in self._waiters:
            vaults_seen.add(w.vault)
            if not w.replacing:
                non_replacing_by_vault[w.vault] = (
                    non_replacing_by_vault.get(w.vault, 0) + 1
                )

        if incoming_vault is not None:
            vaults_seen.add(incoming_vault)
            if not incoming_replacing:
                non_replacing_by_vault[incoming_vault] = (
                    non_replacing_by_vault.get(incoming_vault, 0) + 1
                )

        return sum(max(1, non_replacing_by_vault.get(v, 0)) for v in vaults_seen)

    def _is_idle_locked(self) -> bool:
        if self._claims or self._waiters:
            return False
        for host in self._hosts.values():
            if host.count_state(_SlotState.BOOTING_CLAIM) > 0:
                return False
        return True

    def _is_in_surplus_locked(self) -> bool:
        if self._closed:
            return False
        if self._active_launching_count_locked() > 0:
            return False
        if self._waiters:
            return False
        # Do not start a second surplus countdown while a host is already draining/terminating.
        if self._draining_hosts_locked() or any(
            h.state is HostState.TERMINATING for h in self._hosts.values()
        ):
            return False

        ready = self._ready_hosts_locked()
        if len(ready) <= self.floor:
            return False

        candidate = self._select_drain_candidate_locked(ready)
        if candidate is None:
            return False

        remaining = [h for h in ready if h.host_id != candidate.host_id]
        steady_demand = self._steady_state_demand_locked()

        if not remaining:
            # Draining down to 0 hosts (only possible when floor == 0).
            return steady_demand == 0

        remaining_capacity = sum(h.effective_slots for h in remaining)
        return remaining_capacity - steady_demand >= self.drain_headroom

    def _select_drain_candidate_locked(self, ready: list[_Host]) -> _Host | None:
        if not ready:
            return None
        # Drain the least-full host first; prefer draining newer hosts on ties
        # so older hosts stay packed and warm.
        return min(
            ready,
            key=lambda h: (
                h.active_claim_count(),
                h.effective_slots - h.count_state(_SlotState.FREE),
                -h.created_seq,
            ),
        )

    def _refresh_surplus_locked(self, now: float) -> None:
        if self._is_in_surplus_locked():
            if self._surplus_since is None:
                self._surplus_since = now
        else:
            self._surplus_since = None

    def _maybe_cancel_drain_for_demand_locked(
        self,
        now: float,
        *,
        incoming_vault: str | None = None,
        incoming_replacing: bool = False,
        incoming_exclude: frozenset[str] = frozenset(),
    ) -> bool:
        draining = self._draining_hosts_locked()
        if not draining:
            return False

        cancelled_any = False
        # Prefer un-draining the host with the most active claims / oldest sequence first.
        draining_sorted = sorted(
            draining,
            key=lambda h: (-h.active_claim_count(), h.created_seq),
        )

        for host in draining_sorted:
            ready = self._ready_hosts_locked()
            steady_demand = self._steady_state_demand_locked(
                incoming_vault=incoming_vault,
                incoming_replacing=incoming_replacing,
            )
            need_cancel = False
            if len(ready) < self.floor or (not ready and steady_demand > 0):
                need_cancel = True
            elif ready:
                ready_cap = sum(h.effective_slots for h in ready)
                if ready_cap - steady_demand < self.drain_headroom or (
                    incoming_vault is not None
                    and host.host_id not in incoming_exclude
                    and self._uncommitted_eligible_slots_locked(incoming_exclude) == 0
                ):
                    need_cancel = True

            if need_cancel:
                host.state = HostState.READY
                self._drains_cancelled += 1
                self._surplus_since = None
                cancelled_any = True

        if cancelled_any:
            self._cond.notify_all()
        return cancelled_any

    def _needs_host_launch_locked(self) -> bool:
        if self._closed:
            return False
        ready = self._ready_hosts_locked()
        active_launching = self._active_launching_count_locked()
        draining = self._draining_hosts_locked()

        # Check floor first (ignoring draining/terminating hosts).
        need_for_floor = len(ready) + active_launching < self.floor

        # Check scale-out demand.
        idle = self._is_idle_locked()
        need_for_demand = False
        if not (self.floor == 0 and idle):
            uncommitted = self._uncommitted_eligible_slots_locked()
            unplaced = len(self._waiters)
            usable = uncommitted - unplaced
            need_for_demand = active_launching == 0 and (
                (not ready and not idle)
                or (not draining and usable <= self.scale_out_threshold)
                or any(
                    self._uncommitted_eligible_slots_locked(w.exclude_hosts) == 0
                    for w in self._waiters
                )
            )

        if not (need_for_floor or need_for_demand):
            return False

        # Can we either retry an unresolved launch token OR mint a new launch within cap?
        unresolved_idle = [
            t
            for t in self._unresolved_launch_tokens_locked()
            if t not in self._in_flight_launches
        ]
        if unresolved_idle:
            return True
        return self._cap_host_count_locked() < self.max_hosts

    def _pick_fullest_ready_host_locked(
        self,
        *,
        slot_state: _SlotState,
        exclude_hosts: frozenset[str] = frozenset(),
    ) -> tuple[_Host, _Slot] | None:
        candidates: list[tuple[tuple[float, int, int, int], _Host, _Slot]] = []
        for host in self._hosts.values():
            if host.state is not HostState.READY or host.host_id in exclude_hosts:
                continue
            chosen_slot: _Slot | None = None
            for slot in host.slots:
                if slot.state is slot_state:
                    chosen_slot = slot
                    break
            if chosen_slot is None:
                continue
            active = host.active_claim_count()
            ratio = active / max(1, host.effective_slots)
            non_free = host.effective_slots - host.count_state(_SlotState.FREE)
            # Highest fullness first; deterministic oldest host tie-breaker.
            key = (-ratio, -active, -non_free, host.created_seq)
            candidates.append((key, host, chosen_slot))

        if not candidates:
            return None
        candidates.sort(key=lambda item: item[0])
        _, best_host, best_slot = candidates[0]
        return best_host, best_slot

    def _try_admit_locked(
        self,
        *,
        vault: str,
        replacing: bool,
        exclude_hosts: frozenset[str],
        now: float,
    ) -> tuple[str, Any]:
        """Attempt immediate slot admission under ``self._lock``.

        Returns one of:
        - ``("claimed", Claim)`` when an unbound ready spare was claimed
        - ``("boot_claim", (host_id, slot_idx))`` when a free slot was reserved for cold boot
        - ``("wait", waiting_on_booting_spare: bool)`` when the caller must wait
        """
        total_uncommitted = self._uncommitted_eligible_slots_locked()
        eligible_uncommitted = self._uncommitted_eligible_slots_locked(exclude_hosts)
        queued_replacements = sum(1 for w in self._waiters if w.replacing)
        attached_normal_waiters = sum(
            1 for w in self._waiters if w.waiting_on_booting_spare and not w.replacing
        )
        at_cap = self._at_host_cap_locked()

        if not replacing:
            # Replacements have strict priority over normal opens, and normal opens
            # already attached to an in-flight booting spare reserve that slot.
            effective_for_normal = (
                total_uncommitted - queued_replacements - attached_normal_waiters
            )
            if at_cap:
                if effective_for_normal < 2:
                    return ("wait", False)
            else:
                if effective_for_normal < 1:
                    return ("wait", False)
            if eligible_uncommitted < 1:
                return ("wait", False)
        else:
            if eligible_uncommitted < 1:
                return ("wait", False)

        # 1. Prefer an existing prebooted READY_SPARE on the fullest suitable READY host.
        spare_pick = self._pick_fullest_ready_host_locked(
            slot_state=_SlotState.READY_SPARE,
            exclude_hosts=exclude_hosts,
        )
        if spare_pick is not None:
            host, slot = spare_pick
            guest = slot.guest
            claim = self._install_claim_locked(
                host=host,
                slot=slot,
                vault=vault,
                guest=guest,
                replacing=replacing,
                now=now,
                spare_hit=True,
            )
            return ("claimed", claim)

        # 2. If unbound spares are already booting on eligible hosts and not yet spoken for,
        #    wait for an in-flight booting spare instead of launching a duplicate boot.
        eligible_booting_spares = sum(
            h.count_state(_SlotState.BOOTING_SPARE)
            for h in self._hosts.values()
            if h.state is HostState.READY and h.host_id not in exclude_hosts
        )
        already_attached = sum(1 for w in self._waiters if w.waiting_on_booting_spare)
        if eligible_booting_spares > already_attached:
            return ("wait", True)

        # 3. Reserve a FREE slot on the fullest suitable READY host for direct boot.
        free_pick = self._pick_fullest_ready_host_locked(
            slot_state=_SlotState.FREE,
            exclude_hosts=exclude_hosts,
        )
        if free_pick is not None:
            host, slot = free_pick
            slot.state = _SlotState.BOOTING_CLAIM
            slot.vault = vault
            slot.replacing = replacing
            return ("boot_claim", (host.host_id, slot.index))

        return ("wait", False)

    def _install_claim_locked(
        self,
        *,
        host: _Host,
        slot: _Slot,
        vault: str,
        guest: Any,
        replacing: bool,
        now: float,
        spare_hit: bool,
    ) -> Claim:
        claim_id = f"claim-{secrets.token_hex(8)}"
        claim = Claim(
            self,
            claim_id=claim_id,
            vault=vault,
            host_id=host.host_id,
            slot=slot.index,
            guest=guest,
            replacing=replacing,
            acquired_at=now,
        )
        slot.state = _SlotState.CLAIMED
        slot.guest = guest
        slot.claim = claim
        slot.vault = vault
        slot.replacing = replacing
        self._claims[claim_id] = claim
        self._acquires_total += 1
        if spare_hit:
            self._spare_hits += 1
        else:
            self._cold_boots += 1
        if replacing:
            self._replacements_total += 1
        return claim

    def _spare_deficit_locked(self) -> int:
        if self._closed:
            return 0
        if self.floor == 0 and self._is_idle_locked():
            return 0
        ready = self._ready_hosts_locked()
        if not ready:
            return 0
        current_spares = sum(
            h.count_state(_SlotState.READY_SPARE) + h.count_state(_SlotState.BOOTING_SPARE)
            for h in ready
        )
        return max(0, self.target_spares - current_spares)

    def _reserve_spare_slot_locked(self) -> tuple[str, int] | None:
        if self._spare_deficit_locked() <= 0:
            return None
        pick = self._pick_fullest_ready_host_locked(slot_state=_SlotState.FREE)
        if pick is None:
            return None
        host, slot = pick
        slot.state = _SlotState.BOOTING_SPARE
        return host.host_id, slot.index

    def _prepare_launch_locked(
        self, now: float
    ) -> tuple[str, tuple[int, dict[str, LaunchTokenRecord]]] | None:
        if not self._needs_host_launch_locked():
            return None
        # Reuse an unresolved dispatched launch token first (idempotent retry).
        unresolved = [
            rec
            for rec in self._launches.values()
            if rec.status == "dispatched"
            and rec.host_id is None
            and rec.client_token not in self._in_flight_launches
        ]
        if unresolved:
            unresolved.sort(key=lambda r: (r.created_at, r.client_token))
            token = unresolved[0].client_token
        else:
            if self._cap_host_count_locked() >= self.max_hosts:
                return None
            self._launch_seq += 1
            token = f"warm-h{self._launch_seq:03d}-{secrets.token_hex(6)}"
            self._launches[token] = LaunchTokenRecord(
                client_token=token,
                created_at=now,
                status="dispatched",
                host_id=None,
            )

        self._in_flight_launches.add(token)
        self._host_launches_started += 1
        self._last_launch_refusal = None
        return token, self._snapshot_launches_locked()

    def _snapshot_launches_locked(self) -> tuple[int, dict[str, LaunchTokenRecord]]:
        return (
            self._launch_seq,
            {
                k: LaunchTokenRecord(
                    client_token=v.client_token,
                    created_at=v.created_at,
                    status=v.status,
                    host_id=v.host_id,
                )
                for k, v in self._launches.items()
            },
        )

    def _plan_background_work_locked(self, now: float) -> list[tuple[str, Any]]:
        if self._closed or self._executor is None:
            return []
        tasks: list[tuple[str, Any]] = []
        prep = self._prepare_launch_locked(now)
        if prep is not None:
            tasks.append(("launch_host", prep))
        while True:
            slot_ref = self._reserve_spare_slot_locked()
            if slot_ref is None:
                break
            tasks.append(("boot_spare", slot_ref))
        return tasks

    def _compute_relocations_locked(self) -> list[str]:
        ready_vaults: set[str] = set()
        for host in self._hosts.values():
            if host.state is not HostState.READY:
                continue
            for slot in host.slots:
                if slot.state in (_SlotState.CLAIMED, _SlotState.BOOTING_CLAIM) and slot.vault:
                    ready_vaults.add(slot.vault)

        uncommitted = self._uncommitted_eligible_slots_locked()
        relocations: list[str] = []
        seen: set[str] = set()

        # Unhealthy hosts: relocate whenever any healthy slot is available.
        avail_unhealthy = uncommitted
        for host in sorted(
            (h for h in self._hosts.values() if h.state is HostState.UNHEALTHY),
            key=lambda h: h.created_seq,
        ):
            for slot in host.slots:
                if slot.state is _SlotState.CLAIMED and slot.vault:
                    if slot.vault in ready_vaults or slot.vault in seen:
                        continue
                    if avail_unhealthy >= 1:
                        relocations.append(slot.vault)
                        seen.add(slot.vault)
                        avail_unhealthy -= 1

        # Draining hosts: relocate only while room exists for both replacement AND spare headroom.
        avail_draining = uncommitted - len(relocations) - self.drain_headroom
        for host in sorted(
            (h for h in self._hosts.values() if h.state is HostState.DRAINING),
            key=lambda h: h.created_seq,
        ):
            for slot in host.slots:
                if slot.state is _SlotState.CLAIMED and slot.vault:
                    if slot.vault in ready_vaults or slot.vault in seen:
                        continue
                    if avail_draining >= 1:
                        relocations.append(slot.vault)
                        seen.add(slot.vault)
                        avail_draining -= 1

        return relocations

    # ------------------------------------------------------------------
    # Background task submission
    # ------------------------------------------------------------------

    def _submit_bg_tasks(self, tasks: list[tuple[str, Any]]) -> None:
        with self._lock:
            executor = self._executor
            if executor is None or self._closed:
                # Roll back any reserved slots / in-flight launch marks if closed concurrently.
                for kind, payload in tasks:
                    if kind == "boot_spare":
                        hid, sidx = payload
                        host = self._hosts.get(hid)
                        if host is not None and host.slots[sidx].state is _SlotState.BOOTING_SPARE:
                            host.slots[sidx].state = _SlotState.FREE
                    elif kind == "launch_host":
                        token, _snap = payload
                        self._in_flight_launches.discard(token)
                self._cond.notify_all()
                return

        for kind, payload in tasks:
            if kind == "boot_spare":
                hid, sidx = payload
                try:
                    fut = executor.submit(self._run_boot_spare, hid, sidx)
                except RuntimeError:
                    with self._cond:
                        host = self._hosts.get(hid)
                        if host is not None and host.slots[sidx].state is _SlotState.BOOTING_SPARE:
                            host.slots[sidx].state = _SlotState.FREE
                        self._cond.notify_all()
                    continue
            elif kind == "launch_host":
                token, snap = payload
                try:
                    fut = executor.submit(self._run_bg_host_launch, token, snap)
                except RuntimeError:
                    with self._cond:
                        self._in_flight_launches.discard(token)
                        self._cond.notify_all()
                    continue
            else:
                continue

            with self._lock:
                self._bg_futures.add(fut)
            fut.add_done_callback(self._on_bg_future_done)

    def _on_bg_future_done(self, fut: Future[Any]) -> None:
        with self._lock:
            self._bg_futures.discard(fut)

    # ------------------------------------------------------------------
    # Out-of-lock execution helpers (boot, destroy, launch, terminate, reconcile)
    # ------------------------------------------------------------------

    def _execute_boot_claim(
        self,
        *,
        vault: str,
        replacing: bool,
        host_id: str,
        slot_idx: int,
    ) -> Claim | None:
        try:
            guest = self._boot(host_id, slot_idx)
        except HostUnavailableError as exc:
            with self._cond:
                self._boot_failures += 1
                self.last_error = exc
                host = self._hosts.get(host_id)
                if host is not None and 0 <= slot_idx < len(host.slots):
                    slot = host.slots[slot_idx]
                    if slot.state is _SlotState.BOOTING_CLAIM:
                        slot.state = _SlotState.FREE
                        slot.vault = None
                        slot.replacing = False
                self._cond.notify_all()
            self.mark_host_unhealthy(host_id)
            return None
        except BaseException as exc:
            with self._cond:
                self._boot_failures += 1
                if isinstance(exc, Exception):
                    self.last_error = exc
                host = self._hosts.get(host_id)
                if host is not None and 0 <= slot_idx < len(host.slots):
                    slot = host.slots[slot_idx]
                    if slot.state is _SlotState.BOOTING_CLAIM:
                        slot.state = _SlotState.FREE
                        slot.vault = None
                        slot.replacing = False
                self._refresh_surplus_locked(self._clock())
                self._cond.notify_all()
            raise

        bg_tasks: list[tuple[str, Any]] = []
        must_destroy = False
        closed_abort = False

        with self._cond:
            host = self._hosts.get(host_id)
            now = self._clock()
            if self._closed:
                must_destroy = True
                closed_abort = True
                if host is not None and 0 <= slot_idx < len(host.slots):
                    host.slots[slot_idx].state = _SlotState.DESTROYING
                    host.slots[slot_idx].vault = None
                    host.slots[slot_idx].replacing = False
            elif host is None or host.state in (HostState.UNHEALTHY, HostState.TERMINATING):
                must_destroy = True
                if host is not None and 0 <= slot_idx < len(host.slots):
                    host.slots[slot_idx].state = _SlotState.DESTROYING
                    host.slots[slot_idx].vault = None
                    host.slots[slot_idx].replacing = False
            else:
                slot = host.slots[slot_idx]
                claim = self._install_claim_locked(
                    host=host,
                    slot=slot,
                    vault=vault,
                    guest=guest,
                    replacing=replacing,
                    now=now,
                    spare_hit=False,
                )
                self._refresh_surplus_locked(now)
                if self._background:
                    bg_tasks = self._plan_background_work_locked(now)
                self._cond.notify_all()

        if must_destroy:
            self._destroy_slot_guest(host_id, slot_idx, guest, ignore_host_error=True)
            if closed_abort:
                raise PoolClosedError("warm pool closed during guest boot")
            return None

        if bg_tasks:
            self._submit_bg_tasks(bg_tasks)
        return claim

    def _run_boot_spare(self, host_id: str, slot_idx: int) -> bool:
        """Boot an unbound spare outside the global lock. Returns True on success."""
        try:
            guest = self._boot(host_id, slot_idx)
        except Exception as exc:
            with self._cond:
                self._boot_failures += 1
                self.last_error = exc
                host = self._hosts.get(host_id)
                if (host is not None and 0 <= slot_idx < len(host.slots)
                        and host.slots[slot_idx].state is _SlotState.BOOTING_SPARE):
                    host.slots[slot_idx].state = _SlotState.FREE
                self._cond.notify_all()
            if isinstance(exc, HostUnavailableError):
                self.mark_host_unhealthy(host_id)
            return False

        discard = False
        with self._cond:
            host = self._hosts.get(host_id)
            if self._closed or host is None or host.state is not HostState.READY:
                discard = True
                if host is not None and 0 <= slot_idx < len(host.slots):
                    host.slots[slot_idx].state = _SlotState.DESTROYING
            else:
                slot = host.slots[slot_idx]
                slot.guest = guest
                slot.ready_at = self._clock()
                slot.state = _SlotState.READY_SPARE
            self._cond.notify_all()

        if discard:
            self._destroy_slot_guest(host_id, slot_idx, guest, ignore_host_error=True)
            return False
        return True

    def _destroy_slot_guest(
        self,
        host_id: str,
        slot_idx: int,
        guest: Any,
        *,
        ignore_host_error: bool,
    ) -> Exception | None:
        err: Exception | None = None
        try:
            self._destroy(guest)
        except HostUnavailableError as exc:
            if not ignore_host_error:
                err = exc
            self.last_error = exc
            self.mark_host_unhealthy(host_id)
            # Host is gone; release slot reference on our side so cleanup doesn't loop forever.
            with self._cond:
                host = self._hosts.get(host_id)
                if (host is not None and 0 <= slot_idx < len(host.slots)
                        and host.slots[slot_idx].state is _SlotState.DESTROYING):
                    host.slots[slot_idx].state = _SlotState.FREE
                    host.slots[slot_idx].guest = None
                self._cond.notify_all()
            return err
        except Exception as exc:
            err = exc
            with self._cond:
                self._destroy_failures += 1
                self.last_error = exc
                host = self._hosts.get(host_id)
                if host is not None and 0 <= slot_idx < len(host.slots):
                    slot = host.slots[slot_idx]
                    if slot.state is _SlotState.DESTROYING:
                        slot.state = _SlotState.DESTROY_FAILED
                        slot.guest = guest
                self._cond.notify_all()
            return err

        with self._cond:
            host = self._hosts.get(host_id)
            if host is not None and 0 <= slot_idx < len(host.slots):
                slot = host.slots[slot_idx]
                if slot.state is _SlotState.DESTROYING:
                    slot.state = _SlotState.FREE
                    slot.guest = None
            self._cond.notify_all()
        return None

    def _run_bg_host_launch(
        self,
        token: str,
        snapshot: tuple[int, dict[str, LaunchTokenRecord]],
    ) -> None:
        try:
            self._execute_host_launch(token, snapshot)
        except Exception:
            # Already recorded in state/last_error; background workers must not crash.
            return

        bg_tasks: list[tuple[str, Any]] = []
        with self._cond:
            if self._background and not self._closed:
                bg_tasks = self._plan_background_work_locked(self._clock())
        if bg_tasks:
            self._submit_bg_tasks(bg_tasks)

    def _execute_host_launch(
        self,
        token: str,
        snapshot: tuple[int, dict[str, LaunchTokenRecord]],
    ) -> str | None:
        # Persist the client token BEFORE invoking the host launch callback.
        try:
            self._store.save(*snapshot)
        except Exception as exc:
            with self._cond:
                self._in_flight_launches.discard(token)
                self._host_launches_failed += 1
                self.last_error = exc
                self._cond.notify_all()
            raise

        try:
            raw_result = self._launch_host(token)
        except HostLaunchRefusedError as exc:
            # Reconcile first if possible in case the provider actually started the host.
            adopted_id: str | None = None
            if self._list_hosts is not None:
                self._reconcile_hosts()
                with self._lock:
                    rec = self._launches.get(token)
                    if rec is not None and rec.host_id is not None:
                        adopted_id = rec.host_id
            if adopted_id is not None:
                with self._cond:
                    self._in_flight_launches.discard(token)
                    self._cond.notify_all()
                return adopted_id

            with self._cond:
                self._in_flight_launches.discard(token)
                rec = self._launches.get(token)
                if rec is not None and rec.host_id is None:
                    rec.status = "failed"
                self._host_launches_failed += 1
                self._last_launch_refusal = exc
                self.last_error = exc
                post_snap = self._snapshot_launches_locked()
                self._cond.notify_all()
            self._store.save(*post_snap)
            raise
        except Exception as exc:
            # Ambiguous / lost response: keep token persisted as "dispatched" so cap
            # is respected and subsequent reconciliation can adopt or idempotently retry.
            with self._cond:
                self._in_flight_launches.discard(token)
                self._host_launches_failed += 1
                self.last_error = exc
                post_snap = self._snapshot_launches_locked()
                self._cond.notify_all()
            self._store.save(*post_snap)
            raise

        if isinstance(raw_result, str):
            info = HostInfo(
                host_id=raw_result,
                state="ready",
                client_token=token,
                capacity=self._default_host_capacity,
            )
        elif isinstance(raw_result, HostInfo):
            info = HostInfo(
                host_id=raw_result.host_id,
                state=raw_result.state.lower(),
                client_token=raw_result.client_token or token,
                capacity=raw_result.capacity or self._default_host_capacity,
            )
        else:
            info = _parse_host_info(raw_result, self._default_host_capacity)

        with self._cond:
            self._in_flight_launches.discard(token)
            rec = self._launches.get(token)
            already_confirmed = rec is not None and rec.status == "confirmed"
            if rec is not None:
                rec.host_id = info.host_id
                rec.status = (
                    "terminated"
                    if info.state in _TERMINATED_PROVIDER_STATES
                    else "confirmed"
                )
            if not already_confirmed:
                self._host_launches_confirmed += 1
            self._upsert_host_from_info_locked(info, reconciled=False)
            self._refresh_surplus_locked(self._clock())
            post_snap = self._snapshot_launches_locked()
            self._cond.notify_all()

        self._store.save(*post_snap)
        return info.host_id

    def _upsert_host_from_info_locked(
        self,
        info: HostInfo,
        *,
        reconciled: bool,
    ) -> list[tuple[str, int, Any]]:
        """Update or adopt a host from provider info under ``self._lock``.

        Returns any detached spares ``(host_id, slot_idx, guest)`` to destroy outside lock.
        """
        spares_to_destroy: list[tuple[str, int, Any]] = []
        cap = info.capacity or self._default_host_capacity
        eff_slots = cap.effective_slots(self._guest_spec)
        state = info.state.lower()
        existing = self._hosts.get(info.host_id)

        if state in _TERMINATED_PROVIDER_STATES:
            if existing is not None and not existing.terminating_in_flight:
                spares_to_destroy.extend(self._detach_lost_host_locked(existing))
                if existing.state is HostState.TERMINATING:
                    self._host_terminations += 1
                del self._hosts[info.host_id]
            return spares_to_destroy

        if state in _TERMINATING_PROVIDER_STATES:
            if existing is not None:
                if existing.state is not HostState.TERMINATING:
                    spares_to_destroy.extend(self._detach_lost_host_locked(existing))
                    existing.state = HostState.TERMINATING
                existing.terminate_requested = True
            else:
                self._host_seq += 1
                self._hosts[info.host_id] = _Host(
                    host_id=info.host_id,
                    created_seq=self._host_seq,
                    state=HostState.TERMINATING,
                    capacity=cap,
                    effective_slots=max(0, eff_slots),
                    client_token=info.client_token,
                    terminate_requested=True,
                )
            return spares_to_destroy

        target_state = (
            HostState.LAUNCHING
            if state in _PENDING_PROVIDER_STATES
            else HostState.READY
        )

        if existing is None:
            self._host_seq += 1
            self._hosts[info.host_id] = _Host(
                host_id=info.host_id,
                created_seq=self._host_seq,
                state=target_state,
                capacity=cap,
                effective_slots=max(0, eff_slots),
                client_token=info.client_token,
            )
            if reconciled:
                self._host_launches_reconciled += 1
            return spares_to_destroy

        # Existing host: never resurrect a TERMINATING or UNHEALTHY host back to READY.
        if existing.state in (HostState.TERMINATING, HostState.UNHEALTHY):
            return spares_to_destroy

        if existing.state is HostState.LAUNCHING and target_state is HostState.READY:
            existing.state = HostState.READY
            existing.capacity = cap
            existing.effective_slots = max(0, eff_slots)
            existing.slots = [_Slot(index=i) for i in range(existing.effective_slots)]
        # Preserve DRAINING state if already draining.
        return spares_to_destroy

    def _detach_lost_host_locked(self, host: _Host) -> list[tuple[str, int, Any]]:
        detached: list[tuple[str, int, Any]] = []
        for slot in host.slots:
            if slot.state is _SlotState.READY_SPARE:
                guest = slot.guest
                slot.guest = None
                slot.state = _SlotState.DESTROYING
                detached.append((host.host_id, slot.index, guest))
            elif slot.state is _SlotState.CLAIMED and slot.claim is not None:
                slot.claim.host_lost = True
        return detached

    def _reconcile_hosts(self) -> bool:
        assert self._list_hosts is not None
        try:
            raw_list = self._list_hosts()
        except Exception as exc:
            with self._lock:
                self.last_error = exc
            return False

        infos = [_parse_host_info(item, self._default_host_capacity) for item in raw_list]
        by_id = {info.host_id: info for info in infos}

        spares_to_destroy: list[tuple[str, int, Any]] = []
        post_snap: tuple[int, dict[str, LaunchTokenRecord]] | None = None
        dirty = False

        with self._cond:
            now = self._clock()
            for info in infos:
                token = info.client_token
                reconciled_unresolved = False
                if token and token in self._launches:
                    rec = self._launches[token]
                    was_unresolved = (
                        rec.status == "dispatched"
                        and rec.host_id is None
                        and token not in self._in_flight_launches
                    )
                    new_status = (
                        "terminated"
                        if info.state in _TERMINATED_PROVIDER_STATES
                        else "confirmed"
                    )
                    if rec.host_id != info.host_id or rec.status != new_status:
                        rec.host_id = info.host_id
                        rec.status = new_status
                        dirty = True
                    if was_unresolved and new_status == "confirmed":
                        reconciled_unresolved = True
                elif info.state not in _TERMINATED_PROVIDER_STATES:
                    # Adopt an untracked owned host (e.g. across controller restart).
                    adopted_token = token or f"adopted-{info.host_id}"
                    if adopted_token not in self._launches:
                        self._launches[adopted_token] = LaunchTokenRecord(
                            client_token=adopted_token,
                            created_at=now,
                            status="confirmed",
                            host_id=info.host_id,
                        )
                        dirty = True
                        reconciled_unresolved = True

                spares_to_destroy.extend(
                    self._upsert_host_from_info_locked(
                        info, reconciled=reconciled_unresolved
                    )
                )

            # Detect previously known hosts that vanished from provider listing.
            for hid in list(self._hosts.keys()):
                if hid in by_id:
                    continue
                host = self._hosts[hid]
                # Do not evict a host whose launch or terminate call is currently in flight.
                if host.client_token in self._in_flight_launches:
                    continue
                if host.terminating_in_flight:
                    continue
                spares_to_destroy.extend(self._detach_lost_host_locked(host))
                if host.state is HostState.TERMINATING and host.terminate_requested:
                    self._host_terminations += 1
                if host.client_token and host.client_token in self._launches:
                    self._launches[host.client_token].status = "terminated"
                    dirty = True
                del self._hosts[hid]

            self._maybe_cancel_drain_for_demand_locked(now)
            self._refresh_surplus_locked(now)
            if dirty:
                post_snap = self._snapshot_launches_locked()
            self._cond.notify_all()

        if post_snap is not None:
            self._store.save(*post_snap)

        for hid, sidx, guest in spares_to_destroy:
            self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)

        return True

    def _retry_failed_destroys(self) -> None:
        retries: list[tuple[str, int, Any]] = []
        with self._lock:
            for host in self._hosts.values():
                for slot in host.slots:
                    if slot.state is _SlotState.DESTROY_FAILED:
                        guest = slot.guest
                        slot.guest = None
                        slot.state = _SlotState.DESTROYING
                        retries.append((host.host_id, slot.index, guest))

        for hid, sidx, guest in retries:
            self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)

    def _expire_idle_claims(self) -> None:
        assert self.idle_timeout is not None
        expired: list[tuple[Claim, str, int, Any]] = []
        with self._cond:
            now = self._clock()
            for claim in list(self._claims.values()):
                if claim.released:
                    continue
                if now - claim.last_used_at >= self.idle_timeout:
                    claim.released = True
                    claim.expired = True
                    self._claims.pop(claim.claim_id, None)
                    self._idle_expirations += 1
                    self._releases_total += 1
                    host = self._hosts.get(claim.host_id)
                    guest = claim.guest
                    if host is not None and 0 <= claim.slot < len(host.slots):
                        slot = host.slots[claim.slot]
                        if slot.claim is claim:
                            guest = slot.guest
                            slot.claim = None
                            slot.guest = None
                            slot.vault = None
                            slot.replacing = False
                            slot.state = _SlotState.DESTROYING
                    expired.append((claim, claim.host_id, claim.slot, guest))
            if expired:
                self._refresh_surplus_locked(now)
                self._cond.notify_all()

        for claim, hid, sidx, guest in expired:
            if self._on_expire is not None:
                try:
                    self._on_expire(claim)
                except Exception as exc:
                    self.last_error = exc
            self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)

    def _reconcile_drains(self) -> None:
        spares_to_destroy: list[tuple[str, int, Any]] = []
        with self._cond:
            now = self._clock()
            self._maybe_cancel_drain_for_demand_locked(now)
            self._refresh_surplus_locked(now)

            if (
                self._surplus_since is not None
                and now - self._surplus_since >= self.surplus_window
            ):
                ready = self._ready_hosts_locked()
                candidate = self._select_drain_candidate_locked(ready)
                if candidate is not None:
                    candidate.state = HostState.DRAINING
                    self._drains_started += 1
                    self._surplus_since = None

            # Destroy unassigned ready spares on any draining or unhealthy host.
            for host in self._hosts.values():
                if host.state in (HostState.DRAINING, HostState.UNHEALTHY):
                    for slot in host.slots:
                        if slot.state is _SlotState.READY_SPARE:
                            guest = slot.guest
                            slot.guest = None
                            slot.state = _SlotState.DESTROYING
                            spares_to_destroy.append((host.host_id, slot.index, guest))
            self._cond.notify_all()

        for hid, sidx, guest in spares_to_destroy:
            self._destroy_slot_guest(hid, sidx, guest, ignore_host_error=True)

        # Terminate draining or unhealthy hosts ONLY when every slot is FREE
        # (never terminate a host with an active reader or in-flight boot/destroy).
        hosts_to_terminate: list[str] = []
        with self._cond:
            for host in self._hosts.values():
                if (
                    host.state in (HostState.DRAINING, HostState.UNHEALTHY)
                    and host.all_free()
                    and not host.terminating_in_flight
                ):
                    host.state = HostState.TERMINATING
                    host.terminating_in_flight = True
                    hosts_to_terminate.append(host.host_id)
            self._cond.notify_all()

        for hid in hosts_to_terminate:
            self._execute_terminate_host(hid)

    def _retry_terminations(self) -> None:
        to_retry: list[str] = []
        with self._lock:
            for host in self._hosts.values():
                if (
                    host.state is HostState.TERMINATING
                    and host.all_free()
                    and not host.terminating_in_flight
                    and not host.terminate_requested
                ):
                    host.terminating_in_flight = True
                    to_retry.append(host.host_id)
        for hid in to_retry:
            self._execute_terminate_host(hid)

    def _execute_terminate_host(self, host_id: str) -> Exception | None:
        try:
            self._terminate_host(host_id)
        except Exception as exc:
            with self._cond:
                host = self._hosts.get(host_id)
                if host is not None:
                    host.terminating_in_flight = False
                self.last_error = exc
                self._cond.notify_all()
            return exc

        if self._list_hosts is not None:
            # Mark termination requested and reconcile against provider state so
            # hosts still in "shutting-down" remain counted against max_hosts cap.
            with self._cond:
                host = self._hosts.get(host_id)
                if host is not None:
                    host.terminating_in_flight = False
                    host.terminate_requested = True
                self._cond.notify_all()
            self._reconcile_hosts()
            return None

        post_snap: tuple[int, dict[str, LaunchTokenRecord]] | None = None
        with self._cond:
            host = self._hosts.pop(host_id, None)
            if host is not None:
                self._host_terminations += 1
                if host.client_token and host.client_token in self._launches:
                    self._launches[host.client_token].status = "terminated"
                    post_snap = self._snapshot_launches_locked()
            self._refresh_surplus_locked(self._clock())
            self._cond.notify_all()

        if post_snap is not None:
            self._store.save(*post_snap)
        return None

    def _ensure_hosts_sync(self) -> None:
        while True:
            with self._lock:
                if self._closed:
                    return
                prep = self._prepare_launch_locked(self._clock())
            if prep is None:
                return
            token, snap = prep
            try:
                self._execute_host_launch(token, snap)
            except Exception:
                # Error already recorded; avoid spinning in maintain().
                return

    def _top_up_spares_sync(self) -> None:
        while True:
            with self._lock:
                if self._closed:
                    return
                slot_ref = self._reserve_spare_slot_locked()
            if slot_ref is None:
                return
            hid, sidx = slot_ref
            ok = self._run_boot_spare(hid, sidx)
            if not ok:
                # Stop topping up on this tick if booting failed.
                return


__all__ = [
    "DEFAULT_ACQUIRE_TIMEOUT_SECONDS",
    "DEFAULT_DRAIN_HEADROOM",
    "DEFAULT_FLOOR",
    "DEFAULT_GUEST_MEM_MIB",
    "DEFAULT_GUEST_OVERHEAD_MIB",
    "DEFAULT_GUEST_VCPUS",
    "DEFAULT_HOST_MEMPOOL_MIB",
    "DEFAULT_HOST_VCPUS",
    "DEFAULT_MAX_HOSTS",
    "DEFAULT_MAX_QUEUE",
    "DEFAULT_SCALE_OUT_THRESHOLD",
    "DEFAULT_SLOTS_PER_HOST",
    "DEFAULT_SURPLUS_WINDOW_SECONDS",
    "DEFAULT_TARGET_SPARES",
    "Claim",
    "GuestSpec",
    "HostCapacity",
    "HostFactory",
    "HostInfo",
    "HostLaunchRefusedError",
    "HostState",
    "HostUnavailableError",
    "LaunchTokenRecord",
    "LaunchTokenStore",
    "LocalHostFactory",
    "Pool",
    "PoolCapacityError",
    "PoolClosedError",
    "PoolError",
    "PoolStats",
]
