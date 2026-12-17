"""Focused deterministic behavior, failure, and concurrency tests for warm_pool."""

from __future__ import annotations

import subprocess
import sys
import tempfile
import threading
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

AWS_DIR = Path(__file__).resolve().parent
if str(AWS_DIR) not in sys.path:
    sys.path.insert(0, str(AWS_DIR))

from warm_pool import (
    GuestSpec,
    HostCapacity,
    HostInfo,
    HostLaunchRefusedError,
    HostUnavailableError,
    Pool,
    PoolCapacityError,
    PoolClosedError,
)


class FakeClock:
    def __init__(self, initial: float = 0.0) -> None:
        self._lock = threading.Lock()
        self._now = float(initial)

    def __call__(self) -> float:
        with self._lock:
            return self._now

    def advance(self, seconds: float) -> float:
        with self._lock:
            self._now += float(seconds)
            return self._now

    def set(self, value: float) -> None:
        with self._lock:
            self._now = float(value)


class GuestTracker:
    """Deterministic fake guest runtime enforcing slot uniqueness and leak checks."""

    def __init__(self, *, unhashable: bool = False) -> None:
        self.lock = threading.Lock()
        self.unhashable = unhashable
        self.seq = 0
        self.boot_calls: list[tuple[str, int]] = []
        self.destroy_calls: list[Any] = []
        self.live_by_slot: dict[tuple[str, int], Any] = {}
        self.live_ids: set[str] = set()
        self.slot_collisions: list[tuple[str, int]] = []
        self.double_destroys: list[str] = []
        self.boot_hook: Any = None
        self.destroy_hook: Any = None

    def boot(self, host_id: str, slot: int) -> Any:
        if self.boot_hook is not None:
            self.boot_hook(host_id, slot)
        with self.lock:
            self.seq += 1
            gid = f"guest-{self.seq}@{host_id}:{slot}"
            guest: Any = {"id": gid, "host_id": host_id, "slot": slot} if self.unhashable else gid
            key = (host_id, slot)
            if key in self.live_by_slot:
                self.slot_collisions.append(key)
            self.live_by_slot[key] = guest
            self.live_ids.add(gid)
            self.boot_calls.append(key)
            return guest

    def destroy(self, guest: Any) -> None:
        if self.destroy_hook is not None:
            self.destroy_hook(guest)
        gid = guest["id"] if isinstance(guest, dict) else guest
        with self.lock:
            self.destroy_calls.append(guest)
            if gid not in self.live_ids:
                self.double_destroys.append(gid)
                return
            self.live_ids.remove(gid)
            for key, val in list(self.live_by_slot.items()):
                val_id = val["id"] if isinstance(val, dict) else val
                if val_id == gid:
                    del self.live_by_slot[key]
                    break


class FakeHostProvider:
    """Controllable host provider supporting lost responses, async shutdown, and host loss."""

    def __init__(
        self,
        *,
        capacity: HostCapacity | None = None,
        async_terminate: bool = False,
        initial_state: str = "ready",
    ) -> None:
        self.lock = threading.Lock()
        self.capacity = capacity
        self.async_terminate = async_terminate
        self.initial_state = initial_state
        self.seq = 0
        self.by_token: dict[str, str] = {}
        self.hosts: dict[str, HostInfo] = {}
        self.launch_tokens_seen: list[str] = []
        self.terminate_calls: list[str] = []
        self.list_calls = 0

        self.launch_hook: Any = None
        self.terminate_hook: Any = None
        self.list_hook: Any = None
        self.next_launch_lost_after_create = False
        self.next_launch_lost_before_create = False
        self.next_launch_refused = False
        self.fail_next_terminate = False
        self.fail_list = False

    def launch_host(self, client_token: str) -> HostInfo:
        if self.launch_hook is not None:
            self.launch_hook(client_token)
        with self.lock:
            self.launch_tokens_seen.append(client_token)
            if self.next_launch_refused:
                self.next_launch_refused = False
                raise HostLaunchRefusedError("InsufficientInstanceCapacity")
            if self.next_launch_lost_before_create:
                self.next_launch_lost_before_create = False
                raise ConnectionError("network drop before provider received request")

            existing_id = self.by_token.get(client_token)
            if existing_id is not None and existing_id in self.hosts:
                info = self.hosts[existing_id]
            else:
                self.seq += 1
                host_id = f"ec2-host-{self.seq}"
                info = HostInfo(
                    host_id=host_id,
                    state=self.initial_state,
                    client_token=client_token,
                    capacity=self.capacity,
                )
                self.by_token[client_token] = host_id
                self.hosts[host_id] = info

            if self.next_launch_lost_after_create:
                self.next_launch_lost_after_create = False
                raise ConnectionError("response lost after instance creation")
            return info

    def terminate_host(self, host_id: str) -> None:
        if self.terminate_hook is not None:
            self.terminate_hook(host_id)
        with self.lock:
            self.terminate_calls.append(host_id)
            if self.fail_next_terminate:
                self.fail_next_terminate = False
                raise RuntimeError("transient terminate failure")
            info = self.hosts.get(host_id)
            if info is not None:
                next_state = "shutting-down" if self.async_terminate else "terminated"
                self.hosts[host_id] = HostInfo(
                    host_id=info.host_id,
                    state=next_state,
                    client_token=info.client_token,
                    capacity=info.capacity,
                )

    def list_hosts(self) -> list[HostInfo]:
        if self.list_hook is not None:
            self.list_hook()
        with self.lock:
            self.list_calls += 1
            if self.fail_list:
                raise ConnectionError("describe hosts unavailable")
            return list(self.hosts.values())

    def set_host_state(
        self,
        host_id: str,
        state: str,
        *,
        capacity: HostCapacity | None = None,
    ) -> None:
        with self.lock:
            info = self.hosts[host_id]
            self.hosts[host_id] = HostInfo(
                host_id=info.host_id,
                state=state,
                client_token=info.client_token,
                capacity=capacity if capacity is not None else info.capacity,
            )

    def drop_host(self, host_id: str) -> None:
        with self.lock:
            self.hosts.pop(host_id, None)


def wait_until(predicate: Any, *, timeout: float = 3.0) -> None:
    deadline = threading.Event()
    import time

    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if predicate():
            return
        deadline.wait(0.005)
    raise AssertionError("condition not met before timeout")


