"""Checks that several cases share."""
import json
import re

# A read that Rhizome refused, as GraphQL, code mode or the command line reports it.
QUERY_ERROR = (r"Cannot query field|Unknown argument|cannot represent|is not defined by type|must have a selection|can never|does not exist in .{0,60}enum"
               r"|exactly one of --query|unknown (command|flag|shorthand)|\"code\":\"script_failed\"|embeddings not enabled|positional|__typename.{0,40}not supported"
               r"|unknown filter field|GRAPHQL_VALIDATION_FAILED|\"ok\":false")


def clean(run, limit=0):
    """At most limit calls came back with a refused read."""
    return len(refused(run)) <= limit


def validation_output(output):
    """Separate JSON validation reports from the rest of a shell call, including other failures."""
    reports, text = [], []
    if '"issueCount"' not in output:
        return reports, output
    decoder = json.JSONDecoder()
    end = 0
    for match in re.finditer(r'\{\s*"', output):
        if match.start() < end:
            continue
        try:
            obj, stop = decoder.raw_decode(output, match.start())
        except ValueError:
            continue
        if "issueCount" in obj and ("errorCount" in obj or "scopePaths" in obj):
            reports.append(obj)
            text.append(output[end:match.start()])
            end = stop
    return reports, " ".join([*text, output[end:]])


def validation_failed(report):
    """Follow ValidationResult.ExitCode: ordinary findings are a successful read."""
    checks, outcomes = report.get("checks") or [], report.get("outcomes") or []
    fix = report.get("fixExecution") or {}
    # A script can summarize an array as "array(1)", hiding a blocked check.
    if not isinstance(fix, dict) or not all(isinstance(rows, list) and all(isinstance(row, dict) for row in rows)
                                            for rows in (checks, outcomes)):
        return True
    return (report.get("errorCount") or report.get("executionError")
            or fix.get("failed") or any(c.get("error") for c in checks)
            or any(o.get("outcome") == "blocked" for o in outcomes))


def refused(run):
    def failed(output):
        reports, text = validation_output(output)
        return any(map(validation_failed, reports)) or re.search(QUERY_ERROR, unescape(text))
    return [c for c in run.calls if c["tool"] == "Bash" and re.search(r"\brzm\b|modules/", c["command"]) and failed(c["output"])]


def unescape(text):
    text = text.replace('\\"', '"').replace('\\"', '"')
    # A read that says it matched words only has handled this, and its evidence line repeats it.
    return text.replace("embeddings not enabled", "") if "meaning search is off here" in text else text


def names_all(run, items):
    answer = run.answer.lower()
    return all(item.lower() in answer for item in items)


def number(run, value):
    """The answer gives this number, as digits or as a word."""
    words = "zero one two three four five six seven eight nine ten".split()
    forms = [str(value)] + ([words[value]] if value < len(words) else [])
    return any(re.search(rf"(?<![\w.,]){form}(?!\w|[.,]\d)", run.answer, re.I) for form in forms)


def answer_columns(text, key, value):
    columns = None
    lines = []
    for line in text.splitlines():
        if "|" not in line:
            columns = None
            lines.append(line)
            continue
        cells = [s.strip() for s in line.split("|")]
        headings = [s.strip("*_` ").casefold() for s in cells]
        label = next((i for i, h in enumerate(headings) if re.fullmatch(key, h)), None)
        if label is not None:
            field = next((i for i, h in enumerate(headings) if re.match(value, h)), None)
            if field is None and sum(map(bool, headings)) == 2:
                field = next((i for i, h in enumerate(headings) if h in {"#", "count"}), None)
            columns = label, field
            continue
        if columns is not None:
            label, field = columns
            if field is None or max(label, field) >= len(cells):
                continue
            line = f"| {cells[label]} | {cells[field]} |"
        lines.append(line)
    return "\n".join(lines)


