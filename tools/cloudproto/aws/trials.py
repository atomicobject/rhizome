"""Workloads shared by both confidential reader adapters."""

import base64
import math
import statistics
import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass


@dataclass(frozen=True)
class Probe:
    query: str
    body: bytes


def decode_probes(records):
    return [
        Probe(p["query"], base64.b64decode(p["body"], validate=True)) for p in records
    ]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def duration(start):
    return round((time.monotonic() - start) * 1000, 3)


class Trials:
    def __init__(self, fleet, probes, emit, check, *, host_count=None):
        self.fleet = fleet
        self.backend = fleet.backend
        self.probes = probes
        self.emit = emit
        self.check = check
        self.host_count = host_count
        self.reservations = []

    def set_floor(self, count):
        self.reservations = self.backend.floor(count) or []
        self._hosts(count)

    def _hosts(self, expected):
        start = time.monotonic()
        while True:
            self.check()
            count = len(self.backend.hosts())
            require(count <= 2, "host limit exceeded")
            physical = self.host_count() if self.host_count else count
            require(physical <= 2, "physical host limit exceeded")
            if count == physical == expected and all(
                self.backend.healthy(task) for task in self.reservations
            ):
                self.emit("capacity", hosts=count, wait_ms=duration(start))
                return
            require(duration(start) < 360_000, "host transition timeout")
            time.sleep(3)

    def _pair(self, vault, index, user="u1"):
        self.check()
        probe = self.probes[vault][index % len(self.probes[vault])]
        start = time.monotonic()
        hits = self.fleet.request(user, vault, "search", probe.query)
        require(len(hits) == 1, "expected unique match")
        search = duration(start)
        before_read = time.monotonic()
        body = self.fleet.request(user, vault, "read", hits[0])
        require(body == probe.body, "wrong note content")
        return hits[0], search, duration(before_read), duration(start)

    def cold(self, vault, floor, repeats=3):
        self.fleet.drain(vault)
        self.set_floor(floor)
        for i in range(repeats):
            self._hosts(floor)
            _, search, read, verified = self._pair(vault, i)
            self.emit(
                "cold",
                notes=len(self.probes[vault]),
                floor=floor,
                trial=i,
                search_ms=search,
                read_ms=read,
                verified_pair_ms=verified,
            )
            self.fleet.drain(vault)

    def warm(self, vault, clients, samples=100):
        probes = self.probes[vault]
        indices = [n * (len(probes) - 1) // 11 for n in range(12)]
        unique = [(probes[i].query, [self._pair(vault, i)[0]]) for i in indices]
        oracle = {probe.body for probe in probes}
        broad = []
        for term in ("revision", "synthetic", "topic", "note"):
            ids = self.fleet.request("u1", vault, "search", term)
            require(
                len(set(ids)) == len(ids) >= 2, "expected multiple distinct matches"
            )
            for note in ids:
                raw = self.fleet.request("u1", vault, "read", note)
                require(
                    raw in oracle and term.encode() in raw.lower(),
                    "unexpected broad match",
                )
            broad.append((term, ids))

        def measure(i):
            self.check()
            index = i % len(unique)
            query, expected = broad[(i // 4) % 4] if i % 4 == 3 else unique[index]
            start = time.monotonic()
            hits = self.fleet.request("u1", vault, "search", query)
            require(hits == expected, "unexpected ordered matches")
            searched = duration(start)
            start = time.monotonic()
            body = self.fleet.request("u1", vault, "read", unique[index][1][0])
            require(body == probes[indices[index]].body, "unexpected warm body")
            return searched, duration(start)

        with ThreadPoolExecutor(clients) as pool:
            list(pool.map(measure, range(8)))
            pairs = list(pool.map(measure, range(samples)))
        for name, times in zip(
            ("search", "read"), zip(*pairs, strict=True), strict=True
        ):
            self.emit(
                "warm",
                operation=name,
                notes=len(probes),
                clients=clients,
                n=len(times),
                median_ms=statistics.median(times),
                p95_ms=sorted(times)[math.ceil(len(times) * 0.95) - 1],
                ms=times,
            )

    def isolation(self):
        a, b = list(self.probes)[:2]
        try:
            self._pair(b, 0, "u2")
        except PermissionError:
            pass
        else:
            raise RuntimeError("unauthorized activation")
        with ThreadPoolExecutor(4) as pool:
            pairs = list(pool.map(lambda u: self._pair(a, 0, u), ("u1", "u2") * 2))
        require(len({p[0] for p in pairs}) == 1, "duplicate active readers")
        start = time.monotonic()
        self.fleet.revoke("u2")
        try:
            self.fleet.request("u2", a, "read", pairs[0][0])
        except PermissionError:
            self.emit("driver_revocation", denied_after_ms=duration(start))
        else:
            raise RuntimeError("revoked access")
        self._pair(a, 0)
        self.fleet.drain(a)

    def scaling(self, direct):
        self.set_floor(1)
        active = []
        for vault in self.probes:
            self._pair(vault, 0)
            active.append(vault)
            hosts = self.backend.hosts()
            require(len(hosts) <= 2, "unexpected extra host")
            if len(hosts) == 2:
                break
        require(len(hosts) == 2, "burst never exercised scale-out")
        self.emit("expanded", readers=len(active), hosts=len(hosts))
        keep = active.pop(0)
        for other in active:
            self.fleet.drain(other)
            self._pair(keep, 0)
        self._hosts(1)
        old_note = self._pair(keep, 0)[0]
        lease = self.fleet.leases[keep]
        generation = lease.generation
        self.fleet.inject_loss(keep, direct)
        try:
            self.fleet.request("u1", keep, "read", old_note)
        except LookupError:
            pass
        else:
            raise RuntimeError("lost reader accepted stale handle")
        new_note, _, _, elapsed = self._pair(keep, 0)
        require(
            lease.generation > generation and old_note != new_note,
            "reader did not rotate after loss",
        )
        self.emit("recovery", loss="host" if direct else "task", recovery_ms=elapsed)
        self.fleet.drain(keep)
        self._hosts(1)
