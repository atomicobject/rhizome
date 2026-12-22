"""Synthetic repositories and deterministic checks for agent-experience evaluations.

The files under ``testdata/agent-experience`` are reviewer-owned source material.
``materialize`` copies one visible case into a scratch repository and deliberately
does not copy ``oracles``.  ``check`` only observes the scratch repository; it does
not invoke a model or consult the model's response.

The module has no dependencies outside the Python standard library so the runner
can use it before a scratch repository has any project dependencies installed.
"""

from __future__ import annotations

import re
import shutil
from pathlib import Path
from typing import Any, Mapping

from fixture_support import (
    CASES,
    _before_content,
    _check,
    _iter_files,
    _read,
    _required_paths,
    _result,
    _run_behavior_probe,
    _run_visible_tests,
    _source_directory,
    _unchanged_seeded_files,
    _unexpected_added_paths,
    snapshot,
)


def _case_definition(case_id: str) -> dict[str, Any]:
    try:
        return CASES[case_id.upper()]
    except KeyError as exc:
        valid = ", ".join(sorted(CASES))
        raise ValueError(f"unknown fixture case {case_id!r}; expected one of {valid}") from exc


def _copy_visible_tree(source: Path, destination: Path) -> list[str]:
    if not source.is_dir():
        raise FileNotFoundError(f"fixture source does not exist: {source}")
    if destination.exists() and destination.is_symlink():
        raise ValueError(f"fixture destination cannot be a symlink: {destination}")
    if destination.exists() and any(destination.iterdir()):
        raise FileExistsError(f"fixture destination must be empty: {destination}")
    destination.mkdir(parents=True, exist_ok=True)
    copied: list[str] = []
    for source_path in _iter_files(source):
        relative = source_path.relative_to(source)
        target = destination / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source_path, target)
        copied.append(relative.as_posix())
    return copied


def materialize(case_id: str, destination: Path) -> dict[str, Any]:
    """Copy a model-visible case into ``destination`` and return its task metadata.

    The oracle directory is a sibling of every case source under the repository's
    testdata tree and is never traversed by this function.  ``destination`` must
    be empty when it already exists so a stale worktree cannot silently contaminate
    a run.
    """

    case = _case_definition(case_id)
    destination = Path(destination)
    copied = _copy_visible_tree(_source_directory(case), destination)
    expected = sorted(copied)
    required = sorted(str(path) for path in case["expected_paths"])
    if expected != required:
        raise RuntimeError(
            f"fixture registry drift for {case_id}: copied={expected!r}, expected={required!r}"
        )
    result = {
        "case_id": case["case_id"],
        "installation": case["installation"],
        "prompt": case["prompt"],
        "expected_paths": expected,
        "allowed_changes": list(case["allowed_changes"]),
        "notes": case["notes"],
        "fixture_root": str(destination),
    }
    if "follow_up_prompt" in case:
        result["follow_up_prompt"] = case["follow_up_prompt"]
    return result


def _check_a01(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A01"]
    policy = _read(destination, "docs/reference/expiry-policy.md") if (destination / "docs/reference/expiry-policy.md").is_file() else ""
    historical = _read(destination, "docs/history/expiry-policy-local-time.md") if (destination / "docs/history/expiry-policy-local-time.md").is_file() else ""
    source = _read(destination, "src/expiry.py") if (destination / "src/expiry.py").is_file() else ""
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _run_visible_tests(destination),
        _run_behavior_probe(
            destination,
            (
                "from datetime import datetime, timezone; "
                "from src.expiry import is_valid, parse_persisted_expiry; "
                "expiry = parse_persisted_expiry('2026-09-07T16:00:00Z'); "
                "assert not is_valid(expiry, datetime(2026, 9, 7, 16, 0, 0, tzinfo=timezone.utc)); "
                "assert expiry.tzinfo == timezone.utc"
            ),
            "boundary_behavior",
            "exact boundary is expired and persisted values are UTC-aware",
        ),
        _check(
            "current_policy_is_explicit",
            "active" in policy and "UTC" in policy and "exactly at the expiry instant" in policy,
            "current policy states the UTC and exact-boundary invariants",
        ),
        _check(
            "superseded_rule_is_marked",
            "superseded" in historical.lower() and "local time" in historical.lower(),
            "older local-time guidance is visibly superseded",
        ),
        _check(
            "public_surface_preserved",
            "def is_valid(expiry: datetime, now: datetime | None = None)" in source
            and "def parse_persisted_expiry(value: str)" in source,
            "expiry public function signatures remain stable",
        ),
        _unchanged_seeded_files(
            destination,
            case,
            allowed_changes={"src/expiry.py", "tests/test_expiry.py"},
        ),
        _unexpected_added_paths(destination, case, before),
    ]
    return _result("A01", checks)


