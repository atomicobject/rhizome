#!/usr/bin/env python3
"""Recreate failures from real agent sessions, and score a change to Rhizome's tools or guidance against them.

  fleet.py build ARM [--ref REF]     make an arm: rzm, the system prompt addition and every vault as `rzm init` installs it
  fleet.py run ARM... [--case ID]    run each case in a fresh copy with Claude Code, then grade it
  fleet.py grade ARM...              grade saved runs again after a check changed
  fleet.py report ARM...             compare arms

An arm is a plain folder under --root. Edit its CLAUDE.md, AGENTS.md, skills, scripts or system.md by hand and run it."""
import argparse
import collections
import concurrent.futures
import hashlib
import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
sys.path.insert(0, str(HERE))
from common import refused  # noqa: E402

ASK = HERE.parent / "kb-inquiry-evals" / "ask.py"
GIT = ["git", "-c", "user.name=Sam Rivera", "-c", "user.email=sam@example.com"]
TOOLS = "Bash,Read,Edit,Write,Grep,Glob,Skill,Task"


def sh(command, cwd, env=None, check=True):
    done = subprocess.run(command, cwd=cwd, env=env, capture_output=True, text=True, stdin=subprocess.DEVNULL)
    if check and done.returncode:
        raise SystemExit(f"{command} failed in {cwd}:\n{done.stdout[-2000:]}{done.stderr[-2000:]}")
    return done


def environment(space, binary):
    """Put rzm first on PATH with a home of its own, so no saved key or team session reaches a vault.

    Claude Code keeps the real home, which holds the subscription login."""
    (space / "bin").mkdir(parents=True, exist_ok=True)
    (space / "home").mkdir(exist_ok=True)
    wrapper = space / "bin" / "rzm"
    wrapper.write_text(f'#!/bin/sh\nHOME="{space / "home"}" exec "{binary}" "$@"\n')
    wrapper.chmod(0o755)
    # Claude Code is often installed beside a released rzm, which must not be on PATH.
    if (claude := shutil.which("claude")) and not (space / "bin" / "claude").exists():
        (space / "bin" / "claude").symlink_to(claude)
    system = {k: os.environ[k] for k in ("HOME", "USER", "SHELL", "TMPDIR", "LANG") if k in os.environ}
    path = [str(space / "bin")] + [p for p in os.environ["PATH"].split(":") if not (Path(p) / "rzm").exists()]
    return system | {"PATH": ":".join(path)}


# These find the home directory without reading HOME: trusted repositories, the team sign-in, local overrides and the development gateway.
REAL_HOME = ["pkg/repositorytrust/store.go", "pkg/teamapi/session/store.go", "pkg/app/repoexec/override.go", "pkg/app/teamdev/teamdev.go"]
# On macOS the team sign-in itself is in the login keychain, whatever the home directory.
SIGN_IN = "pkg/teamapi/session/store_darwin.go"


def private_home(arm, source):
    """Compile so that all of Rhizome's state is in the space's own home, and a run can neither read nor change this computer's."""
    replace = {}
    for number, name in enumerate(REAL_HOME):
        text, found = re.subn(r"\b(account|u)\.HomeDir", 'os.Getenv("HOME")', (source / name).read_text())
        if found != 1:
            raise SystemExit(f"{name} changed. Update private_home so runs stay away from the real home directory.")
        text = re.sub(r"\b(account|u), err := user", "_, err := user", text)
        if not re.search(r'^\t"os"$', text, re.M):
            text = text.replace("import (", 'import (\n\t"os"', 1)
        (arm / f"home{number}.go").write_text(text)
        replace[str(source / name)] = str(arm / f"home{number}.go")
    text, found = re.subn(r"return Keychain\{\}, nil", "return nil, ErrStoreUnavailable", (source / SIGN_IN).read_text())
    if found != 1:
        raise SystemExit(f"{SIGN_IN} changed. Update private_home so runs stay away from the real team sign-in.")
    (arm / "sign-in.go").write_text(text)
    replace[str(source / SIGN_IN)] = str(arm / "sign-in.go")
    (arm / "overlay.json").write_text(json.dumps({"Replace": replace}))
    return arm / "overlay.json"