class WarmPoolTests(unittest.TestCase):
    def test_unhealthy_and_expired_spares_are_replaced_before_delivery(self) -> None:
        class Reader:
            alive = True
            def is_alive(self):
                return self.alive

        readers, closed = [], []
        clock = FakeClock(0)
        def boot(host, slot):
            readers.append(Reader())
            return readers[-1]
        with Pool(boot, closed.append, clock=clock, background=False) as pool:
            pool.maintain()
            self.assertEqual(len(readers), 2)
            readers[0].alive = False
            first = pool.acquire("one")
            self.assertIn(readers[0], closed)
            self.assertTrue(first.guest.is_alive())
            pool.maintain()
            original = tuple(readers)
            clock.advance(750)
            second = pool.acquire("two")
            self.assertNotIn(second.guest, original)
            self.assertNotIn(first.guest, closed)
            self.assertTrue(first.healthy)

    def test_fast_launch_does_not_lose_notification(self) -> None:
        with Pool(lambda *_: object(), lambda _: None, floor=0) as pool:
            def submit_now(tasks):
                for kind, args in tasks:
                    if kind == "launch_host":
                        pool._run_bg_host_launch(*args)
                    elif kind == "boot_spare":
                        pool._run_boot_spare(*args)
                    else:
                        raise AssertionError(kind)
            pool._submit_bg_tasks = submit_now
            self.assertTrue(pool.acquire("first", timeout=1).healthy)

    def test_defaults_floor_spares_no_double_count_and_opaque_guests(self) -> None:
        clock = FakeClock(100.0)
        tracker = GuestTracker(unhashable=True)
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            clock=clock,
            background=False,
        )
        try:
            self.assertEqual(pool.maintain(), [])
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 1)
            self.assertEqual(st.ready_spares, 2)
            self.assertEqual(st.eligible_free_slots, 2)
            # 2 free + 2 ready spares = 4 total slots, never double-counted as 6.
            self.assertEqual(st.usable_slots, 4)
            self.assertEqual(st.eligible_total_slots, 4)
            self.assertEqual(len(tracker.boot_calls), 2)

            # Repeated maintain is a no-op (no duplicate boots or launches).
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(len(tracker.boot_calls), 2)

            claim = pool.acquire("vault-a")
            self.assertIsInstance(claim.guest, dict)
            self.assertEqual(claim.host_id, "host-1")
            st = pool.stats()
            self.assertEqual(st.spare_hits, 1)
            self.assertEqual(st.cold_boots, 0)
            self.assertEqual(st.active_claims, 1)
            self.assertEqual(st.ready_spares, 1)
            self.assertEqual(st.eligible_free_slots, 2)
            self.assertEqual(st.usable_slots, 3)

            # Idempotent release destroys guest exactly once.
            claim.release()
            claim.release()
            self.assertEqual(len(tracker.destroy_calls), 1)
            self.assertEqual(tracker.double_destroys, [])
            st = pool.stats()
            self.assertEqual(st.active_claims, 0)
            self.assertEqual(st.eligible_free_slots, 3)
            self.assertEqual(st.usable_slots, 4)
        finally:
            pool.close()
        self.assertEqual(tracker.live_ids, set())
        self.assertEqual(tracker.slot_collisions, [])

    def test_background_replenishment_and_async_scale_out_at_usable_one(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()
        host2_started = threading.Event()
        host2_release = threading.Event()
        launch_count = 0

        def on_launch(_token: str) -> None:
            nonlocal launch_count
            launch_count += 1
            if launch_count == 2:
                host2_started.set()
                self.assertTrue(host2_release.wait(3.0))

        provider.launch_hook = on_launch
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            host_factory=provider,
            clock=clock,
            background=True,
        )
        try:
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(pool.stats().ready_hosts, 1)
            self.assertEqual(pool.stats().ready_spares, 2)

            c1 = pool.acquire("v1")
            wait_until(lambda: pool.stats().ready_spares == 2)
            self.assertEqual(pool.stats().cap_hosts, 1)

            c2 = pool.acquire("v2")
            wait_until(lambda: pool.stats().ready_spares == 2)
            self.assertEqual(pool.stats().cap_hosts, 1)
            self.assertEqual(pool.stats().usable_slots, 2)

            # 3rd acquire drops usable to 1 -> returns immediately while host-2 launches async.
            c3 = pool.acquire("v3")
            self.assertTrue(host2_started.wait(2.0))
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 1)
            self.assertEqual(st.launching_hosts, 1)
            self.assertEqual(st.cap_hosts, 2)
            self.assertEqual(st.usable_slots, 1)

            # 4th acquire hits the 4th warm spare on host-1 while host-2 is still booting!
            c4 = pool.acquire("v4")
            self.assertEqual(c4.host_id, c1.host_id)
            self.assertEqual(pool.stats().usable_slots, 0)

            # 5th acquire waits for host-2 and succeeds as soon as host-2 becomes ready.
            with ThreadPoolExecutor(1) as ex:
                fut = ex.submit(pool.acquire, "v5", timeout=2.0)
                wait_until(lambda: pool.stats().queued_opens == 1)
                host2_release.set()
                c5 = fut.result(timeout=3.0)

            self.assertNotEqual(c5.host_id, c1.host_id)
            wait_until(lambda: pool.stats().ready_spares == 2)
            self.assertEqual(pool.stats().ready_hosts, 2)
            self.assertEqual(pool.stats().active_claims, 5)
            self.assertEqual(pool.stats().usable_slots, 3)

            for c in (c1, c2, c3, c4, c5):
                c.release()
        finally:
            host2_release.set()
            pool.close()
        self.assertEqual(tracker.live_ids, set())
        self.assertEqual(tracker.slot_collisions, [])

    def test_handoff_reservation_counts_toward_scale_out(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            host_factory=provider,
            clock=clock,
            background=True,
        )
        try:
            pool.maintain()
            c1 = pool.acquire("v1")
            c2 = pool.acquire("v2")
            wait_until(lambda: pool.stats().ready_spares == 2)
            self.assertEqual(pool.stats().cap_hosts, 1)

            # Replacing v1 consumes 3rd slot -> usable == 1 -> triggers async scale-out.
            c1_new = pool.acquire("v1", replacing=True)
            wait_until(lambda: pool.stats().ready_hosts == 2)
            c1.release()
            c1_new.release()
            c2.release()
        finally:
            pool.close()

    def test_no_duplicate_boot_attaches_to_in_flight_spare(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        boot_entered = threading.Event()
        boot_release = threading.Event()
        gate_used = False

        def hook(_host_id: str, _slot: int) -> None:
            nonlocal gate_used
            if not gate_used:
                gate_used = True
                boot_entered.set()
                self.assertTrue(boot_release.wait(3.0))

        tracker.boot_hook = hook
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            target_spares=1,
            clock=clock,
            background=True,
        )
        try:
            # Start maintain() on a worker thread so the 1 spare boot pauses on the gate.
            with ThreadPoolExecutor(2) as ex:
                maint_fut = ex.submit(pool.maintain)
                self.assertTrue(boot_entered.wait(2.0))
                st = pool.stats()
                self.assertEqual(st.booting_spares, 1)
                self.assertEqual(st.eligible_free_slots, 3)
                # 3 free + 1 booting spare = 4 usable (no double count).
                self.assertEqual(st.usable_slots, 4)

                # Acquire attaches to the in-flight spare rather than starting a 2nd boot.
                acq_fut = ex.submit(pool.acquire, "v1", timeout=2.0)
                wait_until(lambda: pool.stats().queued_opens == 1)
                # Still only 1 boot started so far.
                self.assertEqual(len(tracker.boot_calls), 0)  # hook blocks before append
                boot_release.set()
                maint_fut.result(timeout=3.0)
                claim = acq_fut.result(timeout=3.0)

            self.assertEqual(claim.vault, "v1")
            self.assertEqual(pool.stats().spare_hits, 1)
            self.assertEqual(pool.stats().cold_boots, 0)
            claim.release()
        finally:
            boot_release.set()
            pool.close()

    def test_packing_prefers_fullest_suitable_host(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=2,
            max_hosts=2,
            slots_per_host=4,
            target_spares=0,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            self.assertEqual(pool.stats().ready_hosts, 2)

            # First 4 claims pack onto host-1 (4/4) before touching host-2.
            h1_claims = [pool.acquire(f"v{i}") for i in range(4)]
            self.assertTrue(all(c.host_id == "host-1" for c in h1_claims))

            # Next 2 claims go onto host-2.
            c5 = pool.acquire("v5")
            c6 = pool.acquire("v6")
            self.assertEqual(c5.host_id, "host-2")
            self.assertEqual(c6.host_id, "host-2")

            # Release 3 claims on host-1 -> host-1 has 1 active, host-2 has 2 active.
            for c in h1_claims[:3]:
                c.release()

            # New claim must pack onto fuller host-2!
            c7 = pool.acquire("v7")
            self.assertEqual(c7.host_id, "host-2")

            for c in (h1_claims[3], c5, c6, c7):
                c.release()
        finally:
            pool.close()

    def test_reserve_last_slot_at_cap_for_replacements_and_backpressure(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=2,
            max_hosts=2,
            slots_per_host=4,
            target_spares=2,
            max_queue=2,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            claims = [pool.acquire(f"v{i}") for i in range(7)]
            pool.maintain()  # Boots the 8th slot as a ready spare.

            st = pool.stats()
            self.assertEqual(st.active_claims, 7)
            self.assertEqual(st.ready_spares, 1)
            self.assertEqual(st.usable_slots, 1)
            self.assertTrue(st.at_host_cap)
            self.assertTrue(st.last_slot_reserved)
            self.assertEqual(st.usable_for_normal, 0)

            # Normal open cannot consume the last reserved slot.
            with self.assertRaises(TimeoutError):
                pool.acquire("v-normal", timeout=0.04)
            self.assertEqual(pool.stats().acquire_timeouts, 1)

            # Fill the bounded normal queue (max_queue=2) and prove 3rd hits PoolCapacityError
            # while replacing=True STILL succeeds immediately on the reserved 8th slot!
            with ThreadPoolExecutor(3) as ex:
                q1 = ex.submit(pool.acquire, "q1", timeout=2.0)
                q2 = ex.submit(pool.acquire, "q2", timeout=2.0)
                wait_until(lambda: pool.stats().queued_opens == 2)

                with self.assertRaises(PoolCapacityError):
                    pool.acquire("q3", timeout=1.0)
                self.assertEqual(pool.stats().backpressure_rejections, 1)

                # Replacement gets priority and claims the 8th slot immediately!
                repl = pool.acquire("v0", replacing=True, timeout=1.0)
                self.assertEqual(pool.stats().active_claims, 8)
                self.assertEqual(pool.stats().replacements_total, 1)

                # Releasing old v0 returns to 7/8 -> q1/q2 STILL must not take reserved slot.
                claims[0].release()
                self.assertFalse(q1.done())
                self.assertFalse(q2.done())

                # Releasing v1 and v2 frees 2 slots beyond cap reserve -> q1 & q2 wake up!
                claims[1].release()
                claims[2].release()
                got1 = q1.result(timeout=2.0)
                got2 = q2.result(timeout=2.0)

            self.assertEqual(pool.stats().active_claims, 7)
            for c in [repl, got1, got2, *claims[3:]]:
                c.release()
        finally:
            pool.close()
        self.assertEqual(tracker.live_ids, set())

    def test_floor_zero_idle_no_replenishment_and_drain_to_zero(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=0,
            max_hosts=2,
            slots_per_host=4,
            target_spares=2,
            surplus_window=900.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            # Idle at floor=0: zero hosts, zero spares.
            self.assertEqual(pool.maintain(), [])
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 0)
            self.assertEqual(st.ready_spares, 0)
            self.assertEqual(provider.launch_tokens_seen, [])
            self.assertEqual(tracker.boot_calls, [])

            # First acquire scales up host-1 and boots v1.
            c1 = pool.acquire("v1")
            self.assertEqual(pool.stats().ready_hosts, 1)
            # Active demand enables spare replenishment on maintain().
            pool.maintain()
            self.assertEqual(pool.stats().ready_spares, 2)

            # Release -> idle at floor=0; surplus starts at t=0.
            c1.release()
            boots_before = len(tracker.boot_calls)
            clock.advance(899.0)
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(pool.stats().ready_hosts, 1)
            # No new spare boots while idle at floor=0.
            self.assertEqual(len(tracker.boot_calls), boots_before)

            # At t=900s sustained idle -> drains and terminates down to 0 hosts.
            clock.advance(1.0)
            self.assertEqual(pool.maintain(), [])
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 0)
            self.assertEqual(st.ready_spares, 0)
            self.assertEqual(st.host_terminations, 1)
            self.assertEqual(tracker.live_ids, set())

            # Stays at 0 hosts on subsequent maintain.
            clock.advance(100.0)
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(pool.stats().ready_hosts, 0)
        finally:
            pool.close()

    def test_sustained_surplus_fragmented_drain_relocation_and_failed_handoff(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=2,
            drain_headroom=2,
            surplus_window=900.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            # Fill host-1 (4 slots), triggering host-2 on maintain.
            c1 = pool.acquire("v1")
            c2 = pool.acquire("v2")
            c3 = pool.acquire("v3")
            pool.maintain()  # Launches host-2 at usable == 1.
            self.assertEqual(pool.stats().ready_hosts, 2)
            c4 = pool.acquire("v4")  # Packs onto host-1 (4/4).
            c5 = pool.acquire("v5")  # Lands on host-2.
            c6 = pool.acquire("v6")  # Lands on host-2.
            self.assertEqual(c4.host_id, "ec2-host-1")
            self.assertEqual(c6.host_id, "ec2-host-2")

            # Fragment occupancy: 1 active on host-1 (v4), 1 active on host-2 (v6).
            c1.release()
            c2.release()
            c3.release()
            c5.release()
            self.assertIsNotNone(pool.stats().surplus_since)

            # Transient spike breaks sustained surplus at t=500.
            clock.advance(500.0)
            spike = pool.acquire("v-spike")
            self.assertIsNone(pool.stats().surplus_since)
            spike.release()
            self.assertEqual(pool.stats().surplus_since, 500.0)

            # 899s after reset -> still no drain.
            clock.advance(899.0)
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(pool.stats().draining_hosts, 0)

            # 900s sustained surplus -> host-2 enters DRAINING, spares on host-2 destroyed,
            # host-1 warmed with spares, returns ["v6"] for relocation.
            clock.advance(1.0)
            relocate = pool.maintain()
            self.assertEqual(relocate, ["v6"])
            st = pool.stats()
            self.assertEqual(st.draining_host_ids, ("ec2-host-2",))
            self.assertEqual(st.ready_host_ids, ("ec2-host-1",))
            # Never terminate a host with an active reader!
            self.assertEqual(provider.terminate_calls, [])

            # Failed handoff: candidate lands on host-1 (NEVER draining host-2), then releases.
            failed_cand = pool.acquire("v6", replacing=True)
            self.assertEqual(failed_cand.host_id, "ec2-host-1")
            failed_cand.release()
            # Original c6 on host-2 is untouched; host-2 NOT terminated; relocation retried.
            self.assertTrue(c6.healthy)
            self.assertEqual(pool.maintain(), ["v6"])
            self.assertEqual(provider.terminate_calls, [])

            # Successful handoff: new claim lands on host-1.
            new_c6 = pool.acquire("v6", replacing=True)
            self.assertEqual(new_c6.host_id, "ec2-host-1")
            # While both old and new claims exist during handoff, drain is NOT cancelled,
            # host-2 is NOT terminated, and v6 is not spammed again.
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(pool.stats().draining_host_ids, ("ec2-host-2",))
            self.assertEqual(provider.terminate_calls, [])

            # Atomic handoff completed -> release old claim on host-2.
            c6.release()
            self.assertEqual(pool.maintain(), [])
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 1)
            self.assertEqual(st.draining_hosts, 0)
            self.assertEqual(st.host_terminations, 1)
            self.assertEqual(provider.terminate_calls, ["ec2-host-2"])
            self.assertEqual(st.ready_spares, 2)
            self.assertEqual(st.usable_slots, 2)

            c4.release()
            new_c6.release()
        finally:
            pool.close()
        self.assertEqual(tracker.live_ids, set())

    def test_drain_picks_empty_host_with_zero_relocations(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=0,
            surplus_window=900.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            h1 = [pool.acquire(f"a{i}") for i in range(4)]
            pool.maintain()
            h2 = [pool.acquire(f"b{i}") for i in range(2)]
            # Empty host-1 completely while host-2 holds 2 active claims.
            for c in h1:
                c.release()

            clock.advance(900.0)
            # Should drain empty host-1 immediately with zero relocations!
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(provider.terminate_calls, ["ec2-host-1"])
            self.assertEqual(pool.stats().ready_host_ids, ("ec2-host-2",))
            for c in h2:
                c.release()
        finally:
            pool.close()

    def test_cancel_drain_on_renewed_demand_and_on_peer_host_loss(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=1,
            surplus_window=900.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            c1, c2, c3 = pool.acquire("v1"), pool.acquire("v2"), pool.acquire("v3")
            pool.maintain()  # Launches host-2.
            c4 = pool.acquire("v4")
            c5 = pool.acquire("v5")  # On host-2.
            c1.release()
            c2.release()
            c3.release()

            # Enter drain on host-2 (holds v5; host-1 holds v4).
            clock.advance(900.0)
            self.assertEqual(pool.maintain(), ["v5"])
            self.assertEqual(pool.stats().draining_host_ids, ("ec2-host-2",))

            # Renewed demand (3rd vault) cancels drain on host-2 immediately!
            c6 = pool.acquire("v6")
            st = pool.stats()
            self.assertEqual(st.draining_hosts, 0)
            self.assertEqual(st.ready_hosts, 2)
            self.assertEqual(st.drains_cancelled, 1)
            self.assertEqual(len(provider.launch_tokens_seen), 2)

            # Drop back to 2 vaults and re-enter drain on host-2.
            c6.release()
            clock.advance(900.0)
            self.assertEqual(pool.maintain(), ["v5"])
            self.assertEqual(pool.stats().draining_host_ids, ("ec2-host-2",))

            # Peer host-1 fails while host-2 is draining -> cancels drain to preserve floor=1!
            pool.mark_host_unhealthy("ec2-host-1")
            st = pool.stats()
            self.assertEqual(st.draining_hosts, 0)
            self.assertEqual(st.ready_host_ids, ("ec2-host-2",))
            self.assertEqual(st.drains_cancelled, 2)
            self.assertTrue(c4.host_lost)

            c4.release()
            c5.release()
        finally:
            pool.close()

    def test_fake_clock_idle_reader_expiration(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        expired_vaults: list[str] = []
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            idle_timeout=300.0,
            target_spares=0,
            clock=clock,
            background=False,
            on_expire=lambda claim: expired_vaults.append(claim.vault),
        )
        try:
            pool.maintain()
            c1 = pool.acquire("v1")
            c2 = pool.acquire("v2")

            clock.advance(200.0)
            c1.touch()  # Refresh v1, leave v2 idle.
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(expired_vaults, [])

            clock.advance(100.0)  # t=300: v2 idle 300s, v1 idle 100s.
            self.assertEqual(pool.maintain(), [])
            self.assertEqual(expired_vaults, ["v2"])
            self.assertTrue(c2.expired)
            self.assertTrue(c2.released)
            self.assertFalse(c1.released)
            self.assertEqual(pool.stats().idle_expirations, 1)
            self.assertEqual(pool.stats().active_claims, 1)

            # Calling release on already-expired claim is a safe no-op.
            c2.release()
            self.assertEqual(tracker.double_destroys, [])

            clock.advance(199.0)  # t=499: v1 idle 299s -> still alive.
            pool.maintain()
            self.assertFalse(c1.released)

            clock.advance(1.0)  # t=500: v1 idle 300s -> expires.
            pool.maintain()
            self.assertTrue(c1.expired)
            self.assertEqual(expired_vaults, ["v2", "v1"])
            self.assertEqual(pool.stats().active_claims, 0)
        finally:
            pool.close()
        self.assertEqual(tracker.live_ids, set())

    def test_shutting_down_host_counts_against_cap(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider(async_terminate=True)
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=1,
            surplus_window=900.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            c1, c2, c3 = pool.acquire("v1"), pool.acquire("v2"), pool.acquire("v3")
            pool.maintain()  # Launches host-2.
            self.assertEqual(pool.stats().ready_hosts, 2)

            # Release all -> after 900s host-2 enters shutting-down (not yet terminated).
            c1.release()
            c2.release()
            c3.release()
            clock.advance(900.0)
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 1)
            self.assertEqual(st.terminating_hosts, 1)
            self.assertEqual(st.cap_hosts, 2)
            self.assertTrue(st.at_host_cap)

            # Open 3 vaults on host-1 -> usable == 1, but cap is full so NO 3rd host launches
            # and the 4th slot is reserved for replacements!
            a1, a2, a3 = pool.acquire("a1"), pool.acquire("a2"), pool.acquire("a3")
            pool.maintain()
            self.assertEqual(len(provider.launch_tokens_seen), 2)
            with self.assertRaises(TimeoutError):
                pool.acquire("a4", timeout=0.03)
            repl = pool.acquire("a1", replacing=True)
            a1.release()

            # Provider finishes terminating host-2 -> maintain frees cap and scales out host-3!
            provider.set_host_state("ec2-host-2", "terminated")
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.terminating_hosts, 0)
            self.assertEqual(st.ready_hosts, 2)
            self.assertEqual(len(provider.launch_tokens_seen), 3)

            for c in (repl, a2, a3):
                c.release()
        finally:
            pool.close()

    def test_persisted_launch_token_reconciles_lost_response_across_restart(self) -> None:
        clock = FakeClock(10.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        with tempfile.TemporaryDirectory() as tmp:
            state_path = Path(tmp) / "warm_pool_state.json"

            # Subcase A: provider created host-1, then response was lost.
            provider.next_launch_lost_after_create = True
            pool1 = Pool(
                tracker.boot,
                tracker.destroy,
                floor=1,
                max_hosts=2,
                host_factory=provider,
                state_path=state_path,
                clock=clock,
                background=False,
            )
            try:
                pool1.maintain()
                st = pool1.stats()
                self.assertEqual(st.ready_hosts, 0)
                self.assertEqual(st.unresolved_launches, 1)
                self.assertEqual(st.cap_hosts, 1)
                self.assertEqual(len(provider.launch_tokens_seen), 1)
                lost_token = provider.launch_tokens_seen[0]
                self.assertTrue(state_path.is_file())
            finally:
                pool1.close()

            # Simulate controller restart: new Pool loads state_path and reconciles via list_hosts.
            pool2 = Pool(
                tracker.boot,
                tracker.destroy,
                floor=1,
                max_hosts=2,
                host_factory=provider,
                state_path=state_path,
                clock=clock,
                background=False,
            )
            try:
                self.assertEqual(pool2.maintain(), [])
                st = pool2.stats()
                self.assertEqual(st.ready_hosts, 1)
                self.assertEqual(st.unresolved_launches, 0)
                self.assertEqual(st.host_launches_reconciled, 1)
                self.assertEqual(st.ready_spares, 2)
                # Crucially: launch_host was NEVER called a second time!
                self.assertEqual(provider.launch_tokens_seen, [lost_token])
                rec = pool2.launch_records()[lost_token]
                self.assertEqual(rec.status, "confirmed")
                self.assertEqual(rec.host_id, "ec2-host-1")

                # Subcase B: request lost BEFORE provider received it -> retry reuses exact token!
                provider.next_launch_lost_before_create = True
                c1, c2, c3 = pool2.acquire("v1"), pool2.acquire("v2"), pool2.acquire("v3")
                pool2.maintain()
                self.assertEqual(pool2.stats().ready_hosts, 1)
                self.assertEqual(pool2.stats().unresolved_launches, 1)
                self.assertEqual(pool2.stats().cap_hosts, 2)
                retry_token = provider.launch_tokens_seen[1]

                # Next maintain retries with the EXACT SAME client_token (idempotent!).
                pool2.maintain()
                self.assertEqual(pool2.stats().ready_hosts, 2)
                self.assertEqual(pool2.stats().unresolved_launches, 0)
                self.assertEqual(
                    provider.launch_tokens_seen,
                    [lost_token, retry_token, retry_token],
                )
                for c in (c1, c2, c3):
                    c.release()
            finally:
                pool2.close()

    def test_terminal_launch_refusal_and_list_hosts_failure_safety(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()
        provider.next_launch_refused = True
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 0)
            self.assertEqual(st.unresolved_launches, 0)
            self.assertEqual(st.cap_hosts, 0)
            self.assertEqual(st.host_launches_failed, 1)

            # Succeeds cleanly on next attempt since terminal refusal freed cap.
            pool.maintain()
            self.assertEqual(pool.stats().ready_hosts, 1)

            # list_hosts failure is fail-closed: keeps tracked host and does NOT launch new ones.
            c1, c2, c3 = pool.acquire("v1"), pool.acquire("v2"), pool.acquire("v3")
            provider.fail_list = True
            launches_before = len(provider.launch_tokens_seen)
            pool.maintain()
            self.assertEqual(pool.stats().ready_hosts, 1)
            self.assertEqual(len(provider.launch_tokens_seen), launches_before)

            provider.fail_list = False
            pool.maintain()
            self.assertEqual(pool.stats().ready_hosts, 2)
            for c in (c1, c2, c3):
                c.release()
        finally:
            pool.close()

    def test_host_capacity_memory_vcpu_and_pending_to_ready_discovery(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider(initial_state="pending")
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=1,
            slots_per_host=4,
            target_spares=2,
            guest_spec=GuestSpec(mem_mib=1024, overhead_mib=18, vcpus=1),
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.launching_hosts, 1)
            self.assertEqual(st.ready_hosts, 0)
            self.assertEqual(st.cap_hosts, 1)

            # Host transitions to ready with tighter 2500 MiB mempool -> only 2 effective slots.
            provider.set_host_state(
                "ec2-host-1",
                "ready",
                capacity=HostCapacity(slots=4, mempool_mib=2500, vcpus=4),
            )
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.ready_hosts, 1)
            self.assertEqual(st.eligible_total_slots, 2)
            self.assertEqual(st.ready_spares, 2)

            # 1 normal open succeeds; 2nd slot at cap is reserved for replacing=True.
            c1 = pool.acquire("v1")
            with self.assertRaises(TimeoutError):
                pool.acquire("v2", timeout=0.03)
            c1_new = pool.acquire("v1", replacing=True)
            c1.release()
            c1_new.release()
        finally:
            pool.close()

    def test_host_loss_failover_and_boot_destroy_failure_recovery(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()
        fail_host1_boot = False
        fail_destroy_once = False

        def boot_hook(host_id: str, _slot: int) -> None:
            if fail_host1_boot and host_id == "ec2-host-1":
                raise HostUnavailableError("host-1 unreachable")

        def destroy_hook(_guest: Any) -> None:
            nonlocal fail_destroy_once
            if fail_destroy_once:
                fail_destroy_once = False
                raise RuntimeError("transient destroy failure")

        tracker.boot_hook = boot_hook
        tracker.destroy_hook = destroy_hook

        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=2,
            max_hosts=2,
            target_spares=0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            self.assertEqual(pool.stats().ready_hosts, 2)

            # Boot raises HostUnavailableError on host-1 -> transparently fails over to host-2!
            fail_host1_boot = True
            c1 = pool.acquire("v1")
            self.assertEqual(c1.host_id, "ec2-host-2")
            self.assertEqual(pool.stats().unhealthy_hosts, 1)
            self.assertEqual(pool.stats().ready_hosts, 1)

            # Transient destroy failure quarantines slot until maintain() retries destroy.
            fail_destroy_once = True
            with self.assertRaises(RuntimeError):
                c1.release()
            st = pool.stats()
            self.assertEqual(st.active_claims, 0)
            self.assertEqual(st.destroy_failed_slots, 1)
            self.assertEqual(st.eligible_free_slots, 3)

            # maintain() retries destroy, recovers quarantined slot, and terminates unhealthy host-1.
            fail_host1_boot = False
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.destroy_failed_slots, 0)
            self.assertEqual(st.unhealthy_hosts, 0)
            self.assertEqual(st.ready_hosts, 2)  # floor=2 restored with ec2-host-3!

            # Provider suddenly drops ec2-host-2 while a claim is active.
            c2 = pool.acquire("v2")
            host_of_c2 = c2.host_id
            provider.drop_host(host_of_c2)
            pool.maintain()
            self.assertTrue(c2.host_lost)
            self.assertFalse(c2.healthy)
            # Replacement host automatically brought up to preserve floor=2.
            self.assertEqual(pool.stats().ready_hosts, 2)
            c2.release()
        finally:
            pool.close()
        self.assertEqual(tracker.live_ids, set())

    def test_no_io_holding_global_lock(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()

        callbacks_checked: list[str] = []
        pool_ref: list[Pool] = []

        def verify_lock_free(name: str) -> None:
            pool = pool_ref[0]
            # Calling pool.stats() from inside the callback on the SAME thread would
            # immediately self-deadlock if the non-reentrant threading.Lock were held!
            _ = pool.stats()
            # Also verify another thread can acquire _lock concurrently.
            done = threading.Event()

            def probe() -> None:
                _ = pool.stats()
                done.set()

            t = threading.Thread(target=probe)
            t.start()
            self.assertTrue(done.wait(2.0), f"global lock held during {name}")
            t.join(timeout=2.0)
            callbacks_checked.append(name)

        tracker.boot_hook = lambda _h, _s: verify_lock_free("boot")
        tracker.destroy_hook = lambda _g: verify_lock_free("destroy")
        provider.launch_hook = lambda _t: verify_lock_free("launch_host")
        provider.terminate_hook = lambda _h: verify_lock_free("terminate_host")
        provider.list_hook = lambda: verify_lock_free("list_hosts")

        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=0,
            max_hosts=2,
            target_spares=1,
            surplus_window=10.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        pool_ref.append(pool)
        try:
            pool.maintain()
            c = pool.acquire("v1")
            pool.maintain()
            c.release()
            clock.advance(10.0)
            pool.maintain()
        finally:
            pool.close()

        for required in ("boot", "destroy", "launch_host", "terminate_host", "list_hosts"):
            self.assertIn(required, callbacks_checked)

    def test_concurrent_acquire_release_maintain_and_close_races(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        provider = FakeHostProvider()
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=2,
            max_queue=32,
            host_factory=provider,
            clock=clock,
            background=True,
        )
        errors: list[BaseException] = []
        stop_maint = threading.Event()

        def maintainer() -> None:
            while not stop_maint.is_set():
                try:
                    pool.maintain()
                    st = pool.stats()
                    if st.cap_hosts > st.max_hosts:
                        errors.append(
                            AssertionError(f"cap exceeded: {st.cap_hosts} > {st.max_hosts}")
                        )
                except Exception as exc:
                    errors.append(exc)
                stop_maint.wait(0.002)

        def worker(idx: int) -> None:
            try:
                for step in range(12):
                    vault = f"v-{idx}-{step}"
                    claim = pool.acquire(vault, replacing=(step % 4 == 0), timeout=3.0)
                    claim.touch()
                    if step % 3 == 0:
                        repl = pool.acquire(vault, replacing=True, timeout=3.0)
                        claim.release()
                        repl.release()
                    else:
                        claim.release()
            except Exception as exc:
                errors.append(exc)

        maint_thread = threading.Thread(target=maintainer)
        maint_thread.start()
        try:
            with ThreadPoolExecutor(6) as ex:
                futs = [ex.submit(worker, i) for i in range(6)]
                for f in futs:
                    f.result(timeout=10.0)
        finally:
            stop_maint.set()
            maint_thread.join(timeout=3.0)
            pool.close()

        self.assertEqual(errors, [])
        self.assertEqual(tracker.slot_collisions, [])
        self.assertEqual(tracker.double_destroys, [])
        self.assertEqual(tracker.live_ids, set())

    def test_close_interrupts_waiters_and_destroys_late_boot(self) -> None:
        clock = FakeClock()
        tracker = GuestTracker()
        boot_entered = threading.Event()
        boot_release = threading.Event()
        gate_armed = False

        def boot_hook(_h: str, _s: int) -> None:
            nonlocal gate_armed
            if gate_armed:
                gate_armed = False
                boot_entered.set()
                self.assertTrue(boot_release.wait(3.0))

        tracker.boot_hook = boot_hook
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=1,
            slots_per_host=2,
            target_spares=0,
            clock=clock,
            background=False,
        )
        pool.maintain()
        # Hold slot 0 so slot 1 is reserved at cap for replacing=True.
        pool.acquire("v1")
        with ThreadPoolExecutor(2) as ex:
            # Normal waiter blocks because last slot is reserved at cap.
            waiter_fut = ex.submit(pool.acquire, "v2", timeout=5.0)
            wait_until(lambda: pool.stats().queued_opens == 1)

            # Replacement enters boot() on slot 1 and pauses while pool.close() runs.
            gate_armed = True
            boot_fut = ex.submit(pool.acquire, "v1", replacing=True, timeout=5.0)
            self.assertTrue(boot_entered.wait(2.0))

            close_thread = threading.Thread(target=pool.close)
            close_thread.start()
            with self.assertRaises(PoolClosedError):
                waiter_fut.result(timeout=3.0)

            boot_release.set()
            with self.assertRaises(PoolClosedError):
                boot_fut.result(timeout=3.0)
            close_thread.join(timeout=3.0)

        with self.assertRaises(PoolClosedError):
            pool.acquire("v3")
        # Both c1 and the guest whose boot finished after close() were cleanly destroyed.
        self.assertEqual(tracker.live_ids, set())
        self.assertEqual(tracker.double_destroys, [])

    def test_real_local_subprocess_guest_callbacks(self) -> None:
        procs: list[subprocess.Popen[str]] = []

        def boot_proc(_host_id: str, _slot: int) -> subprocess.Popen[str]:
            proc = subprocess.Popen(
                [sys.executable, "-c", "import time; time.sleep(60)"],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                text=True,
            )
            procs.append(proc)
            return proc

        def destroy_proc(proc: subprocess.Popen[str]) -> None:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=3.0)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=3.0)

        with Pool(
            boot_proc,
            destroy_proc,
            floor=1,
            target_spares=1,
            background=False,
        ) as pool:
            pool.maintain()
            claim = pool.acquire("local-vault")
            self.assertIsNone(claim.guest.poll())
            claim.release()
            self.assertIsNotNone(claim.guest.poll())

        self.assertGreaterEqual(len(procs), 1)
        self.assertTrue(all(p.poll() is not None for p in procs))

    def test_plain_launch_and_terminate_callbacks_with_terminate_retry(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        tokens_by_id: dict[str, str] = {}
        terminated: list[str] = []
        fail_first_term = True

        def launch(token: str) -> str:
            if token not in tokens_by_id:
                tokens_by_id[token] = f"custom-{len(tokens_by_id) + 1}"
            return tokens_by_id[token]

        def terminate(host_id: str) -> None:
            nonlocal fail_first_term
            terminated.append(host_id)
            if fail_first_term:
                fail_first_term = False
                raise RuntimeError("transient terminate error")

        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=0,
            max_hosts=2,
            target_spares=0,
            surplus_window=60.0,
            launch_host=launch,
            terminate_host=terminate,
            clock=clock,
            background=False,
        )
        try:
            c = pool.acquire("v1")
            self.assertEqual(c.host_id, "custom-1")
            c.release()

            # First terminate fails -> host stays TERMINATING and counts against cap.
            clock.advance(60.0)
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.terminating_hosts, 1)
            self.assertEqual(st.cap_hosts, 1)
            self.assertEqual(terminated, ["custom-1"])

            # Second maintain retries terminate and succeeds.
            pool.maintain()
            st = pool.stats()
            self.assertEqual(st.terminating_hosts, 0)
            self.assertEqual(st.cap_hosts, 0)
            self.assertEqual(st.host_terminations, 1)
            self.assertEqual(terminated, ["custom-1", "custom-1"])
        finally:
            pool.close()

    def test_launch_and_terminate_races_with_concurrent_reconcile(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()

        # Race 1: launch creates host in provider, pauses before returning while maintain reconciles.
        launch_paused = threading.Event()
        launch_resume = threading.Event()

        def orig_launch(token: str) -> HostInfo:
            info = provider.launch_host(token)
            launch_paused.set()
            self.assertTrue(launch_resume.wait(3.0))
            return info

        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            target_spares=0,
            surplus_window=10.0,
            launch_host=orig_launch,
            terminate_host=provider.terminate_host,
            list_hosts=provider.list_hosts,
            clock=clock,
            background=False,
        )
        try:
            with ThreadPoolExecutor(1) as ex:
                fut = ex.submit(pool.maintain)
                self.assertTrue(launch_paused.wait(2.0))
                # Concurrent maintain sees the host via list_hosts before launch returns.
                pool.maintain()
                self.assertEqual(pool.stats().ready_hosts, 1)
                self.assertEqual(pool.stats().host_launches_reconciled, 0)
                launch_resume.set()
                fut.result(timeout=3.0)

            self.assertEqual(pool.stats().ready_hosts, 1)
            self.assertEqual(pool.stats().cap_hosts, 1)
            self.assertEqual(len(provider.launch_tokens_seen), 1)
        finally:
            launch_resume.set()
            pool.close()

        # Race 2: terminate pauses before mutating provider while concurrent maintain runs list_hosts.
        provider2 = FakeHostProvider()
        term_paused = threading.Event()
        term_resume = threading.Event()

        def slow_terminate(host_id: str) -> None:
            term_paused.set()
            self.assertTrue(term_resume.wait(3.0))
            provider2.terminate_host(host_id)

        pool2 = Pool(
            tracker.boot,
            tracker.destroy,
            floor=0,
            max_hosts=1,
            target_spares=0,
            surplus_window=10.0,
            launch_host=provider2.launch_host,
            terminate_host=slow_terminate,
            list_hosts=provider2.list_hosts,
            clock=clock,
            background=False,
        )
        try:
            c = pool2.acquire("v1")
            c.release()
            clock.advance(10.0)
            with ThreadPoolExecutor(1) as ex:
                fut = ex.submit(pool2.maintain)
                self.assertTrue(term_paused.wait(2.0))
                # list_hosts still reports host as ready, MUST NOT resurrect TERMINATING host!
                pool2.maintain()
                self.assertEqual(pool2.stats().terminating_hosts, 1)
                self.assertEqual(pool2.stats().ready_hosts, 0)
                term_resume.set()
                fut.result(timeout=3.0)
            self.assertEqual(pool2.stats().cap_hosts, 0)
            self.assertEqual(pool2.stats().host_terminations, 1)
        finally:
            term_resume.set()
            pool2.close()

    def test_relocation_waits_for_headroom_and_exclude_hosts_scales_out(self) -> None:
        clock = FakeClock(0.0)
        tracker = GuestTracker()
        provider = FakeHostProvider()
        destroy_paused = threading.Event()
        destroy_resume = threading.Event()
        gate_guest: list[Any] = []

        def destroy_hook(guest: Any) -> None:
            if gate_guest and guest == gate_guest[0]:
                destroy_paused.set()
                self.assertTrue(destroy_resume.wait(3.0))

        tracker.destroy_hook = destroy_hook
        pool = Pool(
            tracker.boot,
            tracker.destroy,
            floor=1,
            max_hosts=2,
            slots_per_host=4,
            target_spares=0,
            drain_headroom=2,
            surplus_window=100.0,
            host_factory=provider,
            clock=clock,
            background=False,
        )
        try:
            pool.maintain()
            c1 = pool.acquire("v1")
            # exclude_hosts={"ec2-host-1"} scales out host-2 even though host-1 has free slots.
            c1_other = pool.acquire("v1", replacing=True, exclude_hosts={c1.host_id})
            self.assertEqual(c1.host_id, "ec2-host-1")
            self.assertEqual(c1_other.host_id, "ec2-host-2")

            # Acquire c2 & c3 while c1 is still on host-1 (1-vs-1 tie picks older host-1, then 2>1).
            c2 = pool.acquire("v2")
            c3 = pool.acquire("v3")
            c1.release()
            self.assertEqual(c2.host_id, "ec2-host-1")
            self.assertEqual(c3.host_id, "ec2-host-1")
            # Pause c3's destroy so host-1 temporarily holds 1 CLAIMED + 1 DESTROYING (2 uncommitted).
            gate_guest.append(c3.guest)
            with ThreadPoolExecutor(1) as ex:
                rel_fut = ex.submit(c3.release)
                self.assertTrue(destroy_paused.wait(2.0))
                # Total active is now 2 (v2 on host-1, v1 on host-2) -> surplus starts!
                clock.advance(100.0)
                # host-2 enters DRAINING, but host-1 only has 2 uncommitted slots (1 DESTROYING)
                # so relocation of v1 must wait until room exists for replacement + 2 headroom!
                self.assertEqual(pool.maintain(), [])
                self.assertEqual(pool.stats().draining_host_ids, ("ec2-host-2",))

                # Complete destroy -> host-1 now has 3 uncommitted slots -> relocation proposed!
                destroy_resume.set()
                rel_fut.result(timeout=3.0)
                self.assertEqual(pool.maintain(), ["v1"])

            c2.release()
            c1_other.release()
        finally:
            destroy_resume.set()
            pool.close()

    def test_parameter_validation(self) -> None:
        tracker = GuestTracker()
        provider = FakeHostProvider()
        with self.assertRaises(ValueError):
            Pool(tracker.boot, tracker.destroy, floor=-1)
        with self.assertRaises(ValueError):
            Pool(tracker.boot, tracker.destroy, floor=3, max_hosts=2)
        with self.assertRaises(ValueError):
            Pool(tracker.boot, tracker.destroy, floor=True)  # type: ignore[arg-type]
        with self.assertRaises(ValueError):
            Pool(tracker.boot, tracker.destroy, max_hosts=0)
        with self.assertRaises(ValueError):
            Pool(tracker.boot, tracker.destroy, slots_per_host=0)
        with self.assertRaises(ValueError):
            Pool(
                tracker.boot,
                tracker.destroy,
                host_factory=provider,
                launch_host=provider.launch_host,
            )
        with Pool(tracker.boot, tracker.destroy, floor=0, background=False) as pool:
            with self.assertRaises(ValueError):
                pool.acquire("")
            with self.assertRaises(ValueError):
                pool.acquire("v1", timeout=-1.0)


if __name__ == "__main__":
    unittest.main()