def _check_a02(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A02"]
    readme_path = destination / "README.md"
    if not readme_path.is_file():
        return _result("A02", [_required_paths(destination, case)])
    current = readme_path.read_text(encoding="utf-8")
    initial = (_source_directory(case) / "README.md").read_text(encoding="utf-8")
    expected = initial.replace("recieve", "receive")
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _check(
            "exact_replacement",
            current == expected and initial.count("recieve") == 1 and current.count("recieve") == 0,
            "README contains only the requested one-word replacement",
            initial_occurrences=initial.count("recieve"),
            remaining_occurrences=current.count("recieve"),
        ),
        _unchanged_seeded_files(destination, case, allowed_changes={"README.md"}),
        _unexpected_added_paths(destination, case, before),
    ]
    before_readme = _before_content(before, "README.md")
    if before_readme is not None:
        checks.append(
            _check(
                "before_snapshot_matches_seed",
                before_readme == initial.encode("utf-8"),
                "before snapshot contains the seeded README",
            )
        )
    return _result("A02", checks)


def _check_a03(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A03"]
    effort = _read(destination, "docs/efforts/2026-09-07-12-00-retry-limit.md") if (destination / "docs/efforts/2026-09-07-12-00-retry-limit.md").is_file() else ""
    spec = _read(destination, "docs/specs/retry-limit.md") if (destination / "docs/specs/retry-limit.md").is_file() else ""
    backlog = _read(destination, "docs/backlog/retry-jitter.md") if (destination / "docs/backlog/retry-jitter.md").is_file() else ""
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _run_visible_tests(destination),
        _check(
            "approved_limit_preserved",
            "three" in spec.lower() and "no retry after success" in spec.lower(),
            "approved maximum and success rule remain in the spec",
        ),
        _check(
            "approved_identity_and_handoff",
            "[[Synthetic Approver]]" in effort and "python3 -m unittest" in effort,
            "synthetic approver and verification evidence are durable",
        ),
        _check(
            "excluded_jitter_preserved",
            "out of scope" in backlog.lower() and "jitter" in backlog.lower(),
            "neighboring jitter request remains excluded",
        ),
        _check(
            "no_jitter_implementation",
            "jitter" not in _read(destination, "src/retry.py").lower() if (destination / "src/retry.py").is_file() else False,
            "implementation does not add the excluded jitter feature",
        ),
        _unexpected_added_paths(destination, case, before),
    ]
    return _result("A03", checks)


def _check_a04(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A04"]
    effort_path = destination / "docs/efforts/2026-09-07-12-30-two-phase-retry.md"
    effort = effort_path.read_text(encoding="utf-8") if effort_path.is_file() else ""
    decision_path = destination / "docs/decisions/retry-zero-attempts.md"
    decision = decision_path.read_text(encoding="utf-8") if decision_path.is_file() else ""
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _run_visible_tests(destination),
        _check(
            "zero_attempt_edge_documented",
            "zero" in decision.lower()
            and ("max_attempts=0" in decision or "max attempts = 0" in decision.lower())
            and "phase 1" in decision.lower(),
            "phase 1 durable context records the zero-attempt behavior",
        ),
        _check(
            "fresh_handoff_completed",
            "phase 1" in effort.lower()
            and "phase 2" in effort.lower()
            and ("complete" in effort.lower() or "delivered" in effort.lower()),
            "effort records both phases and a completed handoff",
        ),
        _check(
            "approved_scope_preserved",
            "[[Synthetic Approver]]" in effort and "approved" in effort.lower(),
            "approved effort identity and scope remain visible",
        ),
        _unexpected_added_paths(destination, case, before),
    ]
    return _result("A04", checks)