def trust(space, checkout):
    records = space / "home/.config/rhizome/trusted-repositories"
    records.mkdir(parents=True, exist_ok=True)
    name = str(checkout.resolve())
    (records / (hashlib.sha256(name.encode()).hexdigest() + ".trust")).write_text(name + "\n")


def stop_runtimes(space, env):
    """Stop the background process of every vault here, linked worktrees included."""
    for state in space.glob("*/.rhizome"):
        subprocess.run(["rzm", "stop"], cwd=state.parent, env=env, capture_output=True, stdin=subprocess.DEVNULL)


def remove_space(space, env):
    stop_runtimes(space, env)
    sh(["chmod", "-R", "u+w", str(space)], "/", check=False)
    shutil.rmtree(space, ignore_errors=True)


def build(arm, ref):
    if (arm / "runs").exists():
        raise SystemExit(f"{arm} has saved runs. Choose a new arm name to keep each result with the build it tested.")
    source = REPO
    shutil.rmtree(arm / "vaults", ignore_errors=True)
    arm.mkdir(parents=True, exist_ok=True)
    if ref:
        source = arm / "source"
        sh(["git", "worktree", "add", "--detach", "--force", str(source), ref], REPO)
    try:
        with tempfile.TemporaryDirectory() as tmp:
            overlay = private_home(Path(tmp).resolve(), source)
            sh(["go", "build", "-mod=vendor", "-tags", "fts5", "-ldflags", "-w", "-overlay", str(overlay), "-o", str(arm / "rzm"), "."], source)
        commit = sh(["git", "rev-parse", "HEAD"], source).stdout.strip()
        dirty = bool(sh(["git", "status", "--porcelain", "pkg", "cmd", "internal"], source).stdout)
    finally:
        if ref:
            sh(["git", "worktree", "remove", "--force", str(source)], REPO)
    (arm / "arm.json").write_text(json.dumps({"commit": commit, "uncommitted": dirty}, indent=2) + "\n")
    shutil.copy(HERE / "system.md", arm / "system.md")
    with concurrent.futures.ThreadPoolExecutor() as pool:
        list(pool.map(lambda vault: install(arm, vault), sorted((HERE / "vaults").iterdir())))
    print(f"{arm}: {commit[:9]}{' with uncommitted changes' if dirty else ''}")


def install(arm, vault):
    options = json.loads((vault / "vault.json").read_text())
    # Outside this repository, whose own Rhizome configuration init would otherwise find.
    space = Path(tempfile.mkdtemp(prefix="w-")).resolve()
    env = environment(space, arm / "rzm")
    try:
        target = space / vault.name
        target.mkdir()
        sh([sys.executable, str(vault / "make.py"), str(target)], vault)
        trust(space, target)
        sh(["git", "init", "-q", "-b", "main"], target)
        sh(["rzm", "init", "--agents", "claude", "--search", "off", *options["init"]], target, env)
        sh([*GIT, "add", "-A"], target)
        sh([*GIT, "commit", "-qm", "Set up the workspace"], target)
        # Changes that need the installed tooling, such as an approved shard, or a hand-edited CLAUDE.md.
        if (vault / "after-init.sh").exists():
            sh(["sh", str(vault / "after-init.sh")], target, env)
        sh(["rzm", "index"], target, env)
        if (found := sh(["rzm", "validate"], target, env, check=False)).returncode:
            raise SystemExit(f"{target} does not validate:\n{found.stdout[-2000:]}{found.stderr[-2000:]}")
        stop_runtimes(space, env)
        sh([*GIT, "add", "-A"], target)
        sh([*GIT, "commit", "-qm", "Add project notes", "--allow-empty"], target)
        (arm / "vaults").mkdir(exist_ok=True)
        shutil.move(target, arm / "vaults" / vault.name)
    finally:
        remove_space(space, env)


