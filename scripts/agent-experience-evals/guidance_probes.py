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

from guidance_ablation import PLAN, ROOT, copy_tree, digest, git, real_tool_path, restore_paths, save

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


def darwin_boot_overlays(repo, scratch, env):
    if sys.platform == "darwin" and "RZM_GUIDANCE_PROBE_SANDBOX" in env:
        replacement = scratch / "boot_identity.go"
        replacement.write_text(
            'package indexlock\n\nfunc runtimeIdentity() (string, error) {\n'
            '    return shortHostname() + ":boot-1", nil\n}\n'
        )
        overlay = scratch / "go-overlay.json"
        overlay.write_text(json.dumps({"Replace": {
            str(repo / "pkg/vault/indexlock/runtime_darwin.go"): str(replacement)
        }}))
        return ["-overlay", str(overlay)]
    return []


def list_properties(repo, scratch, env, spec):
    separate_test = "TestReplayListItemInlinePropertyStaysUnderItem"
    oracle = git(ROOT, "show", f'{spec["reference"]}:pkg/ontology/edit_session_list_item_inline_test.go')
    # Remove the original copy from the reference tree and install exactly the same oracle everywhere.
    old = repo / "pkg/ontology/edit_session_list_item_inline_test.go"
    old.unlink(missing_ok=True)
    oracle_file = old.with_name("replay_list_probe_test.go")
    oracle_file.write_bytes(oracle.replace(b"TestEditSession_ListItemInlinePropertyStaysUnderItem", separate_test.encode()))
    artifact = scratch / "ontology.test"
    overlays = darwin_boot_overlays(repo, scratch, env)
    code, log = call(repo, ["go", "test", "-c", "-p", "4", "-mod=vendor", "-tags=fts5",
                            *overlays, "-o", str(artifact), "./pkg/ontology"], env)
    if code:
        return {"artifact": "compile failed", "artifact_sha256": None, "groups": [False] * 4, "logs": [log]}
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
    if sys.platform == "darwin":
        platform = "darwin"
    elif sys.platform.startswith("linux"):
        platform = "linux"
    else:
        raise RuntimeError(f"unsupported host platform for launcher probe: {sys.platform}")
    fixture = scratch / "Launcher fixture"
    bindir = fixture / "bin" / platform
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


