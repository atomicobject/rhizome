# /// script
# requires-python = ">=3.11"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""A disposable experiment. Run uv run lab.py /absolute/path/to/rzm-cli."""

import argparse
import json
import os
import subprocess
import tempfile
from pathlib import Path

import tiktoken

encodings = [tiktoken.get_encoding(name) for name in ("o200k_base", "cl100k_base")]


def dump(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":"), allow_nan=False)


def cost(s):
    return [len(enc.encode_ordinary(s)) for enc in encodings]


def ledger():
    # Fictional records. The same labels refer to different scopes and effective dates.
    facts = [
        (
            "R31",
            "Kite",
            "funds",
            "active",
            "2026-04-01",
            None,
            "Pilot approved through $480. Further spend needs written consent.",
        ),
        (
            "R08",
            "Kite",
            "launch",
            "active",
            "2026-04-01",
            None,
            "Rehearsal only. Live shipping needs Omar’s signed release for this revision.",
        ),
        (
            "R50",
            "Kite",
            "control",
            "active",
            "2026-04-03",
            None,
            "Preserve order IDs. Hold ambiguous matches for manual review.",
        ),
        (
            "R44",
            "Kite",
            "control",
            "active",
            "2026-04-02",
            None,
            "First import must be silent. Repeating it must create no duplicate orders.",
        ),
        (
            "R40",
            "Kite",
            "control",
            "active",
            "2026-04-03",
            None,
            "Never transfer rehearsal customer records to live.",
        ),
        (
            "R41",
            "Kite",
            "control",
            "active",
            "2026-04-04",
            None,
            "Check continuity with a controlled copy containing known links.",
        ),
        (
            "R06",
            "Kite",
            "launch",
            "superseded",
            "2026-03-15",
            None,
            "Approve deployment as soon as the pilot passes.",
        ),
        ("R22", "Kite", "funds", "proposed", "2026-04-04", None, "Increase the cap to $1,000."),
        (
            "R12",
            "Kite",
            "control",
            "active",
            "2026-03-01",
            "2026-03-31",
            "Discard all old order identifiers.",
        ),
        ("R15", "Kite", "control", "active", "2026-04-20", None, "Use a second reviewer for held records."),
        (
            "R72",
            "Kite",
            "launch",
            "proposed",
            "2026-04-02",
            None,
            "Treat the rehearsal sign-off as live approval.",
        ),
        ("R99", "Kite", "funds", "superseded", "2026-03-02", None, "Stop at $300."),
    ]
    for j, name in enumerate(["Kite West", "Kite 2", "Kite", "Lark"]):
        for k, (topic, body) in enumerate(
            [
                ("control", "Copy staging IDs after approval."),
                ("funds", "Spending up to $700 is authorized for the pilot."),
                ("launch", "Switch to live shipping after the dry run."),
            ]
        ):
            facts.append(
                (f"W{j}{k}", name, topic, "active" if j != 2 else "proposed", "2026-03-25", None, body)
            )
    return [
        {
            "id": key,
            "kind": "decision",
            "optionGroup": scope,
            "subkind": topic,
            "status": status,
            "validFrom": start,
            "validUntil": end,
            "headline": head,
            "provenance": {"source": "minutes", "locator": f"L{i}"},
        }
        for i, (key, scope, topic, status, start, end, head) in enumerate(facts, 1)
    ]


def encode_rows(rows, style):
    cols = list(rows[0])
    assert all(list(row) == cols for row in rows)
    cells = [[row[k] for k in cols] for row in rows]
    if style == "columns":
        packed = {"columns": cols, "rows": cells}
        decoded = [dict(zip(cols, r, strict=True)) for r in json.loads(dump(packed))["rows"]]
        assert decoded == rows
        return packed

    # Cells use JSON escaping. Bare strings omit quotes only when unambiguous.
    def cell(x):
        if (
            isinstance(x, str)
            and x
            and x[0] not in '"[{-0123456789'
            and x not in ("true", "false", "null")
            and not any(c in x for c in "\t\r\n\\")
            and x == x.strip()
        ):
            return x
        return dump(x)

    def value(s):
        return json.loads(s) if s[0] in '"[{-0123456789' or s in ("true", "false", "null") else s

    lines = ["\t".join(cell(x) for x in row) for row in [cols] + cells]
    decoded = [[value(c) for c in line.split("\t")] for line in "\n".join(lines).split("\n")]
    assert [dict(zip(decoded[0], r, strict=True)) for r in decoded[1:]] == rows
    return "\n".join(lines)


