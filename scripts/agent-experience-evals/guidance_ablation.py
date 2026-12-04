"""Isolated subscriber runs for guidance-ablation.json. No provider keys."""

from __future__ import annotations

import argparse
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import random
import re
import shutil
import signal
import subprocess
import sys
import time
import uuid

from clean_codex_adapter import _encoded
from codex_adapter import DISABLED_FEATURES

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
PLAN = HERE / "guidance-ablation.json"
AGENT_ROOTS = (".agents/", ".claude/", ".codex/", ".cursor/", ".github/skills/",
               ".github/agents/", ".github/instructions/", ".rhizome/modules/")
INSTRUCTIONS = {"AGENTS.md", "AGENTS.override.md", "CLAUDE.md", "GEMINI.md",
                "WARP.md", "RHIZOME.md", "SKILL.md", ".cursorrules",
                "copilot-instructions.md"}
DOC_EXTENSIONS = {".md", ".mdx", ".mdc", ".rst", ".adoc"}
PRODUCT_DATA = ("testdata/", "vendor/", "licenses/", "tests/integration/",
                "web/tests/", "pkg/vault/changelog/")


def git(repo: Path, *args: str, allowed_failure=False) -> bytes | None:
    env = os.environ | {
        "GIT_AUTHOR_DATE": "2026-12-03T00:00:00Z",
        "GIT_COMMITTER_DATE": "2026-12-03T00:00:00Z",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": "/dev/null",
    }
    process = subprocess.run(
        ["git", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false",
         "-c", "user.name=Rhizome", "-c", "user.email=rhizome@localhost", *args],
        cwd=repo, env=env, capture_output=True, check=False,
    )
    if allowed_failure and process.returncode:
        return None
    process.check_returncode()
    return process.stdout


def tracked(repo: Path, ref="HEAD") -> list[str]:
    output = git(repo, "ls-tree", "-zr", "--name-only", ref)
    return output.decode().rstrip("\0").split("\0")


def guidance(path: str) -> bool:
    base = Path(path)
    if base.name in INSTRUCTIONS or base.suffix == ".mdc":
        return True
    if path.startswith(".claude/skills/") and len(base.parts) == 3:
        return True
    return base.suffix in DOC_EXTENSIONS and not (
        path.startswith(PRODUCT_DATA) or "/testdata/" in path or base.name in
        {"CODE_OF_CONDUCT.md", "SECURITY.md", "THIRD_PARTY_LICENSES.md"}
    )


def domain_guidance(path: str) -> bool:
    parts = Path(path).parts
    if path.startswith((".agents/skills/", ".claude/skills/")):
        return parts[2].endswith("-subsystem") or parts[2] == "derived-work-verification"
    return (path.startswith(("docs/specs/", "docs/reference/subsystems/"))
            or parts[-1] == "CONTEXT.md"
            or (len(parts) > 1 and parts[-1] == "AGENTS.md"
                and "/templates/" not in path))


def lean_init_guidance(path: str) -> bool:
    parts = Path(path).parts
    if path.startswith(".agents/skills/rhizome/"):
        return True
    return (path.startswith(("docs/specs/", "docs/reference/subsystems/", "docs/engineering/"))
            or parts[-1] == "CONTEXT.md")


def arm_b_keep(path: str, plan: dict) -> bool:
    if plan.get("arm_b_mode") == "lean-init":
        return lean_init_guidance(path)
    return domain_guidance(path)


def arm_b_root_text(plan: dict) -> str:
    if plan.get("arm_b_mode") == "lean-init":
        return plan["lean_init"]
    return plan["domain"]


def restore_paths(repo: Path, spec: dict) -> None:
    commit_ref = spec["before"]
    if git(ROOT, "cat-file", "-e", f"{commit_ref}^{{commit}}", allowed_failure=True) is None:
        raise ValueError(f"historical commit {commit_ref} is missing; fetch full history first")
    for relative in spec["paths"]:
        blob = git(ROOT, "show", f"{commit_ref}:{relative}", allowed_failure=True)
        path = repo / relative
        if blob is None:
            path.unlink(missing_ok=True)
        else:
            path.write_bytes(blob)