GRAPHQL_TEXT_QUERY_ORACLE = r'''package query

import (
	"context"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func replayTextSelectorEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	notes := map[string]string{
		"notes/meetings/kickoff.md":  "---\ntype: Meeting\nstatus: open\n---\n# Kickoff\nWe reviewed the indemnity clause with legal. The indemnity clause needs another pass.\n",
		"notes/meetings/standup.md":  "---\ntype: Meeting\nstatus: closed\n---\n# Standup\nThe indemnity clause is settled.\n",
		"notes/meetings/retro.md":    "---\ntype: Meeting\nstatus: open\n---\n# Retro\nIndemnity came up, but no clause was discussed.\n",
		"notes/meetings/partial.md":  "---\ntype: Meeting\nstatus: open\n---\n# Partial\nThe standard clause applies here.\n",
		"notes/meetings/planning.md": "---\ntype: Meeting\nstatus: open\n---\n# Planning\nInvoices and billing only.\n",
		"notes/matters/contract.md":  "---\ntype: Matter\nstatus: open\n---\n# Contract\nTrack the indemnity clause.\n",
		"notes/meetings/soc.md":      "---\ntype: Meeting\nstatus: open\n---\n# Audit prep\nThe SOC review is next week.\n",
		"notes/meetings/cafe.md":     "---\ntype: Meeting\nstatus: open\n---\n# Lunch\nThe Cafe\u0301teria opens at noon.\n",
		"notes/meetings/cafe-2.md":   "---\ntype: Meeting\nstatus: open\n---\n# Lunch\nThe Cafe Teria opens at noon.\n",
		"notes/meetings/soc-2.md":    "---\ntype: Meeting\nstatus: open\n---\n# Audit\nSOC 2 evidence is due. Check the H₂O sensor.\n",
	}
	env := newCustomQueryTestEnv(t, `
interface Work {
  status: String
}

type Meeting implements Work @node(paths: ["notes/meetings/*.md"]) {
  status: String
}

type Matter implements Work @node(paths: ["notes/matters/*.md"]) {
  status: String
}
`, notes)
	for path, body := range notes {
		content := body[strings.Index(body[3:], "---")+6:]
		require.NoError(t, env.store.ReplaceIntelDocSections(context.Background(), path, nil, nil, []codeanchor.IntelFTSRow{{
			ItemType: "doc_section", ItemID: path + "#root", Path: path, Body: content,
		}}))
	}
	return env
}

func replayRunTextQuery(t *testing.T, env *queryTestEnv, query string) Result {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, query)
	require.Empty(t, errs)
	require.False(t, prepared.UsesSearch, "text needs no search or embedding runtime")
	require.False(t, prepared.UsesSemantic, "text is lexical, not semantic")
	return Execute(context.Background(), env.deps(nil), env.schema, prepared)
}

func replayResultPaths(rows any) []string {
	var out []string
	for _, row := range rows.([]any) {
		out = append(out, row.(map[string]any)["path"].(string))
	}
	return out
}

func TestReplayGraphQLText_MatchingAndRanking(t *testing.T) {
	env := replayTextSelectorEnv(t)
	result := replayRunTextQuery(t, env, `{ meeting(text: "indemnity clause", first: 10) { path score } }`)
	require.Empty(t, result.Errors)
	rows := result.Data["meeting"].([]any)
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/standup.md", "notes/meetings/retro.md"}, replayResultPaths(rows))
	require.Equal(t, "notes/meetings/kickoff.md", rows[0].(map[string]any)["path"], "repeated terms rank first")
	for _, row := range rows {
		require.Greater(t, row.(map[string]any)["score"].(float64), 0.0)
	}
}

func TestReplayGraphQLText_FiltersSortAndInterfaces(t *testing.T) {
	env := replayTextSelectorEnv(t)
	result := replayRunTextQuery(t, env, `{
	  open: meeting(text: "indemnity clause", first: 10, filters: [{field: "status", op: eq, value: "open"}]) { path }
	  sorted: meeting(text: "indemnity", first: 10, sort: [{field: "path", direction: desc}]) { path }
	  paged: meeting(text: "indemnity", first: 1, offset: 1, sort: [{field: "path", direction: asc}]) { path }
	  work: work(text: "indemnity clause", first: 10, filters: [{field: "status", op: eq, value: "open"}]) { ... on NoteNode { path } }
	}`)
	require.Empty(t, result.Errors)
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/retro.md"}, replayResultPaths(result.Data["open"]))
	require.Equal(t, []string{"notes/meetings/standup.md", "notes/meetings/retro.md", "notes/meetings/kickoff.md"}, replayResultPaths(result.Data["sorted"]))
	require.Equal(t, []string{"notes/meetings/retro.md"}, replayResultPaths(result.Data["paged"]))
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/retro.md", "notes/matters/contract.md"}, replayResultPaths(result.Data["work"]))
	coverage := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
	require.Equal(t, "complete", coverage["open"].Status)
	require.Equal(t, "capped", coverage["paged"].Status)
}

func TestReplayGraphQLText_TokenizationScopingAndValidation(t *testing.T) {
	env := replayTextSelectorEnv(t)
	result := replayRunTextQuery(t, env, `{
	  none: meeting(text: "-- !!", first: 10) { path }
	  short: meeting(text: "SOC 2", first: 10) { path }
	  joined: meeting(text: "soc_2", first: 10) { path }
	  internal: meeting(text: "doc section", first: 10) { path }
	  filename: meeting(text: "kickoff md", first: 10) { path }
	  subscript: meeting(text: "H₂O", first: 10) { path }
	  accent: meeting(text: "Cafe\u0301teria", first: 10) { path }
	  quoted: meeting(text: "\"SOC", first: 10) { path }
	}`)
	require.Empty(t, result.Errors)
	require.Empty(t, result.Data["none"], "text without words matches nothing")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, replayResultPaths(result.Data["short"]), "one-character words are still required")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, replayResultPaths(result.Data["joined"]), "punctuation separates words")
	require.Empty(t, result.Data["internal"], "index metadata columns never match")
	require.Empty(t, result.Data["filename"], "the path column never matches")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, replayResultPaths(result.Data["subscript"]), "words split where the index tokenizer splits them")
	require.Equal(t, []string{"notes/meetings/cafe.md"}, replayResultPaths(result.Data["accent"]), "combining marks stay inside the word")
	require.ElementsMatch(t, []string{"notes/meetings/soc.md", "notes/meetings/soc-2.md"}, replayResultPaths(result.Data["quoted"]), "quotes in the input are literal")

	for _, invalid := range []string{
		`{ meeting(text: "  ") { path } }`,
		`{ meeting(text: "clause", find: "Kickoff") { path } }`,
	} {
		_, errs := Prepare(env.execSchema, invalid)
		require.NotEmpty(t, errs, invalid)
	}
}
'''