def formats(rows, meta):
    obj = dump({"meta": meta, "items": rows})
    cols = dump({"meta": meta, **encode_rows(rows, "columns")})
    tab = (
        dump(
            {"meta": meta, "format": "tab separated, header first, JSON for nonstrings and escaped strings"}
        )
        + "\n"
        + encode_rows(rows, "tabs")
    )
    return {"objects": obj, "columns": cols, "tabs": tab}


def measure(rows, meta):
    values = formats(rows, meta)
    assert json.loads(values["objects"]) == {"meta": meta, "items": rows}
    cols = json.loads(values["columns"])
    assert (
        cols["meta"] == meta and [dict(zip(cols["columns"], r, strict=True)) for r in cols["rows"]] == rows
    )
    assert json.loads(values["tabs"].split("\n", 1)[0])["meta"] == meta
    counts = {k: cost(v) for k, v in values.items()}
    eligible = [
        k for k in ("columns", "tabs") if all(5 * a <= 4 * b for a, b in zip(counts[k], counts["objects"]))
    ]
    return {"tokens": counts, "sizeChoice": min(eligible, key=lambda k: counts[k][0], default="objects")}


def syntax(query, js, fields):
    # The three exact-filter spellings below have one semantics. No additional server.
    fragment = js("return await rzm.ontologyQuerySchema(input)", {"type": "KbClaim"})
    assert fragment["ok"] and not fragment["payload"].get("truncated")
    root = fragment["payload"]["roots"][0]["name"]
    schema = query('{ontology{type(name:"KbClaim"){fields{name capability{indexedFilterOps}}}}}')
    caps = {
        f["name"]: f["capability"]["indexedFilterOps"] for f in schema["data"]["ontology"]["type"]["fields"]
    }
    assert root == "kbClaim"

    def lower(request):
        assert set(request) == {"from", "where", "first", "select"}
        assert request["from"] == root and 0 < request["first"] <= 50
        assert set(request["select"].split()).issubset(caps)
        assert all("eq" in caps[k] for k in request["where"])
        filters = ",".join(
            "{field:" + dump(k) + ",value:" + dump(v) + "}" for k, v in request["where"].items()
        )
        return (
            "{"
            + root
            + "(first:"
            + str(request["first"])
            + ",filters:["
            + filters
            + "]){"
            + request["select"]
            + "}}"
        )

    def parse(s):
        # Deliberately narrow grammar, for exact equality on strings. No shorthand for joins.
        prefix, select = s.split(" -> ", 1)
        typ, n, tail = prefix.split(" ", 2)
        conditions = {}
        while tail:
            k, tail = tail.split("=", 1)
            v, end = json.JSONDecoder().raw_decode(tail)
            assert isinstance(v, str) and k not in conditions
            conditions[k] = v
            tail = tail[end:].lstrip()
        return {"from": typ, "first": int(n), "where": conditions, "select": select}

    def compose(where, first, select):
        return {"from": root, "first": first, "where": where, "select": select}

    short_help = 'Read one typed root: ROOT LIMIT field="value" [field="value" ...] -> field field ... . Values are JSON strings. Conditions are indexed equality, combined with AND. For all other expressions use GraphQL.'
    object_help = "Use {from,first,where,select}. where is an object of indexed equality conditions joined by AND. select is a space-separated field list. Otherwise use GraphQL."
    output = {"extraTeaching": {"line": cost(short_help), "object": cost(object_help)}, "examples": {}}
    for name, req, expected in [
        ("lookup", compose({"kbId": "R31"}, 2, "kbId headline status"), 1),
        ("scope", compose({"optionGroup": "Kite", "status": "active"}, 50, fields), 8),
        ("adjacent", compose({"optionGroup": "Kite West", "status": "active"}, 50, fields), 3),
    ]:
        line = (
            root
            + " "
            + str(req["first"])
            + " "
            + " ".join(k + "=" + dump(v) for k, v in req["where"].items())
            + " -> "
            + req["select"]
        )
        body = dump(req)
        gql = lower(req)
        assert parse(line) == json.loads(body) == req
        assert lower(parse(line)) == lower(json.loads(body)) == gql
        base = query(gql)
        assert base == query(lower(parse(line))) == query(lower(json.loads(body)))
        assert base["extensions"]["typedRoots"][root]["status"] == "complete"
        rows = base["data"][root]
        assert len(rows) == expected
        if name == "scope":
            original = req
            assert {r["kbId"] for r in rows} == {"R08", "R12", "R15", "R31", "R40", "R41", "R44", "R50"}
        output["examples"][name] = {
            k: {"body": v, "tokens": cost(v)}
            for k, v in {"graphql": gql, "object": body, "line": line}.items()
        }
    # A prepared GraphQL query is the fair control for a repeated intent.
    doc = (
        'query($group:String!){kbClaim(first:50,filters:[{field:"optionGroup",value:$group},{field:"status",value:"active"}]){'
        + fields
        + "}}"
    )
    params = {"group": "Kite West"}
    repeat = js("return await rzm.ontologyQuery(input)", {"query": doc, "variables": params})
    assert repeat["ok"] and repeat["payload"] == base
    patch = {"where": {"optionGroup": "Kite West"}}
    changed = {**original, "where": {**original["where"], **patch["where"]}}
    assert changed == req and lower(changed) == gql
    output["repeat"] = {
        "preparedDocument": cost(doc),
        "variables": cost(dump(params)),
        "edit": cost(dump(patch)),
    }
    return output