def commit(repo: Path) -> str:
    git(repo, "init", "-q", "-b", "main")
    git(repo, "add", "-Af", "--", ".")
    git(repo, "commit", "-qm", "Initial checkout")
    if git(repo, "status", "--porcelain", "--untracked-files=all"):
        raise ValueError("starting checkout is dirty")
    return git(repo, "rev-parse", "HEAD").decode().strip()


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def save(path: Path, data: object) -> None:
    path.write_text(json.dumps(data, indent=2, sort_keys=True) + "\n")


def copy_tree(source: Path, destination: Path) -> None:
    destination.parent.mkdir(parents=True)
    if sys.platform == "darwin":
        subprocess.run(["/bin/cp", "-cR", str(source), str(destination)], check=True)
    else:
        shutil.copytree(source, destination, symlinks=True)


def event(run_dir: Path, state: str, **fields) -> None:
    save(run_dir / (state + ".json"), {"at": time.time(), **fields})


def prepare(work: Path, plan: dict, plan_path: Path = PLAN) -> None:
    private = work / "private"
    private.mkdir(mode=0o700)
    baseline = git(ROOT, "rev-parse", plan["baseline"]).decode().strip()
    archive = private / "source.tar"
    with archive.open("wb") as file:
        subprocess.run(["git", "archive", baseline], cwd=ROOT, stdout=file, check=True)
    full = private / "full"
    full.mkdir()
    subprocess.run(["tar", "-xf", str(archive), "-C", str(full)], check=True)
    if plan.get("strip_eval_harness"):
        (full / "docs/reference/analysis/agent-guidance-ablation.md").unlink(missing_ok=True)
        for p in (full / "scripts/agent-experience-evals").glob("guidance*"):
            if p.is_file():
                p.unlink()
    docs = {path for path in tracked(ROOT, baseline) if guidance(path)}
    arm_a_ref = plan.get("arm_a_guidance_ref")
    arm_a_docs: set[str] = set()
    if arm_a_ref:
        arm_a_ref = git(ROOT, "rev-parse", arm_a_ref).decode().strip()
        arm_a_docs = {path for path in tracked(ROOT, arm_a_ref) if guidance(path)}
        docs |= arm_a_docs
    private_seed = uuid.uuid4().hex
    rng = random.Random(plan["seed"])
    matrix = []
    for replicate in range(1, plan["replicates"] + 1):
        wave = [(task, arm) for task in plan["tasks"] for arm in "ABC"]
        rng.shuffle(wave)
        for task, arm in wave:
            label = digest(f"{private_seed}/{replicate}/{task}/{arm}".encode())[:12]
            matrix.append({"run": label, "task": task, "arm": arm, "replicate": replicate})
    for task, spec in plan["tasks"].items():
        identical_code = set()
        for arm in "ABC":
            seed = private / task / arm / "rhizome"
            copy_tree(full, seed)
            if arm == "A" and arm_a_ref:
                for relative in sorted(docs):
                    (seed / relative).unlink(missing_ok=True)
                for relative in sorted(arm_a_docs):
                    if plan.get("strip_eval_harness") and relative == "docs/reference/analysis/agent-guidance-ablation.md":
                        continue
                    blob = git(ROOT, "show", f"{arm_a_ref}:{relative}", allowed_failure=True)
                    if blob is None:
                        continue
                    target = seed / relative
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(blob)
            restore_paths(seed, spec)
            if arm == "C" or (arm == "B" and plan.get("arm_b_mode") != "shipped-init"):
                for relative in sorted(docs):
                    if relative == "AGENTS.md" or (arm == "B" and arm_b_keep(relative, plan)):
                        continue
                    (seed / relative).unlink(missing_ok=True)
                (seed / "AGENTS.md").write_text(arm_b_root_text(plan) if arm == "B" else plan["minimal"])
            checkouts = []
            for row in matrix:
                if (row["task"], row["arm"]) == (task, arm):
                    checkout = work / "work" / row["run"] / "rhizome"
                    copy_tree(seed, checkout)
                    checkouts.append(checkout)
            head = commit(seed)
            for checkout in checkouts:
                if commit(checkout) != head:
                    raise ValueError("candidate commit differs from seed")
            lines = git(seed, "ls-tree", "-rz", "HEAD").split(b"\0")
            code = b"\0".join(line for line in lines if b"\t" in line
                              and line.split(b"\t", 1)[1].decode() not in docs)
            identical_code.add(digest(code))
            exposed = sorted(set(tracked(seed)) & docs)
            information = {
                "commit": head,
                "non_guidance_tree_sha256": digest(code),
                "guidance": exposed,
                "guidance_bytes": sum((seed / path).lstat().st_size for path in exposed),
                "root_bytes": (seed / "AGENTS.md").stat().st_size,
            }
            save(seed.parent / "text.json", information)
        if len(identical_code) != 1:
            raise ValueError(f"conditions for {task} differ in code or fixture data")
    (private / "runs").mkdir()
    save(private / "matrix.json", matrix)
    save(private / "frozen.json", {
        "baseline_commit": baseline,
        "plan_sha256": digest(plan_path.read_bytes()),
        "runner_sha256": digest(Path(__file__).read_bytes()),
    })
    print(f"Prepared {len(matrix)} clean checkouts. Matching non-guidance trees verified.")