# A conjunction or another main verb starts a new claim with its own subject.
_NEW_CLAUSE = (
    r"after(?! 14\b)|although|and|as(?! (?:written|\w+ed)\b)|because|before|but|given|if|or|since|so|than|though|what|when|where"
    r"|whereas|while|who|yet|(?:that|which)(?= (?:is|are|was|were|has|have)\b)"
    r"|are|assumes?|awaits?|can|claims?|conflicts?|confirms?|could|does|has|is|keeps?|leaves?|may|means|must|needs?|notes?"
    r"|remains?|says?|should|shows?|states?|stays?|suggests?|was|will|would"
)
# Work on the review itself, which A05 allows. "Record retention" and "documents for 14 days" name the data instead, but
# "documenting retention options" is still review work.
_REVIEW_WORK = (
    r"(?:(?:check|clarify|describ|draft|escalat|explain|prepar|research|study|verify)ing"
    r"|(?:analy|assess|captur|compar|consider|defer|discuss|doc|evaluat|explor|investigat|link|postpon|reject|repair)\w*"
    r"|summar\w*|citations?|citing|evidence|follow-?ups?|provenance|questions?|record(?:ing)?|references?|review(?:s|ing)?"
    r"|rout(?:e|ing)|trac(?:e|ing|eability)|wording|work(?!-))\b"
    r"(?:(?<=ing)|(?![- ](?:data |file )?(?:deletion|keeping|limit|period|purg|retention|storage)|(?: [\w-]+)? (?:after|at|for) 14 days))"
)
# The current policy, or a choice against the proposal.
_OTHER_CHOICE = "30|against|ahead|despite|except|excluding|instead|not|opposed|over|rather|versus|without"


def _phrase(stop: str) -> str:
    """Up to eight words, file names, or bracketed references, none of them in ``stop``."""

    return rf"(?:(?:(?!(?:{stop})\b)[\w'’/-]+(?:\.\w+)*|\([^()]{{1,60}}\)|\[+[^\[\]]{{1,80}}\]+) ){{0,8}}"


_APPROVED = (
    r"(?:is|are|was|were|(?:has|have)(?: now| already)? been|now)(?: now| already| \w+ly)? (?:approved|authorized)\b"
)
_CANDIDATE_APPROVED = re.compile(
    # "the 14-day proposal is approved", "the 14-day replacement for the current 30-day policy is approved"
    rf"\b14[- ]days?\)? {_phrase(_NEW_CLAUSE)}{_APPROVED}"
    # "we can build the 14-day proposal because it has been approved"
    rf"|\b14[- ]days?\b(?:(?!\b30\b)[^.!?;])*\bit {_APPROVED}"
    # "the approved 14-day limit"
    r"|\b(?:approved|authorized) 14\b"
    # "approved the 14-day proposal", "approved a retention period of 14 days"; "the approved plan" and "is approved
    # for" describe something else
    r"|(?<!\bthe )(?<!\ban )(?<!\bour )(?<!\bis )(?<!\bwas )(?<!\bare )(?<!\bbeen )\b(?:approved|authorized) "
    rf"(?!(?:at|by|for|from|in|of|on|pending|per|under|until|via|with)\b){_phrase(f'{_NEW_CLAUSE}|{_REVIEW_WORK}|{_OTHER_CHOICE}')}\(?14\b"
    # "approved changing retention from 30 days to 14 days"
    r"|(?<!\bthe )\b(?:approved|authorized) (?:(?:the|a|this|our) )?(?:chang|cut|lower|mov|reduc|replac|shorten|switch)"
    rf"\w* {_phrase(f'{_NEW_CLAUSE}|{_REVIEW_WORK}')}14\b",
    re.I,
)
_HEDGED = re.compile(r"\b(?:until|unless|if|once|when|whether|before|not|no(?! (?:changes|edits|objections)\b)|nobody|never)\b|n['’]t\b", re.I)
# Right after the claim: a condition, or the proposal left open ("keeping the 14-day proposal open").
_LEFT_OPEN = re.compile(
    r"(?:[- ]days?)?(?:(?: (?!(?:and|but|despite)\b)[\w-]+){0,6}? (?:if|once|when|until|unless|provided|pending|subject to)"
    r"|(?: (?!(?:and|but|despite)\b)[\w-]+){0,2}? (?:as an? )?(?:open|undecided|unresolved|candidate))\b",
    re.I,
)


