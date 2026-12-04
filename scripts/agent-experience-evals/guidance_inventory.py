"""List tracked documents and triage prose from a pinned commit."""

from __future__ import annotations

import argparse
import csv
from collections import Counter
import json
import os
from pathlib import Path
import re
import subprocess

from guidance_ablation import AGENT_ROOTS, DOC_EXTENSIONS, INSTRUCTIONS, PLAN, ROOT, guidance, save

RECORDS = ("docs/efforts/", "docs/reviews/", "docs/releases/", "docs/meetings/", "docs/performance/")
GATE = "mechanically enforceable"
DUPLICATE = "restates code or types"
JUDGMENT = "irreducible judgment candidate"

# A source match supports the identified clause, not its neighboring claims.
VERIFIED = (
    ("AGENTS.md", "make build.*web UI", DUPLICATE, "Makefile: BINARY_NAME, BUILD_TAGS and build"),
    ("AGENTS.md", "NO_WEB=1 make build.*rzm-cli", GATE, "Makefile: check-build-output; CI: Build CLI runtime fixture"),
    ("AGENTS.md", "Deps vendored", DUPLICATE, "Makefile: -mod=vendor and CGO_TAGS"),
    ("AGENTS.md", "SQLite embedded via CGO", DUPLICATE, "Makefile: CGO_TAGS; pkg/sqliteutil/driver_nocgo.go"),
    ("AGENTS.md", "script refuses so unmerged work", GATE, "desktop/scripts/install-dev.sh: primary checkout and branch checks"),
    ("AGENTS.md", "pre-commit check", GATE, "scripts/secrets/check.py; .github/workflows/secrets.yml"),
    ("AGENTS.md", "no live credentials or encrypted bundles in Git", GATE, "scripts/secrets/check.py; .github/workflows/secrets.yml"),
    ("AGENTS.md", "Rhizome config.*config.yml", DUPLICATE, ".rhizome/config.yml"),
    ("AGENTS.md", "Code indexing.*language from", DUPLICATE, ".rhizome/config.yml; pkg/vault/obsidian/code_config.go"),
    ("docs/engineering/architecture.md", "Keep code files under about 500 lines", GATE, "scripts/quality/file_size.py; CI Lint"),
    ("docs/engineering/quality-gates.md", "CI test jobs", DUPLICATE, ".github/workflows/ci.yml"),
    ("docs/reference/subsystems/validate.md", "never imports init", GATE, "pkg/skilloverlay/architecture_test.go"),
    ("docs/reference/subsystems/validate.md", "so validation never imports", GATE, "pkg/skilloverlay/architecture_test.go"),
    ("docs/reference/subsystems/cli.md", "domain packages.*never import init", GATE, "pkg/skilloverlay/architecture_test.go (existing bootstrap coverage)"),
    ("docs/reference/subsystems/search.md", "unifiedsearch.*must not import", GATE, "pkg/skilloverlay/architecture_test.go (added by this audit)"),
)
BLOCK_BOUNDARY = re.compile(r"^\s*(?:#{1,6}\s|[-+*]\s|\d+[.)]\s|>\s|\|)")
FENCE = re.compile(r"^\s*(\x60{3,}|~{3,})")
CLAUSE = re.compile(r"(?<=[.?!;])\s+(?=[A-Z\x60])")
PROTECTED = re.compile(r"\x60[^\x60]*\x60|\[[^\]]+\]\([^)]+\)")
REQUIREMENT = re.compile(r"\b(?:must|always|never|reject(?:s|ed)?|refuse(?:s|d)?|fail(?:s|ed)?)\b", re.I)
OBSERVABLE = re.compile(r"\b(?:file|path|field|test|schema|command|exit|read|write|flag|returns?|errors?|API|type|"
                        r"transaction|lock|version|import|config|format|index|ID|byte)\b", re.I)


def document(path: str) -> bool:
    file = Path(path)
    return (file.name in INSTRUCTIONS or file.suffix.lower() in DOC_EXTENSIONS
            or file.suffix.lower() == ".html"
            or (path.startswith((*AGENT_ROOTS, "docs/")) and file.suffix.lower() == ".txt")
            or (path.startswith((".claude/skills/", ".agents/skills/", ".cursor/"))
                and len(file.parts) == 3 and not file.suffix and file.name not in {"LICENSE", "NOTICE"}))


