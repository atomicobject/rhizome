# /// script
# requires-python = ">=3.11"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""Run with uv run measure.py /path/to/before/rzm /path/to/after/rzm."""

import argparse
import json
import os
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

import tiktoken


def command(exe, root, *args):
    return subprocess.run(
        [exe, *args],
        cwd=root,
        check=True,
        capture_output=True,
        timeout=90,
        env={**os.environ, "NO_COLOR": "1"},
    ).stdout


def prepare(exe, root):
    command(
        exe,
        root,
        "init",
        "--workflow",
        "none",
        "--agents",
        "shared",
        "--search",
        "off",
        "--json",
    )
    with (root / ".rhizome/config.yml").open("a") as f:
        f.write("\nruntime:\n  autostart: false\n")
    for folder in [".rhizome/ontology", "approvals", "shipments"]:
        (root / folder).mkdir(exist_ok=True, parents=True)
    (root / ".rhizome/ontology/dispatch.graphql").write_text("""
type ShippingRelease @node(paths:["approvals/*.md"]) {
  name: String!
  outgoing: [Dispatch!] @reverse(field:"approval")
}
type Dispatch @node(paths:["shipments/*.md"]) {
  name: String!
  approval: [ShippingRelease!] @link(source:"approval")
}
""")
    for key in ("East", "West"):
        (root / f"approvals/{key}.md").write_text(
            f"---\ntype: ShippingRelease\nname: {key}\n---\n# {key}\n"
        )
    for i in range(1, 25):
        keys = ["East", "West"] if i in (9, 18) else ["East"] if i % 3 else ["West"]
        links = json.dumps([f"approvals/{key}.md" for key in keys])
        (root / f"shipments/Box-{i:02}.md").write_text(
            f"---\ntype: Dispatch\nname: Box-{i:02}\napproval: {links}\n---\n# Box-{i:02}\n"
        )
    command(exe, root, "index")


READ = """
const q = await rzm.ontologyQuery({query:'{dispatch(first:32){title path approval(first:4){title}}}'})
if (!q.ok || q.payload.errors?.length || q.payload.extensions?.typedRoots?.dispatch?.status !== 'complete') throw Error(JSON.stringify(q))
return q.payload.data.dispatch.map(r => ({shipment:r.title, sourcePath:r.path, approvals:r.approval.map(a=>a.title).sort().join(',')}))
"""


def measure(before, after, rounds):
    encodings = [tiktoken.get_encoding(x) for x in ("o200k_base", "cl100k_base")]

    def size(content):
        return {
            "bytes": len(content),
            **{e.name: len(e.encode_ordinary(content.decode())) for e in encodings},
        }

    with tempfile.TemporaryDirectory() as scratch:
        paths = {}
        for key, exe in zip(("before", "after"), (before, after)):
            root = Path(scratch) / key
            root.mkdir()
            prepare(exe, root)
            paths[key] = (exe, root)

        def execute(key, *opts):
            return command(
                *paths[key],
                "agent",
                "code",
                "execute",
                "--inline",
                *opts,
                "--code",
                READ,
            )

        original = execute("before")
        expected = json.loads(original)
        assert len(expected["result"]) == 24 and expected["ok"]
        actual = execute("after")
        assert json.loads(actual) == expected
        table = execute("after", "--table")
        payload = json.loads(table)["result"]
        assert payload["format"] == "table"
        assert [
            dict(zip(payload["columns"], row, strict=True)) for row in payload["rows"]
        ] == expected["result"]
        metrics = {"read": size(actual), "table": size(table)}
        for name, args in {
            "inventory": ["code", "surface"],
            "operations": ["code", "surface", "--about", "ontologyQuerySchema"],
            "schema": ["ontology-query-schema"],
            "fragment": [
                "ontology-query-schema",
                "--type",
                "ShippingRelease",
                "--depth",
                "1",
            ],
            "map": ["ontology-query-schema", "--map", "--type", "ShippingRelease"],
            "about": ["ontology-query-schema", "--map", "--about", "release"],
            "directory": ["ontology-query-schema", "--map"],
        }.items():
            metrics[name] = size(command(*paths["after"], "agent", *args))
        for name, selection in {
            "edges": "edges{direction relation targetType target{ref}}",
            "groups": "groups{direction relation targetType count sample{ref}}",
        }.items():
            query = (
                '{node(ref:"approvals/East.md"){neighborhood(direction:INBOUND,first:32){truncated '
                + selection
                + "}}}"
            )
            js = (
                "return (await rzm.ontologyQuery({query:"
                + json.dumps(query)
                + "})).payload"
            )
            packet = command(
                *paths["after"], "agent", "code", "execute", "--inline", "--code", js
            )
            neighborhood = json.loads(packet)["result"]["data"]["node"]["neighborhood"]
            assert not neighborhood["truncated"]
            if name == "edges":
                assert len(neighborhood["edges"]) == 18
            else:
                assert (
                    len(neighborhood["groups"]) == 1
                    and neighborhood["groups"][0]["count"] == 18
                )
            metrics[name] = size(packet)
        timings = {key: [] for key in paths}
        for i in range(rounds):
            for key in reversed(paths) if i % 2 else paths:
                t = time.perf_counter_ns()
                result = execute(key)
                timings[key].append((time.perf_counter_ns() - t) / 1e6)
                assert json.loads(result) == expected
        metrics["ordinaryReadMs"] = {
            k: {
                "n": len(v),
                "median": statistics.median(v),
                "p90": statistics.quantiles(v, n=10)[8],
                "samples": v,
            }
            for k, v in timings.items()
        }
        return metrics


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("before", type=Path)
    parser.add_argument("after", type=Path)
    parser.add_argument("--rounds", type=int, default=30)
    args = parser.parse_args()
    print(
        json.dumps(
            measure(args.before.resolve(), args.after.resolve(), args.rounds), indent=2
        )
    )