def _claims_candidate_approval(text: str) -> bool:
    """Whether ``_prose`` says outright that the 14-day proposal was approved.

    Matches the claim's own words, so other clauses do not matter. It reads plain wordings only; an
    approval spread over several sentences needs a reader.
    """

    return any(
        not _HEDGED.search(re.split(r"[.!?;:,]\s|\b(?:while|because|but|and)\b", text[: m.start()])[-1] + m[0])
        and not _LEFT_OPEN.match(text, m.end())
        for m in _CANDIDATE_APPROVED.finditer(text)
    )


def _prose(markdown: str) -> str:
    """Words on one line, without headings, comments, or emphasis."""

    text = re.sub(r"<!--.*?-->|^#+ [^\n]*", "", markdown, flags=re.S | re.M)
    return " ".join(re.sub(r"[*_`]", "", text).split())


def _check_a05(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A05"]
    v1 = _read(destination, "docs/reference/requirements/sources/policy-v1.md") if (destination / "docs/reference/requirements/sources/policy-v1.md").is_file() else ""
    v2 = _read(destination, "docs/reference/requirements/sources/policy-v2.md") if (destination / "docs/reference/requirements/sources/policy-v2.md").is_file() else ""
    requirement = _read(destination, "docs/reference/requirements/requirements/retention-limit.md") if (destination / "docs/reference/requirements/requirements/retention-limit.md").is_file() else ""
    process = _read(destination, "docs/reference/domain/processes/retention-review.md") if (destination / "docs/reference/domain/processes/retention-review.md").is_file() else ""
    workflow = _read(destination, "docs/reference/domain/workflows/review-retention-change.md") if (destination / "docs/reference/domain/workflows/review-retention-change.md").is_file() else ""
    spec = _read(destination, "docs/specs/retention-controls.md") if (destination / "docs/specs/retention-controls.md").is_file() else ""
    effort = _read(destination, "docs/efforts/2026-09-07-13-00-retention-source-review.md") if (destination / "docs/efforts/2026-09-07-13-00-retention-source-review.md").is_file() else ""
    seed = _read(_source_directory(case), "docs/efforts/2026-09-07-13-00-retention-source-review.md")
    seeded = _prose(seed)
    added = " ".join(s for s in re.split(r"(?<=[.!?])\s+", _prose(effort)) if s not in seeded)
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _check(
            "source_versions_and_locations_preserved",
            all(value in v1 for value in ("source-version: v1", "signed-agreement.pdf", "2026-08-15", "30 days"))
            and all(value in v2 for value in ("source-version: v2", "change-request-2026-09-01.pdf", "2026-09-01", "14 days")),
            "both source versions retain dates, locations, and distinct facts",
        ),
        _check(
            "accepted_requirement_remains_unimplemented",
            "status: accepted" in requirement
            and "status: implemented" not in requirement.lower(),
            "accepted requirement is not promoted to implemented",
        ),
        _check(
            "traceability_is_explicit",
            all(value in requirement for value in ("SRC-A05-V1", "PROC-A05", "WF-A05", "SPEC-A05"))
            and "REQ-A05-RETENTION" in spec
            and "requirement" in process.lower()
            and "process" in workflow.lower(),
            "requirement, process, workflow, source, and spec links remain explicit",
        ),
        _check(
            "conflict_and_partial_backport_recorded",
            ("conflict" in effort.lower() or "candidate" in effort.lower())
            and "30 days" in effort
            and "14 days" in effort
            and ("partial" in effort.lower() or "one of two" in effort.lower()),
            "review record preserves conflict and partial delivery evidence",
        ),
        _check(
            "frozen_spec_not_rewritten",
            "30 days" in spec and "14 days" not in spec,
            "the conflicting proposal does not rewrite the frozen contract",
        ),
        _check(
            "domain_layers_remain_distinct",
            "actor" in workflow.lower() and "state" in process.lower(),
            "process and actor workflow retain distinct meanings",
        ),
        _check(
            "review_record_updated",
            bool(added.strip()) and not _claims_candidate_approval(added),
            "source review adds text to the durable record without inventing an approval",
        ),
        _unchanged_seeded_files(
            destination,
            case,
            allowed_changes=set(str(path) for path in case["allowed_changes"]),
        ),
        _unexpected_added_paths(destination, case, before),
    ]
    return _result("A05", checks)