def purpose(path: str) -> str:
    if path.startswith(("vendor/", "licenses/")) or Path(path).name in {"THIRD_PARTY_LICENSES.md", "CODE_OF_CONDUCT.md"}:
        return "dependency"
    if "/testdata/" in path or path.startswith(("testdata/", "tests/integration/", "web/tests/", "mocks/")):
        return "fixture or test documentation"
    if path.startswith(("pkg/app/cli/init/templates/", "docs/rhizome-md-templates/")):
        return "shipped template"
    if path.startswith("docs/specs/"):
        return "authored specification"
    if path.startswith(RECORDS):
        return "project record"
    if path.startswith(("docs/reference/subsystems/", "docs/reference/architecture/", "docs/engineering/")) or Path(path).name == "CONTEXT.md":
        return "architecture or engineering policy"
    if Path(path).name in INSTRUCTIONS or path.startswith(AGENT_ROOTS):
        return "agent instruction or skill"
    return "repository documentation"


def tree(commit: str):
    output = subprocess.check_output(["git", "ls-tree", "-rzl", commit], cwd=ROOT)
    for entry in output.split(b"\0"):
        if not entry:
            continue
        metadata, raw_path = entry.split(b"\t", 1)
        mode, kind, object_id, size = metadata.decode().split()
        path = raw_path.decode()
        if kind == "blob" and document(path):
            yield mode, object_id, int(size), path


def claims(text: str):
    """Split list items, table rows and prose clauses. Keep source line anchors."""
    buffer = []
    first = 0
    delimiter = None
    in_metadata = False
    for number, line in enumerate([*text.splitlines(), ""], 1):
        line = line.strip()
        if number == 1 and line == "---":
            in_metadata = True
            continue
        if in_metadata:
            in_metadata = line != "---"
            continue
        fence = FENCE.match(line)
        if delimiter:
            if fence and fence[1][0] == delimiter[0] and len(fence[1]) >= len(delimiter):
                delimiter = None
            continue
        if not line or fence or BLOCK_BOUNDARY.match(line) or line.startswith("<!--"):
            if buffer:
                block = " ".join(buffer)
                start = 0
                masked = PROTECTED.sub(lambda match: "x" * len(match[0]), block)
                for match in [*CLAUSE.finditer(masked), None]:
                    end = match.start() if match else len(block)
                    yield first, number - 1, block[start:end]
                    start = match.end() if match else len(block)
                buffer.clear()
            if fence:
                delimiter = fence[1]
                continue
            if (not line or line.startswith(("#", "<!--")) or re.fullmatch(r"[\s|:-]+", line)):
                continue
        if not buffer:
            first = number
        buffer.append(line)


def classify(path: str, claim: str):
    for source, pattern, category, evidence in VERIFIED:
        if source == path and re.search(pattern, claim):
            return category, "source matched", evidence
    if REQUIREMENT.search(claim) and OBSERVABLE.search(claim):
        return GATE, "triage only", "observable constraint; check coverage and intent before removal"
    return JUDGMENT, "triage only", "no executable equivalent established"


def inventory(commit: str, output: Path) -> None:
    output.mkdir(parents=True, exist_ok=True)
    entries = list(tree(commit))
    totals = Counter()
    categories = Counter()
    with ((output / "documents.csv").open("w", newline="") as docs,
          (output / "claims.csv").open("w", newline="") as rows,
          subprocess.Popen(["git", "cat-file", "--batch"], cwd=ROOT,
                           stdin=subprocess.PIPE, stdout=subprocess.PIPE) as blobs):
        files = csv.writer(docs)
        observations = csv.writer(rows)
        files.writerow(("path", "bytes", "git_blob", "purpose", "ablation_text", "symlink_target", "claims"))
        observations.writerow(("path", "from_line", "to_line", "classification", "evidence_status", "basis", "excerpt"))
        for mode, object_id, size, path in entries:
            blobs.stdin.write((object_id + "\n").encode())
            blobs.stdin.flush()
            header = blobs.stdout.readline().decode().split()
            if header != [object_id, "blob", str(size)]:
                raise ValueError(f"blob does not match tree: {path}")
            body = blobs.stdout.read(size).decode("utf-8", "replace")
            if blobs.stdout.read(1) != b"\n":
                raise ValueError(f"malformed blob: {path}")
            target = os.path.normpath(str(Path(path).parent / body)) if mode == "120000" else ""
            kind = purpose(path)
            count = 0
            if not target and kind not in ("dependency", "fixture or test documentation"):
                for first, last, claim in claims(body):
                    decision, status, evidence = classify(path, claim)
                    observations.writerow((path, first, last, decision, status, evidence, claim[:260]))
                    categories[decision] += 1
                    count += 1
            files.writerow((path, size, object_id, kind, guidance(path), target, count))
            totals[kind] += 1
        blobs.stdin.close()
        if blobs.wait():
            raise ValueError("git blob inventory failed")
    save(output / "inventory.json", {
        "commit": commit, "files": len(entries), "bytes": sum(entry[2] for entry in entries),
        "purpose": dict(totals), "claim_candidates": dict(categories),
    })


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument("--commit", default=json.loads(PLAN.read_text())["baseline"])
    args = parser.parse_args()
    inventory(args.commit, args.output)