def cli(binary, root, *args, stdin=None):
    p = subprocess.run(
        [binary, *args],
        cwd=root,
        text=True,
        capture_output=True,
        check=False,
        input=stdin,
        env={**os.environ, "RZM_SKIP_REPO_DELEGATE": "1"},
        timeout=90,
    )
    if p.returncode:
        raise RuntimeError((args, p.stdout[-800:], p.stderr[-800:]))
    return p.stdout


def mapping(binary):
    """Change only the installed ontology and fixture notes, never the map generator."""
    with tempfile.TemporaryDirectory(prefix="rzm-shipping-") as work:
        root = Path(work)

        def call(*args, **kw):
            return cli(binary, root, *args, **kw)

        def query(text):
            res = json.loads(
                call(
                    "agent",
                    "code",
                    "execute",
                    "--inline",
                    "--input",
                    dump({"query": text}),
                    stdin="return await rzm.ontologyQuery(input)",
                )
            )
            assert res["ok"] and res["result"]["ok"] and not res["result"]["payload"].get("errors"), res
            return res["result"]["payload"]

        def project():
            schema = query(
                "{ontology{schemaHash types(first:40){name fields{name type kind list capability{targetType indexedFilterOps}}}}}"
            )["data"]["ontology"]
            assert len(schema["types"]) < 40
            routes = []
            for t in schema["types"]:
                frag = json.loads(call("agent", "ontology-query-schema", "--type", t["name"]))
                assert frag["schemaHash"] == schema["schemaHash"] and len(frag["roots"]) == 1
                endpoint = frag["roots"][0]["name"]
                for f in t["fields"]:
                    if f["kind"] not in ("link", "reverse"):
                        continue
                    # The reverse field has a declared output type but no filter target.
                    target = f["capability"]["targetType"] or f["type"]
                    q = "{" + endpoint + "(first:5){title " + f["name"] + "(first:5){title}}}"
                    reply = query(q)
                    assert reply["extensions"]["typedRoots"][endpoint]["status"] == "complete"
                    routes.append(
                        {
                            "from": t["name"],
                            "via": f["name"],
                            "kind": f["kind"],
                            "to": target,
                            "query": q,
                            "sample": reply["data"][endpoint],
                        }
                    )
            return schema["schemaHash"], routes

        try:
            call("init", "--workflow", "none", "--agents", "shared", "--search", "off", "--json")
            for folder in (".rhizome/ontology", "approvals", "shipments"):
                (root / folder).mkdir(exist_ok=True, parents=True)
            (root / "approvals/release.md").write_text("---\ntype: ShippingRelease\nname: QA\n---\n# QA\n")
            sdl = root / ".rhizome/ontology/dispatch.graphql"
            sdl.write_text('type ShippingRelease @node(paths:["approvals/*.md"]){name:String!}\n')
            call("index")
            before, empty = project()
            assert empty == []
            sdl.write_text("""type ShippingRelease @node(paths:["approvals/*.md"]) {
  name: String!
  outgoing: [Dispatch!] @reverse(field:"approval")
}
type Dispatch @node(paths:["shipments/*.md"]) {
  name: String!
  approval: [ShippingRelease!] @link(source:"approval")
}
""")
            (root / "shipments/kite.md").write_text(
                '---\ntype: Dispatch\nname: Kite\napproval: ["approvals/release.md"]\n---\n# Kite\n'
            )
            call("index")
            after, added = project()
            assert after != before and len(added) == 2
            for row in added:
                assert len(row["sample"]) == 1 and len(row["sample"][0][row["via"]]) == 1
            # Remove the reverse field and require the generated example to vanish.
            sdl.write_text(
                sdl.read_text().replace('  outgoing: [Dispatch!] @reverse(field:"approval")\n', "")
            )
            call("index")
            last, reduced = project()
            assert last != after and [x["via"] for x in reduced] == ["approval"]
            return {"revisionChanged": True, "before": empty, "added": added, "afterRemoval": reduced}
        finally:
            call("stop")