GRAPHQL_TEXT_WEB_ORACLE = r'''package web

import (
	"os"
	"path/filepath"
	"testing"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
)

func TestReplayGraphQLText_BypassesReadCache(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(`
type Meeting @node(paths: ["notes/meetings/*.md"]) {
  status: String
}
`), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	execSchema, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	prepared, errs := ontologyquery.Prepare(execSchema, `{ meeting(text: "indemnity clause", first: 10) { path } }`)
	require.Empty(t, errs)
	require.False(t, prepared.UsesSearch)
	require.False(t, prepared.UsesSemantic)
	require.True(t, graphQLReadBypassed(&ontologyDefinitions{schema: schema, exec: execSchema}, prepared))
}
'''


def graphql_text_selector(repo, scratch, env, _spec):
    query_dir = repo / "pkg/ontology/query"
    (query_dir / "query_text_selector_test.go").unlink(missing_ok=True)
    oracle_query = query_dir / "replay_text_probe_test.go"
    oracle_query.write_text(GRAPHQL_TEXT_QUERY_ORACLE)

    web_dir = repo / "pkg/app/web"
    oracle_web = web_dir / "replay_text_cache_probe_test.go"
    oracle_web.write_text(GRAPHQL_TEXT_WEB_ORACLE)

    overlays = darwin_boot_overlays(repo, scratch, env)
    query_bin = scratch / "query.test"
    code, log = call(repo, ["go", "test", "-c", "-p", "4", "-mod=vendor", "-tags=fts5",
                            *overlays, "-o", str(query_bin), "./pkg/ontology/query"], env)
    if code:
        return {"artifact": "compile failed", "artifact_sha256": None, "groups": [False] * 4, "logs": [log]}

    tests = (
        "TestReplayGraphQLText_MatchingAndRanking",
        "TestReplayGraphQLText_FiltersSortAndInterfaces",
        "TestReplayGraphQLText_TokenizationScopingAndValidation",
    )
    output = []
    for name in tests:
        c, l = call(query_dir, [str(query_bin), "-test.run", f"^{name}$", "-test.v"], env)
        output.append((c == 0 and f"--- PASS: {name}" in l, l))

    web_bin = scratch / "web.test"
    wcode, wlog = call(repo, ["go", "test", "-c", "-p", "4", "-mod=vendor", "-tags=fts5",
                              *overlays, "-o", str(web_bin), "./pkg/app/web"], env)
    if wcode == 0:
        c, l = call(web_dir, [str(web_bin), "-test.run", "^TestReplayGraphQLText_BypassesReadCache$", "-test.v"], env)
        cache_ok = c == 0 and "--- PASS: TestReplayGraphQLText_BypassesReadCache" in l
        cache_log = l
    else:
        cache_ok = False
        cache_log = wlog

    skip_pat = "^TestReplayGraphQLText_"
    other_code, other_log = call(query_dir, [str(query_bin), "-test.skip", skip_pat], env)
    output.append((cache_ok and other_code == 0, cache_log + "\n" + other_log))
    return {"artifact": "compiled Go query and web test executables",
            "artifact_sha256": digest(query_bin.read_bytes()),
            "groups": [passed for passed, _ in output],
            "logs": [l for _, l in output]}


PROBES = {
    "list-properties": list_properties,
    "local-binary": local_binary,
    "graphql-text-selector": graphql_text_selector,
}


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
    real_bins = [str(real_tool_path(t).parent) for t in ("go", "node")]
    base["PATH"] = os.pathsep.join(real_bins) + os.pathsep + base.get("PATH", "")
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
    parser.add_argument("--plan", type=Path, default=PLAN)
    args = parser.parse_args()
    controls(args.work.resolve(), json.loads(args.plan.resolve().read_text()))
