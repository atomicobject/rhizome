#!/usr/bin/env python3
"""Time the round trips a person or agent waits on, against a disposable vault copy.

Usage: roundtrip.py --bin bin/darwin/rzm --vault SRC [--ref OLD_BIN] [--runs N]

SRC must be a throwaway indexed vault with embeddings disabled. Each build gets
its own copy-on-write clone, and builds alternate within a run so both see the
same machine noise. Prints medians and ranges; any failed request aborts.
"""
import argparse
import fcntl
import http.client
import itertools
import json
import os
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path


class Server:
    def __init__(self, binary, vault, env):
        self.log = open(vault.parent / "serve.log", "ab")
        self.t0 = time.perf_counter()
        self.proc = subprocess.Popen(
            [binary, "serve", "--port", "0", "--reuse-discovery-port=false", "--vault", str(vault)],
            cwd=vault, env=env, stdout=self.log, stderr=self.log, start_new_session=True)
        try:
            self.find_port(vault / ".rhizome/runtime.json")
        except BaseException:
            self.stop()  # the caller has no server to stop yet
            raise

    def find_port(self, runtime):
        while True:
            if self.proc.poll() is not None:
                sys.exit(f"serve exited: see {self.log.name}")
            try:
                record = json.loads(runtime.read_text())
                if record.get("pid") == self.proc.pid:
                    self.port = int(re.search(r"127\.0\.0\.1:(\d+)", json.dumps(record)).group(1))
                    break
            except (OSError, ValueError, AttributeError):
                pass
            if time.perf_counter() - self.t0 > 60:
                sys.exit("serve never published its address")
            time.sleep(0.005)

    def call(self, method, path, body=None, ok=(200,)):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=60)
        payload = json.dumps(body) if body is not None else None
        headers = {"Content-Type": "application/json", "Origin": f"http://127.0.0.1:{self.port}"}
        started = time.perf_counter()
        conn.request(method, path, payload, headers)
        response = conn.getresponse()
        data = response.read()
        elapsed = (time.perf_counter() - started) * 1000
        conn.close()
        if ok and response.status not in ok:
            sys.exit(f"{method} {path}: {response.status} {data[:400]!r}")
        return elapsed, response.status, data

    def query(self, text, ok=(200,)):
        elapsed, status, data = self.call("POST", "/api/v1/graphql", {"query": text}, ok)
        parsed = json.loads(data) if status == 200 else {}
        if parsed.get("errors"):
            sys.exit(f"graphql: {parsed['errors'][:1]}")
        return elapsed, status, parsed

    def wait_ready(self, send):
        """Retry while the server starts, and give up on any other answer or after a minute."""
        while (status := send()[1]) != 200:
            if status not in (409, 503) or time.perf_counter() - self.t0 > 60:
                sys.exit(f"serve is not ready: HTTP {status}, see {self.log.name}")
            time.sleep(0.01)

    def stop(self):
        for sig in (signal.SIGTERM, signal.SIGKILL):
            if self.proc.poll() is None:
                os.killpg(self.proc.pid, sig)
            try:
                return self.proc.wait(timeout=30)
            except subprocess.TimeoutExpired:
                pass
        sys.exit(f"serve {self.proc.pid} did not stop")


PROBES = itertools.count()  # every save writes text no earlier save wrote


def check_vault(vault):
    """Refuse a vault whose clones would share an index or send text to an embedding provider."""
    for config in (vault / ".rhizome").glob("config*.y*ml"):
        if "indexPath" in config.read_text():
            sys.exit(f"refusing: {config.name} sets indexPath, so clones could share one index")
    text = (vault / ".rhizome/config.yml").read_text()
    for kind in ("note", "code"):
        if not re.search(rf"^{kind}Embeddings:\n +enabled: false$", text, re.M) or text.count(f"{kind}Embeddings") != 1:
            sys.exit(f"refusing: config.yml must have '{kind}Embeddings:' followed by '  enabled: false'")


def cli(binary, args, vault, env, stdin=None, codes=(0,)):
    started = time.perf_counter()
    done = subprocess.run([binary, *args], cwd=vault, env=env, input=stdin, capture_output=True, text=True, timeout=120)
    if done.returncode not in codes:
        sys.exit(f"{args}: exit {done.returncode}\n{done.stdout[-300:]}{done.stderr[-600:]}")
    return (time.perf_counter() - started) * 1000