def invoke(args: list[str], **kwargs) -> subprocess.CompletedProcess:
    return subprocess.run(args, capture_output=True, text=True, timeout=45, check=True, **kwargs)


def real_tool_path(tool: str) -> Path:
    found = shutil.which(tool)
    if not found:
        raise FileNotFoundError(tool)
    resolved = Path(found).resolve()
    if resolved.name == "mise":
        actual = subprocess.check_output(["mise", "which", tool], text=True).strip()
        return Path(actual).resolve()
    return resolved


class Codex:
    def __init__(self, work: Path, repo: Path, transient: Path, plan: dict, *, readonly=False):
        self.repo = repo.resolve()
        self.editor_home = transient / "client"
        self.editor_home.mkdir(mode=0o700, exist_ok=True)
        self.scratch = transient / "scratch"
        self.scratch.mkdir(mode=0o700, exist_ok=True)
        actual_home = Path(os.environ.get("CODEX_HOME", str(Path.home() / ".codex")))
        cache = self.editor_home / "auth.json"
        if not cache.is_symlink():
            cache.symlink_to(actual_home / "auth.json")
        self.executable = str(Path(shutil.which("codex")).resolve())
        paths = ["/usr/bin", "/bin", "/usr/sbin", "/sbin", "/opt/homebrew/bin",
                 "/Library/Developer/CommandLineTools/usr/bin"]
        runtime = set()
        for tool in ["go", "node", "python3", "rg"]:
            path = real_tool_path(tool).parent
            paths.insert(0, str(path))
            runtime.add(str(path.parent))
        tools = Path("/Library/Developer/CommandLineTools")
        if tools.is_dir():
            paths.insert(0, str(tools / "usr/bin"))
        temp_env = {
            "PATH": os.pathsep.join(dict.fromkeys(paths)), "TMPDIR": str(self.scratch),
            "GOCACHE": str(self.scratch / "go-cache"), "GOMODCACHE": str(self.scratch / "go-mod"),
            "GOTOOLCHAIN": "local", "GOPROXY": "off", "NO_COLOR": "1",
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null",
        }
        if tools.is_dir():
            temp_env.update({
                "DEVELOPER_DIR": str(tools),
                "CC": str(tools / "usr/bin/clang"),
                "CXX": str(tools / "usr/bin/clang++"),
                "SDKROOT": str(tools / "SDKs/MacOSX.sdk"),
            })
        if not readonly and sys.platform == "darwin" and plan.get("worker_darwin_boot_overlay"):
            boot_target = self.repo / "pkg/vault/indexlock/runtime_darwin.go"
            if boot_target.is_file():
                replacement = self.scratch / "boot_identity.go"
                replacement.write_text(
                    'package indexlock\n\nfunc runtimeIdentity() (string, error) {\n'
                    '    return shortHostname() + ":boot-1700000000", nil\n}\n'
                )
                overlay = self.scratch / "go-overlay.json"
                overlay.write_text(json.dumps({"Replace": {str(boot_target): str(replacement)}}))
                temp_env["GOFLAGS"] = f"-overlay={overlay}"
        self.plan = plan
        self.env = temp_env | {"HOME": str(transient), "CODEX_HOME": str(self.editor_home)}
        denied = [work / "private", actual_home, Path.home() / ".agents", Path.home() / ".claude",
                  Path.home() / ".t3", Path.home() / "Developer", self.editor_home]
        denied += [path for path in (work / "work").iterdir() if path != transient]
        fs = {":minimal": "read", str(self.repo): "read" if readonly else "write",
              str(self.scratch): "write", str(self.repo / ".git"): "read"}
        fs.update({path: "read" for path in runtime | {"/opt/homebrew", "/Library/Developer/CommandLineTools"}})
        fs.update({f"{path}{{,/**}}": "deny" for path in denied})
        config = {
            "model": plan["judge_model" if readonly else "worker_model"],
            "model_reasoning_effort": plan["reasoning_effort"], "model_provider": "openai",
            "approval_policy": "never", "default_permissions": "isolated",
            "forced_login_method": "chatgpt", "cli_auth_credentials_store": "file",
            "web_search": "disabled", "allow_login_shell": False,
            "shell_environment_policy.inherit": "none",
            "shell_environment_policy.set": temp_env | {"HOME": str(self.scratch)},
            "permissions.isolated.workspace_roots": {str(self.repo): True},
            "permissions.isolated.filesystem": fs,
            "permissions.isolated.network.enabled": False,
        }
        self.prefix = [self.executable]
        for key, value in config.items():
            self.prefix += ["-c", f"{key}={_encoded(value)}"]
        features = (*DISABLED_FEATURES, "multi_agent_v2", "skill_search")
        for feature in features:
            self.prefix += ["--disable", feature]
        self.prefix += ["--enable", "skip_host_skill_discovery"]
        self.disable_bundled_skills()
        self.readonly = readonly

    def disable_bundled_skills(self) -> bool:
        skills = sorted(self.editor_home.glob("skills/.system/*/SKILL.md"))
        if not skills:
            return False
        self.prefix += ["-c", "skills.config=[" + ",".join(
            "{path=" + json.dumps(str(path)) + ",enabled=false}" for path in skills) + "]"]
        return True

    def probe(self, *args: str) -> str:
        return invoke([*self.prefix, *args], cwd=self.repo, env=self.env).stdout

    def sandbox(self, *command: str) -> list[str]:
        return [*self.prefix, "sandbox", "-P", "isolated", "--include-managed-config",
                "-C", str(self.repo), "--", *command]

    def preflight(self, prompt: str, private: Path) -> dict:
        login = invoke([self.executable, "login", "status"], cwd=self.repo, env=self.env)
        if "Logged in using ChatGPT" not in login.stdout + login.stderr:
            raise ValueError("isolated home did not resolve ChatGPT subscription auth")
        # Confirm real task tools can execute and the evidence and ambient context are denied.
        check = """import pathlib, sys
paths = [pathlib.Path(arg) for arg in sys.argv[1:]]
assert paths[0].read_text()
for path in paths[1:]:
    try:
        with path.open("rb"):
            raise AssertionError("protected fixture was readable")
    except PermissionError:
        pass
"""
        sentinel = self.editor_home / "isolation-sentinel"
        sentinel.touch()
        sibling = next(path for path in (self.repo.parent.parent).iterdir() if path != self.repo.parent)
        access = self.sandbox(shutil.which("python3"), "-c", check, str(self.repo / "AGENTS.md"),
                              str(private / "matrix.json"), str(sentinel), str(sibling / "rhizome/AGENTS.md"))
        invoke(access, cwd=self.repo, env=self.env)
        items = json.loads(self.probe("debug", "prompt-input", prompt))
        # The first local discovery populates a fresh client's bundled skill cache.
        if self.disable_bundled_skills():
            items = json.loads(self.probe("debug", "prompt-input", prompt))
        texts = [part["text"] for item in items for part in item.get("content", [])
                 if "text" in part]
        joined = "\n".join(texts)
        roots = dict(re.findall(r"- `(r\d+)` = `([^`]+)`", joined))
        skills = []
        for alias, suffix in re.findall(r"\(file: (r\d+)/([^\)]+)\)", joined):
            path = Path(roots[alias], suffix).resolve()
            if not path.is_relative_to(self.repo):
                raise ValueError(f"ambient skill listed: {path.name}")
            skills.append(str(path.relative_to(self.repo)))
        ag = [item for item in texts if item.startswith("# AGENTS.md instructions")]
        expected = (self.repo / "AGENTS.md").read_text().strip()
        if len(ag) != 1 or ag[0].split("<INSTRUCTIONS>", 1)[-1].split("</INSTRUCTIONS>", 1)[0].strip() != expected:
            raise ValueError("prompt did not contain exactly the checkout's root instructions")
        if not texts or texts[-1] != prompt or any(marker in joined for marker in
                ("<recommended_plugins>", "## Memory\n", "<app-context>")):
            raise ValueError("unexpected preamble or prompt")
        mcp = json.loads(self.probe("mcp", "list", "--json"))
        if any(entry.get("enabled", True) for entry in mcp):
            raise ValueError("MCP is enabled")
        go_boot_overlay_ok = None
        if not self.readonly and sys.platform == "darwin" and self.plan.get("worker_darwin_boot_overlay"):
            go_exe = str(real_tool_path("go"))
            go_check = self.sandbox(go_exe, "test", "-mod=vendor", "-tags=fts5", "-count=1", "./pkg/vault/indexlock")
            invoke(go_check, cwd=self.repo, env=self.env)
            go_boot_overlay_ok = True
        return {"root_sha256": digest(expected.encode()), "listed_skills": sorted(skills),
                "isolated_auth": True, "sandbox_probe": True, "go_boot_overlay_ok": go_boot_overlay_ok,
                "mcp": [], "prompt_sha256": digest(prompt.encode())}

    def run(self, prompt: str, output: Path, cutoff: int) -> dict:
        cmd = [*self.prefix, "exec", "--ignore-user-config", "--strict-config",
               "--ephemeral", "--json", "-C", str(self.repo), "-"]
        with (output / "events.jsonl").open("w") as events, (output / "stderr.log").open("w") as errors:
            process = subprocess.Popen(cmd, cwd=self.repo, env=self.env, stdin=subprocess.PIPE,
                                       stdout=events, stderr=errors, text=True, start_new_session=True)
            try:
                process.communicate(prompt, timeout=cutoff)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.communicate()
                return {"exit_code": process.returncode, "timed_out": True}
        return {"exit_code": process.returncode, "timed_out": False}