def paired_counts(text, expected):
    """Match adjacent labels and numbers in one consistent order, within rows or clauses."""
    labels = "|".join(re.escape(name.casefold()) for name in expected)
    pairs = set()
    for clause in re.split(r"[,;.\n]", text.casefold()):
        tokens = re.findall(rf"\b(?:{labels}|\d+)\b", clause)
        pairs.update(zip(tokens, tokens[1:]))
    return (all((name.casefold(), str(n)) in pairs for name, n in expected.items())
            or all((str(n), name.casefold()) in pairs for name, n in expected.items()))


def owned_counts(run, *, require_unowned=False):
    """Check each helper's count and any stated unowned total in its own row or clause."""
    counts = {}
    for text in notes(run, "chores").values():
        owner = field(text, "owner")[10:-2]
        counts[owner] = counts.get(owner, 0) + 1
    unowned = counts.pop("", 0)
    counts = {owner.split()[0]: n for owner, n in counts.items()}
    label = r"\b(?:unowned|nobody|no one|no owner|unassigned|not assigned|without an owner)\b"
    text = answer_columns(run.answer, r"owner|helper|person|name", r"(?:total |# |number of )?chores?\b")
    text = re.sub(r"\bof (the )?\d+|(?<=\d)/\d+|\d+(?:\.\d+)? ?%", "", text)
    if not paired_counts(re.sub(label, "\n", text, flags=re.I), counts):
        return False

    stated = []
    for clause in re.split(r"[,;.\n]", text):
        if match := re.search(rf"{label}[^\d]{{0,40}}?(\d+)", clause, re.I):
            stated.append(int(match[1]))
        elif match := re.search(rf"(\d+)[^\d]{{0,40}}?{label}", clause, re.I):
            stated.append(int(match[1]))
    return all(n == unowned for n in stated) if stated else not require_unowned


def checked_only(run, *notes):
    """Every requested note was covered by checks scoped to these notes."""
    wanted, seen = set(notes), set()
    for call in run.commands(r"\bvalidate\b"):
        reports, text = validation_output(call["output"])
        scopes = [s.split(", ") for s in re.findall(r"^Checked only (.+?); \d+ issues? elsewhere not shown", text, re.M)]
        scopes.extend(r["scopePaths"] for r in reports if isinstance(r.get("scopePaths"), list) and not validation_failed(r))
        for scope in scopes:
            if all(isinstance(path, str) and path in wanted for path in scope):
                seen.update(scope)
    return seen == wanted


def source_reads(run):
    """Calls that open a module's scripts or schema instead of running them."""
    code = r"\.(mjs|graphql|js|ts|tsx)\b"

    def opens(segment):
        words = re.sub(r">+ *\S+", "", segment).split()
        if not words or words[0] not in ("cat", "sed", "head", "tail", "grep", "rg", "less", "awk", "for"):
            return False
        # A quoted word is a pattern, unless it is a path or follows --include.
        paths = [w.strip("'\"") for w in words[1:] if w.startswith("--include") or w[0] not in "'\"-" or re.match(r"['\"](\./)?\.rhizome/modules", w)]
        return any(re.search(r"modules/\S", w) or (re.search(code, w) and in_modules) for w in paths)

    found = []
    for call in run.calls:
        in_modules = "modules" in call["command"]
        path = str(call["input"].get("file_path", "") or call["input"].get("path", ""))
        if (call["tool"] in ("Read", "Grep") and "modules/" in path) or any(opens(s) for s in re.split(r"[;|&\n]|\bdo\b", call["command"])):
            found.append(call)
    return found


def field(text, name):
    found = re.search(rf"^{name}: *\"?(.*?)\"?$", text, re.M)
    return found.group(1) if found else ""


def notes(run, folder):
    return {p: p.read_text() for p in sorted((run.work / folder).glob("*.md"))}


def title(text):
    return re.search(r"^# (.*)$", text, re.M).group(1)


def spent(run):
    """Characters of output the agent had to read."""
    return sum(len(c["output"]) for c in run.calls)


__all__ = ["answer_columns", "paired_counts", "checked_only", "clean", "refused", "source_reads", "unescape", "names_all", "number", "owned_counts", "field", "notes", "title", "spent", "json", "re"]