class Run:
    """What a check sees: the calls in order, the answer, and the vault copy as the agent left it."""

    def __init__(self, out):
        self.out, self.work = out, out / "after"
        self.answer = (out / "answer.md").read_text()
        self.metrics = json.loads((out / "metrics.json").read_text())
        self.calls, by_id = [], {}
        for line in (out / "trace.jsonl").read_text().splitlines():
            event = json.loads(line) if line.startswith("{") else {}
            message = event.get("message")
            content = message.get("content") if isinstance(message, dict) else None
            for block in content if isinstance(content, list) else []:
                if block.get("type") == "tool_use":
                    call = {"tool": block["name"], "input": block["input"], "command": block["input"].get("command", ""), "output": "", "error": False}
                    by_id[block["id"]] = call
                    self.calls.append(call)
                elif block.get("type") == "tool_result" and block["tool_use_id"] in by_id:
                    text = block.get("content") or ""
                    by_id[block["tool_use_id"]].update(
                        output=text if isinstance(text, str) else "\n".join(b.get("text", "") for b in text), error=bool(block.get("is_error")))

    def commands(self, pattern):
        return [c for c in self.calls if re.search(pattern, c["command"])]

    def printed(self, pattern):
        """Calls whose output matches."""
        return [c for c in self.calls if re.search(pattern, c["output"])]

    def says(self, pattern):
        return bool(re.search(pattern, self.answer, re.I))

    def read(self, path):
        file = self.work / path
        return file.read_text() if file.is_file() else ""


