#!/usr/bin/env node
/**
 * Standalone KB index action: runs `rzm index` in the repository root.
 *
 *   index.mjs     prints {ok, indexed, root}. $RZM picks the binary (default `rzm`)
 */
import { execFileSync } from 'node:child_process';
import { realpathSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { askedForHelp } from './lib/help.mjs';

export function runIndex(root = process.cwd()) {
  const absRoot = resolve(root);
  const rzmBin = process.env.RZM || 'rzm';
  execFileSync(rzmBin, ['index'], {
    cwd: absRoot,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  return { ok: true, indexed: true, root: absRoot };
}

function isDirectMain() {
  if (!process.argv[1]) return false;
  try {
    const selfUrl = pathToFileURL(realpathSync(fileURLToPath(import.meta.url))).href;
    const argUrl = pathToFileURL(realpathSync(process.argv[1])).href;
    return process.platform === 'win32'
      ? selfUrl.toLowerCase() === argUrl.toLowerCase()
      : selfUrl === argUrl;
  } catch {
    return false;
  }
}

if (isDirectMain() && !askedForHelp(import.meta.url)) {
  try {
    const result = runIndex(process.cwd());
    process.stdout.write(`${JSON.stringify(result)}\n`);
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    process.stdout.write(`${JSON.stringify({ ok: false, indexed: false, error: message })}\n`);
    process.stderr.write(`${message}\n`);
    process.exitCode = 1;
  }
}