def measure(binary, vault, env, runs, samples):
    def note(name, value):
        samples.setdefault(name, []).append(value)

    server = Server(binary, vault, env)
    try:
        note("start: address published", (time.perf_counter() - server.t0) * 1000)
        types = "/api/v1/ontology/types"
        server.wait_ready(lambda: server.call("GET", types, ok=None))
        rows = json.loads(server.call("GET", types)[2])
        name = max((r for r in rows if r["role"] == "note"), key=lambda r: r["count"])["name"]
        root = name[0].lower() + name[1:]
        listing = "{ %s(first: 50) { path title } }" % root
        server.wait_ready(lambda: server.query(listing, ok=None))
        note("start: first typed query answered", (time.perf_counter() - server.t0) * 1000)
        reads = {"GET " + p: ("GET", "/api/v1/" + p) for p in (
            "ontology/shape", "ontology/types", "ontology/summary", "files/tree", "graphs/folders", "views")}
        for i in range(runs):
            for label, args in reads.items():
                note(label, server.call(*args)[0])
            # A fresh page size each time keeps the response cache out of the sample.
            note("graphql: page of 50", server.query("{ %s(first: %d) { path title } }" % (root, 50 + i))[0])

        # The first save creates the note. The next one queues behind the work that create started.
        target = vault / f"Perf Roundtrip Probe {next(PROBES)}.md"
        for i in range(runs + 1):
            save = "new note" if i == 0 else "first edit after it" if i == 1 else "later edit"
            word = f"probe{next(PROBES)}x{os.getpid()}"
            started = time.perf_counter()
            target.write_text(f"# {word}\n\nProbe body.\n")
            title = '{ note(path: "%s") { title } }' % target.name
            search = "/api/v1/search/notes?q=" + word
            # Read parsed results, not raw bodies: responses echo the query.
            seen = {
                "query": lambda: (server.query(title, ok=(200, 503))[2].get("data", {}).get("note") or {}).get("title") == word,
                "title search": lambda: json.loads(server.call("GET", search, ok=(200, 503))[2]).get("matches"),
            }
            while seen:
                for surface in [k for k, visible in seen.items() if visible()]:
                    note(f"{save}: in {surface}", (time.perf_counter() - started) * 1000)
                    del seen[surface]
                if time.perf_counter() - started > 20:
                    sys.exit(f"file save never became visible in {list(seen)}")
                time.sleep(0.005)
        # The Done button: toggle one checkbox record, then read it back through a query.
        checkboxes = "{ actionItem(first: 500) { done ref { ref notePath nodeId } } }"
        items = server.query(checkboxes)[2]["data"]["actionItem"] if any(r["name"] == "ActionItem" and r["count"] for r in rows) else []
        for i in range(runs if items else 0):
            item = items[0]["ref"]
            value = str(str(items[0]["done"]).lower() != "true").lower() if i % 2 == 0 else str(items[0]["done"]).lower()
            op = {"kind": "setField", "path": item["notePath"], "nodeId": item["nodeId"], "field": "done", "value": value}
            started = time.perf_counter()
            note("done button: request", server.call("POST", "/api/v1/edits", {"ops": [op]})[0])
            while True:
                seen = server.query(checkboxes, ok=(200, 503))[2].get("data", {}).get("actionItem", [])
                if any(r["ref"]["ref"] == item["ref"] and str(r["done"]).lower() == value for r in seen):
                    break
                if time.perf_counter() - started > 40:
                    sys.exit("done edit never became visible")
            note("done button: visible in queries", (time.perf_counter() - started) * 1000)
        for _ in range(runs):
            note("code execute: return 1", cli(binary, ["agent", "code", "execute"], vault, env, "return 1;"))
            note("code execute: 1 ontology query", cli(binary, ["agent", "code", "execute"], vault, env,
                 "return await rzm.ontologyQuery({query: '%s'});" % listing))
            note("cli: validate", cli(binary, ["validate"], vault, env, codes=(0, 1)))
    finally:
        server.stop()


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--bin", required=True)
    ap.add_argument("--ref")
    ap.add_argument("--vault", required=True, type=Path)
    ap.add_argument("--runs", type=int, default=5)
    a = ap.parse_args()
    a.vault = a.vault.resolve()  # cp -R would copy a symlink, and both builds would edit the original
    check_vault(a.vault)
    # One timing run at a time per machine; `lockf /tmp/rzm-bench.lock CMD` joins the same queue.
    lock = os.open("/tmp/rzm-bench.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    fcntl.flock(lock, fcntl.LOCK_EX)
    builds = {"new": a.bin} | ({"ref": a.ref} if a.ref else {})
    work = Path(tempfile.mkdtemp(prefix="rzm-roundtrip-"))
    env = {k: v for k, v in os.environ.items() if not re.search(r"KEY|TOKEN|SECRET", k)}
    env["HOME"] = str(work / "home")
    env["RZM_SKIP_REPO_DELEGATE"] = "1"  # else a vault inside this repository runs its own build
    (work / "home").mkdir()
    results = {}
    try:
        for label in builds:
            (work / label).mkdir()
            subprocess.run(["cp", "-Rc", str(a.vault), str(work / label / "vault")], check=True)
        for _ in range(2):
            for label, binary in builds.items():
                measure(str(Path(binary).resolve()), work / label / "vault", env, a.runs, results.setdefault(label, {}))
    finally:
        shutil.rmtree(work, ignore_errors=True)
    for name in results["new"]:
        line = f"{name:36}"
        for label in builds:
            xs = results[label][name]
            line += f"  {label} {statistics.median(xs):8.1f} ms [{min(xs):.0f}-{max(xs):.0f}] n={len(xs)}"
        print(line)


if __name__ == "__main__":
    main()