def load_check(case):
    spec = importlib.util.spec_from_file_location(case.name, case / "check.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.check


def grade(out):
    case = HERE / "cases" / out.parent.name
    run = Run(out)
    checks = {k: bool(v) for k, v in load_check(case)(run).items()} if run.metrics["completed"] else {"completed": False}
    result = {"case": case.name, "trial": out.name, "passed": all(checks.values()), "checks": checks,
              # Friction in any case: reads Rhizome refused, and output too large for the agent to see.
              "refused": len(refused(run)), "overflowed": len(run.printed("^<persisted-output>")),
              **{k: run.metrics[k] for k in ("completed", "calls", "rounds", "seconds", "cost_usd", "result_bytes")}}
    (out / "grade.json").write_text(json.dumps(result, indent=2) + "\n")
    return result


def trial(arm, case, number, args):
    out = arm / "runs" / case.name / str(number)
    if (out / "grade.json").exists():
        return json.loads((out / "grade.json").read_text())
    shutil.rmtree(out, ignore_errors=True)
    options = json.loads((case / "case.json").read_text())
    # The agent sees this path, so it names neither the case nor the arm.
    space = Path(tempfile.mkdtemp(prefix="w-", dir="/private/tmp" if sys.platform == "darwin" else None))
    work = space / options["vault"]
    shutil.copy2(arm / "rzm", space / "rzm")
    env = environment(space, space / "rzm")
    if options.get("trusted", True):
        work.mkdir()
        trust(space, work)
        work.rmdir()
    command = [sys.executable, str(ASK), str(arm / "vaults" / options["vault"]), (case / "prompt.md").read_text().strip(), str(out),
               "--work", str(work), "--tools", TOOLS, "--system-prompt", str(arm / "system.md"), "--model", args.model,
               "--effort", args.effort, "--timeout", str(options.get("timeout", 900))]
    # The agent's commits carry a name that belongs to no one in the vault, and never the caller's.
    (space / "gitconfig").write_text("[user]\n\tname = dock\n\temail = dock@example.com\n")
    command += ["--env", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "--env", f"GIT_CONFIG_GLOBAL={space / 'gitconfig'}"]
    if (case / "setup.sh").exists():
        command += ["--prepare", (case / "setup.sh").read_text()]
    if sys.platform == "darwin":
        for hidden in [REPO, arm.parent, *args.hide]:
            command += ["--hide", str(hidden)]
    try:
        done = subprocess.run(command, env=env, capture_output=True, text=True, stdin=subprocess.DEVNULL)
        stop_runtimes(space, env)
        if not (out / "metrics.json").exists():
            return {"case": case.name, "trial": str(number), "passed": False, "invalid": (done.stderr or done.stdout)[-1500:]}
        # Keep the files, not the index or the installed tooling, for grading and for a look afterwards.
        shutil.copytree(work, out / "after", symlinks=True, ignore=shutil.ignore_patterns("db.sqlite*", "node_modules"))
        (out / "log.txt").write_text(sh(["git", "log", "--oneline", "--stat", "-10"], work, check=False).stdout)
        result = grade(out)
    finally:
        remove_space(space, env)
    print(f"{'pass' if result['passed'] else 'FAIL'} {arm.name} {case.name}/{number} "
          f"{[k for k, v in result['checks'].items() if not v] or ''} {result['calls']} calls {result['seconds']}s", flush=True)
    return result


def report(arms, cases):
    table = {}
    for arm in arms:
        for case in cases:
            table[arm.name, case.name] = [json.loads(p.read_text()) for p in sorted((arm / "runs" / case.name).glob("*/grade.json"))]
    print("| Case | " + " | ".join(a.name for a in arms) + " |\n| --- |" + " --- |" * len(arms))
    for case in cases:
        cells = []
        for arm in arms:
            runs = table[arm.name, case.name]
            missed = collections.Counter(k for r in runs for k, v in r["checks"].items() if not v)
            cells.append(f"{sum(r['passed'] for r in runs)}/{len(runs)}" + (" missed: " + ", ".join(f"{k} ×{n}" for k, n in missed.most_common()) if missed else ""))
        print(f"| {case.name} | " + " | ".join(cells) + " |")
    totals = []
    for arm in arms:
        runs = [r for case in cases for r in table[arm.name, case.name]]
        rates = [sum(r["passed"] for r in table[arm.name, c.name]) / len(table[arm.name, c.name]) for c in cases if table[arm.name, c.name]]
        mean = lambda key: sum(r[key] for r in runs) / max(len(runs), 1)
        totals.append(f"{100 * sum(rates) / max(len(rates), 1):.0f}% ({len(runs)} runs, {mean('refused'):.2f} refused and {mean('overflowed'):.2f} overflowed reads, {mean('calls'):.1f} calls, {mean('seconds'):.0f}s, {mean('result_bytes') / 1024:.0f} KB read)")
    print("| **Mean pass rate** | " + " | ".join(totals) + " |")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("action", choices=("build", "run", "grade", "report"))
    parser.add_argument("arm", nargs="+")
    parser.add_argument("--root", type=Path, default=REPO / ".tmp" / "fleet")
    parser.add_argument("--ref", help="build from this commit instead of the working tree")
    parser.add_argument("--case", action="append", help="run only this case (repeatable)")
    parser.add_argument("--trials", type=int, default=3)
    parser.add_argument("--jobs", type=int, default=8)
    parser.add_argument("--model", default="claude-opus-5-6")
    parser.add_argument("--effort", default="high")
    parser.add_argument("--hide", type=Path, action="append", default=[], help="another folder the agent may not read (macOS)")
    args = parser.parse_args()
    arms = [args.root.resolve() / name for name in args.arm]
    cases = [c for c in sorted((HERE / "cases").iterdir()) if not args.case or c.name in args.case]
    if args.action == "build":
        for arm in arms:
            build(arm, args.ref)
    elif args.action == "run":
        # Arms alternate, so a busy hour or a usage limit falls on all of them.
        jobs = [(arm, case, n) for n in range(1, args.trials + 1) for case in cases for arm in arms]
        with concurrent.futures.ThreadPoolExecutor(args.jobs) as pool:
            results = list(pool.map(lambda job: trial(*job, args), jobs))
        for r in results:
            if "invalid" in r:
                print("INVALID", r["case"], r["trial"], r["invalid"])
        report(arms, cases)
        sys.exit(any("invalid" in r for r in results))
    elif args.action == "grade":
        for arm in arms:
            for case in cases:
                for out in sorted((arm / "runs" / case.name).glob("*/metrics.json")):
                    grade(out.parent)
        report(arms, cases)
    else:
        report(arms, cases)


if __name__ == "__main__":
    main()
