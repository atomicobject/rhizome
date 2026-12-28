#!/usr/bin/env python3
"""Ask a fresh agent one question in a disposable copy of a vault. Save its answer, trace and measurements.

The vault must be stopped, indexed and have no Git remote. Keep output from a private vault outside this repository."""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
from collections import Counter
from pathlib import Path

TOOLS = "Bash,Read,Grep,Glob,Skill,Task"  # --tools replaces these
KEPT = ("HOME", "USER", "SHELL", "TMPDIR", "LANG")


def measure(events):
    """Tool calls sharing a message id were issued together, so each such message is one round.

    Counts cover the main agent. Subagent calls and the queries inside a shipped script are not counted."""
    rounds, results, tools = {}, {}, {}
    for event in events:
        if event.get("parent_tool_use_id"):
            continue
        message = event.get("message")
        content = message.get("content") if isinstance(message, dict) else None
        for block in content if isinstance(content, list) else []:
            if block["type"] == "tool_use":
                rounds.setdefault(event["message"]["id"], []).append(block)
                tools[block["name"]] = tools.get(block["name"], 0) + 1
            elif block["type"] == "tool_result":
                results[block["tool_use_id"]] = len(json.dumps(block.get("content") or ""))
    calls = [b for blocks in rounds.values() for b in blocks]
    shell = [b["input"].get("command", "") for b in calls if b["name"] == "Bash"]
    end = next((e for e in reversed(events) if e["type"] == "result"), {})
    usage = Counter()
    for event in events:
        if event["type"] == "result":
            usage.update({k: v for k, v in event.get("usage", {}).items() if isinstance(v, int)})
    return {
        "rounds": len(rounds), "calls": len(calls), "parallel_rounds": sum(len(b) > 1 for b in rounds.values()),
        "widest_round": max(map(len, rounds.values()), default=0), "tools": tools,
        "code_mode": sum(len(re.findall(r"agent code execute", c)) for c in shell),
        "inline_queries": sum(len(re.findall(r"rzm\.ontologyQuery\(", c)) for c in shell),
        "skills": [b["input"].get("skill") for b in calls if b["name"] == "Skill"],
        "result_bytes": sum(results.values()),
        "cost_usd": round(end.get("total_cost_usd", 0), 3), "output_tokens": usage["output_tokens"],
        "input_tokens": sum(usage[k] for k in ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")),
        "completed": end.get("subtype") == "success" and not end.get("is_error"),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("vault", type=Path)
    parser.add_argument("prompt")
    parser.add_argument("out", type=Path, help="directory for answer.md, trace.jsonl and metrics.json")
    parser.add_argument("--work", type=Path, required=True, help="new directory for the disposable copy")
    parser.add_argument("--rzm", type=Path)
    parser.add_argument("--starter", type=Path, help="kb starter directory whose skill and scripts replace the installed ones")
    parser.add_argument("--plugin-dir", type=Path)
    parser.add_argument("--prepare", help="shell command run in the copy before the question, such as a binding refresh")
    parser.add_argument("--hide", type=Path, action="append", default=[], help="directory the agent may neither read nor write (macOS)")
    parser.add_argument("--tools", default=TOOLS)
    parser.add_argument("--system-prompt", type=Path, help="file to append to Claude Code's system prompt")
    parser.add_argument("--env", action="append", default=[], metavar="NAME=VALUE", help="extra variable for the agent and --prepare")
    parser.add_argument("--model", default="claude-opus-5-6")
    parser.add_argument("--effort", default="high")
    parser.add_argument("--timeout", type=int, default=1500)
    args = parser.parse_args()
    args.out, args.work = args.out.resolve(), args.work.resolve()
    if args.work.exists():
        sys.exit(f"{args.work} exists. The agent works there without asking, so it has to be a new copy.")
    if args.work in (args.out, *args.out.parents) or args.vault.resolve() in args.work.parents:
        sys.exit("Keep the output outside the copy, and the copy outside the vault.")
    if args.vault.resolve() in (args.out, *args.out.parents):
        sys.exit("Keep the output outside the vault.")
    # The copy keeps the index, so embedded text is never sent to the provider again.
    if sys.platform == "darwin":
        subprocess.run(["cp", "-Rc", args.vault, args.work], check=True)  # an APFS clone
    else:
        shutil.copytree(args.vault, args.work, symlinks=True)
    # A missing .git, or one that points elsewhere, would let the run change another repository.
    if not (args.work / ".git").is_dir() or (args.work / ".git").is_symlink():
        sys.exit("The vault has to be its own Git repository, with its .git folder inside it.")
    args.out.mkdir(parents=True, exist_ok=True)
    if subprocess.run(["git", "remote"], cwd=args.work, capture_output=True, text=True, check=True).stdout.strip():
        sys.exit("remove the vault copy's Git remote first")
    if args.starter:
        for installed in args.work.glob(".*/skills/kb"):
            shutil.rmtree(installed)
            shutil.copytree(args.starter / "agents/skills/kb", installed)
        # The ontology stays as it is, since changing it could send text to be embedded again.
        for part in ("scripts", "views/knowledge/lib"):
            shutil.copytree(args.starter / "module" / part, args.work / ".rhizome/modules/kb" / part, dirs_exist_ok=True)
        subprocess.run(["git", "-c", "user.name=kb", "-c", "user.email=kb@example.com", "commit", "-qam", "Update kb", "--allow-empty"], cwd=args.work)
    # A clean environment keeps the caller's plugins, hooks and session out of the answer.
    env = {k: os.environ[k] for k in KEPT if k in os.environ} | dict(pair.split("=", 1) for pair in args.env)
    path = os.environ["PATH"].split(":")
    if args.rzm:
        bin_dir = args.work.parent / (args.work.name + "-bin")
        bin_dir.mkdir()
        shutil.copy2(args.rzm, bin_dir / "rzm")
        path.insert(0, str(bin_dir))
        subprocess.run([bin_dir / "rzm", "index"], cwd=args.work, check=True, capture_output=True, env={**env, "PATH": ":".join(path)})
    if args.prepare:
        subprocess.run(args.prepare, shell=True, cwd=args.work, check=True, capture_output=True, stdin=subprocess.DEVNULL,
                       env={**env, "PATH": ":".join(path)})
    command = ["claude", "-p", args.prompt, "--model", args.model, "--effort", args.effort, "--setting-sources", "project",
               "--strict-mcp-config", "--tools", args.tools, "--no-session-persistence", "--output-format", "stream-json",
               "--verbose", "--permission-mode", "bypassPermissions"]
    if args.system_prompt and args.system_prompt.read_text().strip():
        command += ["--append-system-prompt", args.system_prompt.read_text()]
    if args.plugin_dir:
        command += ["--plugin-dir", str(args.plugin_dir)]
    if args.hide:
        denied = " ".join(f"(subpath {json.dumps(str(p.resolve()))})" for p in args.hide)
        command = ["sandbox-exec", "-p", f"(version 1)(allow default)(deny file-read-data file-write* {denied})", *command]
    start = time.monotonic()
    try:
        done = subprocess.run(command, cwd=args.work, env={**env, "PATH": ":".join(path)}, stdin=subprocess.DEVNULL,
                              capture_output=True, text=True, timeout=args.timeout)
        output, error = done.stdout, done.stderr
    except subprocess.TimeoutExpired as stopped:
        output, error = (stopped.stdout or b"").decode(), f"timed out after {args.timeout}s"
    finally:
        if args.rzm:
            subprocess.run([bin_dir / "rzm", "stop"], cwd=args.work, capture_output=True)
    (args.out / "trace.jsonl").write_text(output)
    events = [json.loads(line) for line in output.splitlines() if line.startswith("{")]
    status = subprocess.run(["git", "status", "--porcelain"], cwd=args.work, capture_output=True, text=True).stdout
    metrics = {**measure(events), "seconds": round(time.monotonic() - start, 1), "files_changed": status.splitlines(), "error": error[-500:]}
    (args.out / "metrics.json").write_text(json.dumps(metrics, indent=2) + "\n")
    # A background command that ends after the answer brings a second message. The person would see both.
    answer = "\n\n".join(e.get("result", "") for e in events if e["type"] == "result")
    (args.out / "answer.md").write_text(answer + "\n")
    print(json.dumps({"out": str(args.out), **{k: metrics[k] for k in ("completed", "rounds", "calls", "seconds", "cost_usd")}}))
    sys.exit(not metrics["completed"])


if __name__ == "__main__":
    main()
