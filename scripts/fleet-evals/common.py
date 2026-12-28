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


def answer_lines(text):
    return re.sub(r"\[\[[^|\]\n]+\|([^\]\n]+)\]\]", r"\1", text).splitlines()


def count_fields(cells, metric):
    headings = {}
    measures = {i for i, name in enumerate(cells) if re.search(r"\b(?:(?:wiki)?links?|files?|notes?|total)\b", name)}
    for i, name in enumerate(cells):
        name = re.sub(r"^(?:(?:number|count) of |# (?:of )?)", "", name)
        measure = re.split(r"(?:\s+|\s*\()(?:in|across|within|from|under|to)\s+", name, maxsplit=1)[0]
        subject = measure.partition("(")[0]
        if measures == {i} and re.search(r"\((?:files?|notes?)\)$", name):
            continue
        unit = subject if re.search(r"\b(?:wiki)?links?\b", subject) else measure
        if name and not re.search(r"\b(?:files?|notes?)\b", unit):
            headings[i] = name
    for pattern in (metric, rf"(?:{metric})\b.*"):
        matches = {i for i, name in headings.items() if re.fullmatch(pattern, name)}
        if matches:
            return matches
    return set(headings)


def count_columns(text, metric):
    lines = answer_lines(text)
    columns = None
    for i, line in enumerate(lines):
        if "|" not in line:
            columns = None
            continue
        cells = [s.strip("*_` ").casefold() for s in line.split("|")]
        separator = i + 1 < len(lines) and re.fullmatch(r"[\s|:-]*---[\s|:-]*", lines[i + 1])
        if separator or (columns is None and not re.search(r"\d", line)):
            columns = count_fields(cells, metric)
        if columns is None:
            continue
        numbers = {j for j, cell in enumerate(cells) if re.search(r"\d", cell)}
        counts = numbers & columns
        if len(counts) != 1:
            lines[i] = ""
            continue
        lines[i] = " | ".join(cell for j, cell in enumerate(cells) if j not in numbers or j in counts)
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
    text = count_columns(run.answer, r"total|count|(?:total |all )?chores?(?: owned| \(total\))?|owned")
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


__all__ = ["answer_lines", "count_columns", "paired_counts", "checked_only", "clean", "refused", "source_reads", "unescape", "names_all", "number", "owned_counts", "field", "notes", "title", "spent", "json", "re"]
