#!/usr/bin/env node
// Find the approved context shards for a task, files, or a command
// (SPEC-0124 US3). Only current shards are returned: a shard whose content no
// longer matches its approved hash, or whose files changed since it was
// verified, is withheld until it is renewed or revised.
//
//   lookup.mjs [--files PATH...] [--command "CMD"] [--task "TEXT"] [--skip N] [--json]
//
// At most five shards (about 4,000 characters), rules first. Shards with no
// patterns always apply. --skip N leaves out the first N matches, to see the
// ones past the limit. Run from anywhere inside the repository.
//
// A task is ranked by Rhizome search. With five shards or fewer it lists them
// all, and when search fails it ranks them by the words they share with the
// task, so a missing index never hides a rule.

import { execFileSync } from "node:child_process";
import { resolveRzm } from "./lib/calls.mjs";
import { pathToFileURL } from "node:url";
import { relativize, shellPaths } from "./lib/paths.mjs";
import { MAX_SHARDS, SHARD_DIR, loadShards, repoRoot, selectShards } from "./lib/shards.mjs";
import { taskTestState } from "./lib/state.mjs";

export { MAX_CHARS, MAX_SHARDS } from "./lib/shards.mjs";

function args(argv) {
  const out = { files: [] };
  for (let k = 0; k < argv.length; k++) {
    const a = argv[k];
    if (a === "--files") while (argv[k + 1] && !argv[k + 1].startsWith("--")) out.files.push(argv[++k]);
    else if (a === "--json") out.json = true;
    else if (a.startsWith("--")) out[a.slice(2)] = argv[++k];
  }
  return out;
}

// Shard paths Rhizome search ranks for a task. Throws when search does not run.
function searchShards(root, task) {
  const out = execFileSync(resolveRzm(root), ["search", "-n", "20", "--raw", "--", task], { cwd: root, encoding: "utf8", timeout: 20000, stdio: ["ignore", "pipe", "pipe"] });
  return [...out.matchAll(/\((docs\/memory\/context-shards\/[^)]+\.md)\)/g)].map((m) => m[1]);
}

// Why search did not run, in one short line: never its usage text.
function searchError(err) {
  if (err.code === "ETIMEDOUT") return "search timed out";
  if (err.code === "ENOENT") return "rzm not found";
  const lines = String(err.stderr || err.message).split("\n").map((l) => l.trim()).filter(Boolean);
  const line = (lines.find((l) => /^Error: \S/.test(l)) ?? lines[0] ?? "search failed").replace(/^Error: /, "");
  return line.length > 160 ? `${line.slice(0, 157)}...` : line;
}

const COMMON = new Set("all and any are before but can for from has have into its must not only should that the then this use was when with you".split(" "));
// The words that tell one text from another, without endings: "prices" and "price" are one word.
const words = (text) => new Set((text.toLowerCase().match(/[a-z0-9]{3,}/g) ?? []).filter((w) => !COMMON.has(w)).map((w) => w.replace(/(?:ing|ed|es|e|s)$/, "")));

// The shards that share the most telling words with the task, best first. A
// word most shards use says little, so each counts by its rarity.
export function rankByWords(shards, task) {
  const docs = shards.map((s) => ({ path: s.path, words: words([s.statement, s.why, s.target, ...s.appliesTo, ...s.commands].join(" ")) }));
  const asked = [...words(task)].map((w) => [w, docs.filter((d) => d.words.has(w)).length]).filter(([, n]) => n);
  return docs
    .map((d) => ({ path: d.path, score: asked.reduce((sum, [w, n]) => sum + (d.words.has(w) ? Math.log(1 + docs.length / n) : 0), 0) }))
    .filter((d) => d.score > 0)
    .sort((a, b) => b.score - a.score)
    .slice(0, 2 * MAX_SHARDS)
    .map((d) => d.path);
}

export function lookup({ root, files = [], command, task, skip = 0, search = searchShards }) {
  taskTestState();
  const paths = files.map((f) => relativize(f, root, true)).filter(Boolean);
  if (command) {
    const p = shellPaths(command, root, true);
    paths.push(...p.reads, ...p.edits);
  }
  let all = loadShards(root);
  let ranked = [];
  let searchFailed;
  if (task && all.length <= MAX_SHARDS) ranked = all.map((s) => s.path);
  else if (task) {
    try {
      ranked = search(root, task);
    } catch (err) {
      searchFailed = searchError(err);
      ranked = rankByWords(all, task);
    }
    all = loadShards(root); // a shard can be retired while search runs
  }
  const { shards, omitted, withheld } = selectShards({ root, paths, command, ranked, skip, shards: all });
  return { shards, omitted, withheld, stored: all.length, ...(searchFailed ? { searchFailed } : {}) };
}

// What to print when nothing is returned: an empty store, a search that did
// not run, and a real miss are different answers.
function nothing({ stored, searchFailed, withheld }, skip, task) {
  if (!stored) return "This repository has no context shards yet, so no lookup can match. No need to run it again.";
  if (withheld.length || skip) return "No current context shards match.";
  if (searchFailed) return `None of the ${stored} context shards shares a telling word with the task; read ${SHARD_DIR}/ if one may apply.`;
  return `No current context shards match.${task ? "" : ` The repository has ${stored}; --task "TEXT" finds one that names other files or commands.`}`;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const a = args(process.argv.slice(2));
  const skip = Number(a.skip) || 0;
  const result = lookup({ root: repoRoot(), files: a.files, command: a.command, task: a.task, skip });
  if (a.json) console.log(JSON.stringify(result, null, 2));
  else {
    if (result.searchFailed) console.log(`(search failed: ${result.searchFailed}; shards ranked by the words they share with the task)`);
    console.log(result.shards.length ? result.shards.map((s) => s.text).join("\n") : nothing(result, skip, a.task));
    if (a.task && result.shards.length && result.stored <= MAX_SHARDS && !result.omitted && !skip) console.log("(That is every current context shard in this repository, whatever the task.)");
    if (result.omitted) console.log(`(${result.omitted} more matched; run again with --skip ${skip + result.shards.length} to see them)`);
    if (result.withheld.length) console.log(`(${result.withheld.length} matching shard(s) withheld until re-verified; see \`shards.mjs check\`)`);
  }
}
