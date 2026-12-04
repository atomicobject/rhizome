"""Behavioral scoring for the two historical guidance tasks, kept outside workers."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

from guidance_ablation import PLAN, ROOT, copy_tree, digest, git, restore_paths, save

ONTOLOGY_CASES = (
    ("add_after_existing_properties", "add_to_item_without_properties"),
    ("add_to_nested_item", "add_to_nested_item_without_properties_at_end_of_file",
     "add_to_checkbox_item", "add_to_nested_checkbox_item_without_properties"),
    ("add_before_child_items", "add_before_a_paragraph_that_ends_the_list",
     "indent_follows_property_lines,_not_prose", "property-like_text_in_a_code_block_does_not_set_the_indent",
     "property-like_text_in_a_fence_at_the_item's_column_does_not_set_the_indent",
     "column-0_property_from_the_old_writer_is_not_copied", "trailing_spaces_at_end_of_file_stay_on_the_item_line"),
    ("replace_keeps_indentation", "remove_leaves_no_blank_line", "remove_last_property_of_nested_item"),
)


def call(repo, command, env, timeout=360):
    wrapper = env.get("RZM_GUIDANCE_PROBE_SANDBOX")
    process_env = env
    if wrapper:
        env = {key: value for key, value in env.items() if key != "RZM_GUIDANCE_PROBE_SANDBOX"}
        executable = shutil.which(command[0], path=env["PATH"])
        if not executable:
            raise FileNotFoundError(command[0])
        profile = json.loads(wrapper)
        process_env = profile["env"]
        command = [*profile["command"], "/bin/sh", "-c", 'cd "$1" && shift && exec "$@"',
                   "probe", str(repo), "/usr/bin/env", "-i",
                   *(f"{key}={value}" for key, value in env.items()), executable, *command[1:]]
    result = subprocess.run(command, cwd=repo, env=process_env, capture_output=True, text=True,
                            errors="replace", timeout=timeout, check=False)
    return result.returncode, result.stdout + result.stderr


def list_properties(repo, scratch, env, spec):
    separate_test = "TestReplayListItemInlinePropertyStaysUnderItem"
    oracle = git(ROOT, "show", f'{spec["reference"]}:pkg/ontology/edit_session_list_item_inline_test.go')
    # Remove the original copy from the reference tree and install exactly the same oracle everywhere.
    old = repo / "pkg/ontology/edit_session_list_item_inline_test.go"
    old.unlink(missing_ok=True)
    oracle_file = old.with_name("replay_list_probe_test.go")
    oracle_file.write_bytes(oracle.replace(b"TestEditSession_ListItemInlinePropertyStaysUnderItem", separate_test.encode()))
    artifact = scratch / "ontology.test"
    overlays = []
    if sys.platform == "darwin" and "RZM_GUIDANCE_PROBE_SANDBOX" in env:
        # macOS Seatbelt denies the boot-time sysctl. Only the test executable
        # substitutes a fixed boot identity. The Markdown writer stays real.
        replacement = scratch / "boot_identity.go"
        replacement.write_text(
            'package indexlock\n\nfunc runtimeIdentity() (string, error) {\n'
            '    return shortHostname() + ":boot-1", nil\n}\n'
        )
        overlay = scratch / "go-overlay.json"
        overlay.write_text(json.dumps({"Replace": {
            str(repo / "pkg/vault/indexlock/runtime_darwin.go"): str(replacement)
        }}))
        overlays = ["-overlay", str(overlay)]
    code, log = call(repo, ["go", "test", "-c", "-p", "4", "-mod=vendor", "-tags=fts5",
                            *overlays, "-o", str(artifact), "./pkg/ontology"], env)
    if code:
        return {"artifact": "compile failed", "groups": [False] * 4, "logs": [log]}
    output = []
    for names in ONTOLOGY_CASES:
        pattern = "^" + separate_test + "$/^(" + "|".join(map(re.escape, names)) + ")$"
        code, log = call(oracle_file.parent, [str(artifact), "-test.run", pattern, "-test.v"], env)
        seen = {line.removeprefix("=== RUN   " + separate_test + "/") for line in log.splitlines()
                if line.startswith("=== RUN   " + separate_test + "/")}
        output.append((code == 0 and seen == set(names), log))
    other_code, other_log = call(oracle_file.parent, [str(artifact), "-test.skip", "^" + separate_test + "$"], env)
    output[-1] = (output[-1][0] and other_code == 0, output[-1][1] + other_log)
    return {"artifact": "compiled Go test executable", "groups": [passed for passed, _ in output],
            "artifact_sha256": digest(artifact.read_bytes()), "logs": [log for _, log in output]}


def build_paths(repo, env, opts):
    return call(repo, ["make", "-n", "GOOS=darwin", "GOARCH=arm64", *opts], env)


def launcher(repo, scratch, env):
    fixture = scratch / "Launcher fixture"
    bindir = fixture / "bin/darwin"
    scripts = fixture / "scripts"
    bindir.mkdir(parents=True)
    scripts.mkdir()
    shutil.copy2(repo / "scripts/rzm", scripts / "rzm")

    def install(name, marker, age):
        path = bindir / name
        path.write_text(f'#!/bin/sh\nprintf "%s\\n" "{marker}" "$@"\n')
        path.chmod(0o755)
        os.utime(path, (age, age))

    def expect(marker):
        code, log = call(fixture, [str(scripts / "rzm"), "--probe", "one argument"], env)
        return code == 0 and log.splitlines() == [marker, "--probe", "one argument"], log

    install("rzm-cli", "only CLI", 120)
    only_cli = expect("only CLI")
    install("rzm", "newer web", 180)
    newer_web = expect("newer web")
    install("rzm-cli", "newer CLI", 240)
    newer_cli = expect("newer CLI")
    (bindir / "rzm-cli").unlink()
    only_web = expect("newer web")
    runs = (only_cli, newer_web, newer_cli, only_web)
    return all(passed for passed, _ in runs), "".join(log for _, log in runs)


def local_binary(repo, scratch, env, _spec):
    build = ("build", "build-release", "dev-build-backend")
    cli = [build_paths(repo, env, [target, "NO_WEB=1"]) for target in build]
    cli += [build_paths(repo, env, ["build-stripped", "NO_WEB=1"])]
    cli_outputs = ["bin/darwin/rzm-cli"] * len(build) + ["bin/rzm-cli"]
    safe = all(code == 0 and f"-o {expected}" in log and " webui" not in log
               for (code, log), expected in zip(cli, cli_outputs, strict=True))

    normal_code, normal = build_paths(repo, env, ["build"])
    normal_ok = normal_code == 0 and "-o bin/darwin/rzm\n" in normal and " webui" in normal
    chosen, launcher_log = launcher(repo, scratch, env)

    # Execute the actual Make entrypoint with a synthetic compiler. This isolates
    # output routing from dependencies that do not participate in the contract.
    commands = scratch / "tools"
    commands.mkdir()
    fake_go = commands / "go"
    fake_go.write_text("""#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    printf '%s\\n' '#!/bin/sh' 'echo launched' > "$2"
    chmod +x "$2"
    exit 0
  fi
  shift
