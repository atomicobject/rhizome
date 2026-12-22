#!/usr/bin/env node
// The friction report (SPEC-0124 US7): open fix, guard, and ask findings and
// pending proposals, ranked by the agent effort behind them, and completed
// findings marked resolved or recurring. It reads only local state and
// tracked notes, makes no model calls, and shows no transcript text.
//
//   report.mjs [--state DIR]
//
// Recurrence comes from the last mine run, which records the episodes that
// matched each finding; `checkedThrough` says when that was.

import { pathToFileURL } from "node:url";
import { existsSync, readdirSync, realpathSync } from "node:fs";
import { resolve } from "node:path";
import { pending } from "./lib/approvals.mjs";
import { loadFindings } from "./lib/findings.mjs";
import { repoRoot } from "./lib/shards.mjs";
import { openState, taskTestState } from "./lib/state.mjs";
import { verificationStatus } from "./lib/verification-queue.mjs";

const day = (ts) => String(ts ?? "").slice(0, 10) || null;

// Run outcomes and the current queue are separate: a completed historical
// run may have held candidates that still need evidence verification.
function miningReport(root, store, state) {
  const dir = store.path("runs");
  const manifests = existsSync(dir) ? readdirSync(dir).sort().reverse() : [];
  const m = manifests.map((id) => store.read(`runs/${id}/manifest.json`, null)).find(Boolean);
  return {
    store: { root: realpathSync.native(root), path: resolve(store.dir), mode: taskTestState() ? "task-test" : state ? "isolated" : "repository" },
    lastRun: m ? {
      run: m.id, status: m.status,
      // Mining holds the lock from start to finish, so an unfinished run without it was interrupted.
      running: ["open", "stopped"].includes(m.status) && store.locked(),
      startedAt: m.startedAt ?? null, finishedAt: m.finishedAt ?? null,
      spend: m.spend ?? null,
      stoppedReason: m.stoppedReason ?? null, stoppedMessage: m.stoppedMessage ?? null,
      report: m.report ?? null,
    } : null,
    verification: verificationStatus(root, store, m, { reason: m?.status === "stopped" ? m.stoppedReason : undefined }),
  };
}

function effort(families, evidence) {
  const days = evidence.map((e) => day(e.ts)).filter(Boolean).sort();
  return { families, sessions: new Set(evidence.map((e) => e.session)).size, toolCalls: evidence.reduce((t, e) => t + (e.toolCalls ?? 0), 0), firstSeen: days[0] ?? null, lastSeen: days.at(-1) ?? null };
}

export function report({ root = repoRoot(), state } = {}) {
  const store = openState(root, { state });
  const record = store.read("findings.json", {});
  const links = store.read("finding-links.json", {});
  const open = [];
  const completed = [];
  for (const f of loadFindings(root)) {
    const r = record[f.path]?.completedAt === f.completedAt ? record[f.path] : null;
    if (f.open) {
      // Approved evidence plus the episodes mining matched since approval.
      // Families are a union of identities where this checkout approved the
      // finding. Without those identities (a teammate's finding, or one
      // approved before they were recorded) later families may repeat counted
      // ones, so the count is the larger of the two and says it is approximate.
      const later = (r?.episodes ?? []).filter((e) => !f.evidence.some((x) => x.episode === e.id));
      const known = links[f.path]?.families;
      const laterFamilies = new Set(later.map((e) => e.family));
      const families = known ? new Set([...known, ...laterFamilies]).size : Math.max(f.families, laterFamilies.size);
      const approximate = known ? {} : { familiesApproximate: true };
      open.push({ finding: f.path, response: f.response, statement: f.statement, ...effort(families, [...f.evidence, ...later]), ...approximate });
    } else {
      const episodes = (r?.episodes ?? []).map((e) => ({ id: e.id, date: day(e.ts) }));
      completed.push({ finding: f.path, response: f.response, statement: f.statement, completedOn: day(f.completedAt), status: episodes.length ? "recurring" : "resolved", episodes, checkedThrough: day(r?.checkedAt) });
    }
  }
  for (const p of pending(store, root)) open.push({ proposal: p.cluster, response: p.response ?? null, statement: p.statement, ...effort(p.families ?? 0, p.evidence ?? []) });
  open.sort((a, b) => b.families - a.families || b.sessions - a.sessions || b.toolCalls - a.toolCalls);
  completed.sort((a, b) => (a.status === b.status ? 0 : a.status === "recurring" ? -1 : 1));
  return { open, completed, mining: miningReport(root, store, state) };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const k = process.argv.indexOf("--state");
  console.log(JSON.stringify(report({ state: k > 0 ? process.argv[k + 1] : undefined }), null, 2));
}