def reading(root, query, js, rows):
    """Signals for routing. Timings, shell startup and hidden I/O are outside this token count."""
    fname = "model/decisions.yaml"
    raw_path = "sources/_raw/minutes.txt"
    raw = (root / raw_path).read_text()
    short = (root / "sources/minutes.md").read_text()
    full = (root / fname).read_text()
    summary = query('{source(path:"sources/minutes.md",first:2){kbId path content}}')
    assert summary["data"]["source"][0]["content"] == short
    assert rows[0]["headline"] not in short
    # Internal single-product fixture with known locator. Require identical wording.
    program = (root / ".rhizome/modules/kb/scripts/reads/passages.js").read_text()
    cite = js(program, {"ids": ["R31"], "around": 0})
    assert not cite["notInScope"] and len(cite["passages"]) == 1
    quote = cite["passages"][0]
    assert quote["at"] == raw_path + ":1" and quote["text"] == raw.splitlines()[0]
    assert quote["text"] != rows[0]["headline"]
    # One exact-lookup question. Same display across the query and local projection.
    selection = '{kbClaim(first:50,filters:[{field:"optionGroup",value:"Kite"},{field:"status",value:"active"}]){kbId validFrom validUntil headline passageLocator}}'
    fetched = query(selection)
    assert fetched["extensions"]["typedRoots"]["kbClaim"]["status"] == "complete"
    facts = sorted(fetched["data"]["kbClaim"], key=lambda r: r["kbId"])
    # This fixture writes one JSON-compatible YAML mapping per line. This reader would
    # not work for arbitrary YAML. It is an intentionally favorable file control.
    lines = full.splitlines()[1:]
    parsed = [json.loads(line.removeprefix("  - ")) for line in lines]
    exact = [r for r in parsed if r["optionGroup"] == "Kite" and r["status"] == "active"]
    local = sorted(
        [
            {
                "kbId": r["id"],
                "validFrom": r["validFrom"],
                "validUntil": r["validUntil"],
                "headline": r["headline"],
                "passageLocator": r["provenance"]["locator"],
            }
            for r in exact
        ],
        key=lambda r: r["kbId"],
    )
    assert len(local) == 8 and local == facts
    direct = [line for line in lines if '"optionGroup":"Kite"' in line and '"status":"active"' in line]
    assert [json.loads(s[4:]) for s in direct] == exact

    # A date predicate changes which conditions apply. Enforce that selection before
    # testing a draft's references. No prose meaning is inferred.
    def effective(day):
        return {
            r["kbId"]: r["passageLocator"]
            for r in facts
            if r["validFrom"] <= day and (r["validUntil"] is None or day <= r["validUntil"])
        }

    april = effective("2026-04-07")
    assert april == {"R31": "L1", "R08": "L2", "R50": "L3", "R44": "L4", "R40": "L5", "R41": "L6"}
    drafted = {"R31", "R08", "R50", "R44", "R40", "R12"}
    missed = sorted(april.keys() - drafted)
    outdated = sorted(drafted - april.keys())
    assert missed == ["R41"] and outdated == ["R12"]
    later = effective("2026-04-21")
    assert later.keys() - april.keys() == {"R15"}
    return {
        "tokens": {
            "shortNoteText": cost(short),
            "shortNoteInQueryPayload": cost(dump(summary)),
            "wholeLedgerFile": cost(full),
            "twoLiteralFilters": cost("\n".join(direct)),
            "queryPayload": cost(dump(fetched)),
            "identicalSelectionFromEither": cost(dump(facts)),
            "rawSource": cost(raw),
            "singleLineWithLocator": cost(quote["at"] + " " + quote["text"]),
            "passageReader": cost(dump(cite)),
        },
        "scope": {
            "activeRows": len(facts),
            "asOfApril7": april,
            "missed": missed,
            "inapplicable": outdated,
            "addedApril21": sorted(later.keys() - april.keys()),
        },
        "excerpt": quote,
    }