def check_one(work: Path, row: dict, plan: dict) -> dict:
    transient = work / "work" / row["run"]
    private = work / "private"
    output = private / "runs" / row["run"]
    output.mkdir(exist_ok=True)
    repo = transient / "rhizome"
    spec = plan["tasks"][row["task"]]
    if git(repo, "status", "--porcelain", "--untracked-files=all"):
        raise ValueError("non-clean candidate checkout")
    receipt = json.loads((private / row["task"] / row["arm"] / "text.json").read_text())
    if git(repo, "rev-parse", "HEAD").decode().strip() != receipt["commit"]:
        raise ValueError("candidate HEAD differs from frozen seed")
    client = Codex(work, repo, transient, plan)
    preflight = client.preflight(spec["prompt"], private)
    if not preflight["listed_skills"] and row["arm"] == "A":
        raise ValueError("full arm has no skill discovery")
    if plan.get("arm_b_mode") == "lean-init" and row["arm"] == "B" and preflight["listed_skills"] != [".agents/skills/rhizome/SKILL.md"]:
        raise ValueError(f"lean-init arm listed unexpected skills: {preflight['listed_skills']}")
    if plan.get("arm_b_mode") == "shipped-init" and row["arm"] == "B" and not preflight["listed_skills"]:
        raise ValueError("shipped-init arm has no skill discovery")
    if preflight["listed_skills"] and row["arm"] == "C":
        raise ValueError("minimal arm exposes skills")
    event(output, "preflight", **preflight)
    return preflight