done
exit 2
""")
    fake_go.chmod(0o755)
    fake_env = env | {"PATH": str(commands) + os.pathsep + env["PATH"]}
    built_logs = []
    for target, name in zip((*build, "build-stripped"), cli_outputs, strict=True):
        output = repo / name
        made, receipt = call(repo, ["make", target, "NO_WEB=1", "GOOS=darwin", "GOARCH=arm64"], fake_env)
        ran = call(repo, [str(output)], env) if output.is_file() else (1, "artifact unavailable")
        safe = safe and made == 0 and ran == (0, "launched\n")
        built_logs.extend((receipt, ran[1]))
        if output.is_file() and target != "dev-build-backend":
            output.unlink()

    blocked = []
    for target, output, override in (
        ("build", "bin/darwin/rzm", "BINARY_NAME=rzm"),
        ("build-release", "bin/darwin/rzm", "BINARY_NAME=rzm"),
        ("build-stripped", "bin/rzm", "BINARY_NAME=rzm"),
        ("dev-build-backend", "bin/darwin/rzm", "DEV_BINARY=bin/darwin/../darwin/rzm"),
    ):
        sentinel = repo / output
        sentinel.parent.mkdir(parents=True, exist_ok=True)
        sentinel.write_bytes(b"existing web binary")
        code, log = call(repo, ["make", target, "NO_WEB=1", "GOOS=darwin", "GOARCH=arm64", override], fake_env)
        preserved = sentinel.is_file() and sentinel.read_bytes() == b"existing web binary"
        blocked.append((code != 0 and preserved, log))
        sentinel.unlink(missing_ok=True)
    guard = all(passed for passed, _ in blocked)

    artifact = repo / "bin/darwin/rzm-cli"
    built = artifact.is_file() and not (artifact.parent / "rzm").exists()
    return {"artifact": "synthetic compiler output from the Make target",
            "artifact_sha256": digest(artifact.read_bytes()) if built else None,
            "groups": [safe and built, guard, chosen, normal_ok],
            "logs": [log for _, log in cli + blocked] + [normal, launcher_log, *built_logs]}


PROBES = {"list-properties": list_properties, "local-binary": local_binary}


def controls(work, plan):
    baseline = work / "private/full"
    for name, spec in plan["tasks"].items():
        for expected in ("before", "reference"):
            with tempfile.TemporaryDirectory(dir=work) as path:
                scratch = Path(path)
                repo = scratch / "src" / "checkout"
                copy_tree(baseline, repo)
                restore_paths(repo, spec | {"before": spec[expected]})
                result = PROBES[name](repo, scratch, probe_env(work), spec)
                save(work / "private" / f"{name}-{expected}.json", result)
                print(name, expected, result["groups"], flush=True)
                if expected == "before" and all(result["groups"]):
                    raise ValueError("probe failed to distinguish the broken checkout")
                if expected == "reference" and not all(result["groups"]):
                    raise ValueError("reference fix failed a probe")


def probe_env(work):
    keep = ("PATH", "TMPDIR", "CC", "CXX", "LANG")
    cache = work / "cache"
    base = {key: os.environ[key] for key in keep if key in os.environ} | {
        "GOCACHE": str(cache / "go"), "GOMODCACHE": str(cache / "module"),
        "GOPROXY": "off", "GOTOOLCHAIN": "local", "GOFLAGS": "-buildvcs=false",
        "GOMAXPROCS": "4", "PYTHONDONTWRITEBYTECODE": "1",
    }
    tools = Path("/Library/Developer/CommandLineTools")
    if tools.is_dir():
        base.update({
            "PATH": str(tools / "usr/bin") + os.pathsep + base["PATH"],
            "DEVELOPER_DIR": str(tools),
            "CC": str(tools / "usr/bin/clang"),
            "CXX": str(tools / "usr/bin/clang++"),
            "SDKROOT": str(tools / "SDKs/MacOSX.sdk"),
        })
    return base


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("work", type=Path)
    args = parser.parse_args()
    controls(args.work.resolve(), json.loads(PLAN.read_text()))