def run(binary, out):
    with tempfile.TemporaryDirectory(prefix="rzm-claims-") as work:
        root = Path(work)

        def call(*args, **kw):
            return cli(binary, root, *args, **kw)

        def js(program, params):
            envelope = json.loads(
                call("agent", "code", "execute", "--inline", "--input", dump(params), stdin=program)
            )
            assert envelope["ok"], envelope
            return envelope["result"]

        def query(q):
            result = js("return await rzm.ontologyQuery({query:input})", q)
            assert result["ok"] and not result["payload"].get("errors"), result
            return result["payload"]

        try:
            call(
                "init",
                "--workflow",
                "none",
                "--addons",
                "kb",
                "--agents",
                "shared",
                "--search",
                "off",
                "--json",
            )
            call("init", "--check", "--json")

            def write(path, body):
                file = root / path
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_text(body)

            rows = ledger()
            write("sources/minutes.md", "---\nid: src-1\npath: sources/_raw/minutes.txt\n---\nMinutes\n")
            write(
                "sources/_raw/minutes.txt",
                "".join(
                    (
                        r["headline"]
                        if r["id"] != "R31"
                        else "The pilot may spend up to $480. Get written consent for anything beyond that."
                    )
                    + "\n"
                    for r in rows
                ),
            )
            write("model/decisions.yaml", "claims:\n" + "".join("  - " + dump(r) + "\n" for r in rows))
            call("index")
            fields = "kbId optionGroup subkind status validFrom validUntil headline provenanceSource passageLocator"
            result = query("{items:kbClaim(first:50){" + fields + "}}")
            items = sorted(result["data"]["items"], key=lambda row: row["kbId"])
            assert len(items) == len(rows) == 24
            for r in items:
                orig = next(f for f in rows if f["id"] == r["kbId"])
                assert (
                    r["headline"] == orig["headline"]
                    and r["passageLocator"] == orig["provenance"]["locator"]
                )
                assert r["provenanceSource"] == "minutes"
                assert all(
                    r[k] == orig[k] for k in ("status", "optionGroup", "subkind", "validFrom", "validUntil")
                )
            meta = result["extensions"]["typedRoots"]["items"]
            assert meta["status"] == "complete"
            measured = {"ledger": measure(items, meta)}
            if out:
                out.mkdir(parents=True, exist_ok=False)
                for style, body in formats(items, meta).items():
                    (out / (style + ".txt")).write_text(body + "\n")
            for name, selection in {
                "one": 'kbClaim(first:2,filters:[{field:"kbId",value:"R08"}]){' + fields + "}",
                "firstPage": "kbClaim(first:6){kbId status headline}",
                "narrow": "kbClaim(first:50){kbId status headline}",
                "nested": "kbClaim(first:6){kbId headline ref{ref} neighborhood(first:2){truncated nodes{title}}}",
            }.items():
                fetched = query("{items:" + selection + "}")
                measured[name] = measure(
                    fetched["data"]["items"], fetched["extensions"]["typedRoots"]["items"]
                )
            return {
                "reading": reading(root, query, js, rows),
                "syntax": syntax(query, js, fields),
                "build": call("version").strip(),
                "encodings": [x.name for x in encodings],
                "results": measured,
            }
        finally:
            call("stop")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("cli", type=Path)
    parser.add_argument("--packets", type=Path)
    opts = parser.parse_args()
    # Delimiters and JSON-looking strings must remain distinguishable from native values.
    examples = [
        {"key": v, "title": "before\tand after\nnew line"}
        for v in [
            None,
            True,
            False,
            0,
            "",
            "0007",
            "false",
            "null",
            "a\tb",
            "a\nb",
            '"start',
            [],
            ["a", "b"],
            {"n": 0},
        ]
    ]
    measure(examples, {"status": "partial", "errors": [{"path": ["row", "title"]}]})
    results = run(opts.cli.resolve(), opts.packets)
    results["map"] = mapping(opts.cli.resolve())
    print(json.dumps(results, indent=2))