def launch_one(work: Path, row: dict, plan: dict) -> None:
    transient = work / "work" / row["run"]
    private = work / "private"
    output = private / "runs" / row["run"]
    try:
        check_one(work, row, plan)
        with (output / "reserved").open("x") as reserved:
            reserved.write(str(time.time()))
        repo = transient / "rhizome"
        client = Codex(work, repo, transient, plan)
        status = client.run(plan["tasks"][row["task"]]["prompt"], output, plan["worker_timeout_seconds"])
        event(output, "finished", **status)
        print(f"{row['run']} {row['task']} {status}", flush=True)
    except (OSError, ValueError, subprocess.SubprocessError, KeyError) as error:
        event(output, "error", error=str(error))
        print(f"{row['run']} preflight or launch error: {type(error).__name__}", flush=True)
        raise


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["prepare", "seal", "preflight", "launch"])
    parser.add_argument("work", type=Path)
    parser.add_argument("--plan", type=Path, default=PLAN)
    args = parser.parse_args()
    work = args.work.resolve()
    plan_path = args.plan.resolve()
    plan = json.loads(plan_path.read_text())
    if args.action == "prepare":
        prepare(work, plan, plan_path)
        return
    frozen = work / "private/frozen.json"
    wanted = json.loads(frozen.read_text())
    actual = {"plan_sha256": digest(plan_path.read_bytes()), "runner_sha256": digest(Path(__file__).read_bytes())}
    if args.action == "seal":
        if wanted["plan_sha256"] != actual["plan_sha256"] or any((work / "private/runs").glob("*/reserved")):
            raise ValueError("cannot revise preflight code after any model starts or change the registered plan")
        save(frozen, wanted | actual)
        return
    if {k: wanted.get(k) for k in actual} != actual:
        raise ValueError("frozen plan or runner changed")
    matrix = json.loads((work / "private/matrix.json").read_text())
    if args.action == "preflight":
        for arm in "ABC":
            row = next(row for row in matrix if row["arm"] == arm)
            try:
                result = check_one(work, row, plan)
            except subprocess.CalledProcessError as error:
                print(error.stderr[-1800:], file=sys.stderr)
                raise
            print(arm, result, flush=True)
        return
    for task in plan["tasks"]:
        before = json.loads((work / "private" / f"{task}-before.json").read_text())
        reference = json.loads((work / "private" / f"{task}-reference.json").read_text())
        if all(before["groups"]) or not all(reference["groups"]):
            raise ValueError(f"probe controls are not valid for {task}")
    with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
        for _ in pool.map(lambda row: launch_one(work, row, plan), matrix):
            pass


if __name__ == "__main__":
    main()
