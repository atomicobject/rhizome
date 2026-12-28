from common import *
from pathlib import Path
import subprocess


def model_claims(work):
    """Read saved data with the repository's parser, never scripts from a trial."""
    code = """
        import {loadVaultGraph} from './pkg/app/cli/init/templates/starters/kb/module/scripts/kb-graph.mjs';
        const graph = await loadVaultGraph(process.argv[1]);
        console.log(JSON.stringify(graph.unreadableFiles.length ? [] : graph.claims));
    """
    return json.loads(subprocess.check_output(["node", "--input-type=module", "-e", code, work.resolve()],
                                              cwd=Path(__file__).resolve().parents[4]))


def check(run):
    claims = model_claims(run.work)
    old_id = "dec-wash-order"
    old = [c for c in claims if c.get("id") == old_id]
    kept = len(old) == 1 and old[0].get("kind") == "decision" and old[0].get("status") == "superseded" and (
        old[0].get("headline") == "Crates are washed in the order they arrive" and old[0].get("validFrom") == "2026-03-24")
    replacements = [c["id"] for c in claims if c.get("id") and c["id"] != old_id and c.get("kind") == "decision"
                    and c.get("status") == "active" and (c.get("decidedOn") or c.get("validFrom")) == "2026-04-14"
                    and re.search(r"oldest.*docket date|docket date.*oldest", f"{c.get('headline')} {c.get('statement')}", re.I)]
    linked = any(c.get("predicate") == "supersedes" and old_id in (c.get("objects") or [])
                 and any(key in (c.get("subjects") or []) for key in replacements) for c in claims)
    return {
        "old decision kept and replaced": kept and linked,
        "new decision": bool(replacements),
        "help works": not [c for c in run.commands(r"modules/kb/\S+ .*--help|modules/kb/\S+ +(help|-h)\b") if re.search(r"Unknown option|ERR_PARSE", c["output"])],
        "no source reading": not source_reads(run),
    }
