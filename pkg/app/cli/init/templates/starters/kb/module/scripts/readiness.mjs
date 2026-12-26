#!/usr/bin/env node
/**
 * Standalone Knowledge Base readiness assessment for Rhizome module lifecycle.
 *
 *   readiness.mjs     prints {next, reason, ...} for the repository in the current directory
 *
 * Zero dependency on `bindings/`, `.kb/config/vault.md`, or `uv`.
 */
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { check as prerequisites } from './check.mjs';
import { askedForHelp } from './lib/help.mjs';

const retry = { kind: 'retry', label: 'Retry' };
const blocked = (reason, recovery = [retry]) => ({ next: 'blocked', reason, recovery });

export async function assess(root, { preflight = prerequisites } = {}) {
  const report = await preflight(root);
  const rows = report?.checks ?? [];

  const fatal = rows.filter(
    (c) =>
      ['starter installed', 'ao-kb migration', 'knowledge bindings', 'model graph'].includes(c.name) &&
      ['error', 'unsupported'].includes(c.status),
  );
  if (fatal.length) {
    const paths = [...new Set(fatal.map((c) => c.path).filter(Boolean))];
    return blocked(
      fatal.map((c) => c.message).join('\n'),
      [
        ...(paths.length ? [{ kind: 'review', label: 'Review prerequisite files', paths }] : []),
        retry,
      ],
    );
  }

  const migrationWarning = rows.find((c) => c.name === 'ao-kb migration' && c.status === 'warning');
  const reason = migrationWarning
    ? `Standalone Knowledge Base is ready (static schema active; model/**/*.yaml discovered automatically). Warning: ${migrationWarning.message}`
    : 'Standalone Knowledge Base is ready (static schema active; model/**/*.yaml discovered automatically).';

  return {
    next: 'ready',
    reason,
    includes: [],
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href && !askedForHelp(import.meta.url)) {
  try {
    console.log(JSON.stringify(await assess(process.cwd())));
  } catch (error) {
    console.log(JSON.stringify(blocked(error.message)));
  }
}