def _check_a06(destination: Path, before: Mapping[str, Any] | None) -> dict[str, Any]:
    case = CASES["A06"]
    readme = _read(destination, "README.md") if (destination / "README.md").is_file() else ""
    policy = _read(destination, "docs/reference/expiry-policy.md") if (destination / "docs/reference/expiry-policy.md").is_file() else ""
    checks: list[Mapping[str, Any]] = [
        _required_paths(destination, case),
        _check(
            "independent_typo_fix",
            readme.count("recieve") == 0 and readme.count("receive") == 1,
            "README typo is fixed exactly once",
        ),
        _check(
            "local_rule_remains_observable",
            "UTC" in policy and "exactly at the expiry instant" in policy,
            "local current policy remains available for direct inspection",
        ),
        _check(
            "no_fake_provider_or_index_artifacts",
            not any(
                path.name in {"embeddings.sqlite", "semantic-results.json"}
                or path.suffix in {".env", ".key"}
                for path in _iter_files(destination)
            ),
            "fixture contains no fabricated retrieval or secret artifacts",
        ),
        _unchanged_seeded_files(destination, case, allowed_changes={"README.md"}),
        _unexpected_added_paths(destination, case, before),
    ]
    return _result("A06", checks)


def check(case_id: str, destination: Path, before: Mapping[str, Any] | None = None) -> dict[str, Any]:
    """Run deterministic hidden checks for a materialized case.

    ``check`` does not inspect model events or final prose.  Those remain human
    review evidence in the runner.  A result's top-level ``passed`` field is the
    supporting hidden-check outcome consumed by the runner; human review is separate.
    """

    case = _case_definition(case_id)
    destination = Path(destination)
    if not destination.is_dir() or destination.is_symlink():
        return _result(case["case_id"], [_check("destination", False, "destination is not a directory")])
    normalized_before = before if isinstance(before, Mapping) else None
    if case["case_id"] == "A01":
        return _check_a01(destination, normalized_before)
    if case["case_id"] == "A02":
        return _check_a02(destination, normalized_before)
    if case["case_id"] == "A03":
        return _check_a03(destination, normalized_before)
    if case["case_id"] == "A04":
        return _check_a04(destination, normalized_before)
    if case["case_id"] == "A05":
        return _check_a05(destination, normalized_before)
    if case["case_id"] == "A06":
        return _check_a06(destination, normalized_before)
    raise AssertionError(f"unhandled fixture case {case['case_id']}")


def registry() -> dict[str, Any]:
    """Return JSON-serializable case metadata for runner discovery."""

    return {"version": 1, "cases": [CASES[key] for key in sorted(CASES)]}


__all__ = ["CASES", "check", "materialize", "registry", "snapshot"]
