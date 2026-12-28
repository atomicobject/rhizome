#!/usr/bin/env node
/**
 * KB Passage Quote Hash Verifier & Calculator (SPEC-0144 v5).
 *
 * Verifies and computes exact KB SHA-256 passage quote hashes across both
 * Markdown assertions (`assertions/**\/*.md`) and structured YAML `KbClaim`s
 * (`model/**\/*.yaml`, `products/*\/model/**\/*.yaml`).
 *
 *   verify-quotes.mjs [--product SLUG] [--model-only] [--strict] [--baseline FILE]
 *                         prints a report of every citation. --strict exits 1 and names each quote that
 *                         changed or cannot be found in its source. A locator this check cannot read,
 *                         such as a timestamp, is reported and does not fail.
 *                         --baseline takes an earlier report of this command, saved to FILE. Only
 *                         failures it does not have count, and `sinceBaseline` lists both kinds.
 *   verify-quotes.mjs --compute --source SOURCE --locator LOCATOR
 *                         prints one passage and its quote_hash
 *
 * Plain Node 22.0+ with zero third-party npm packages. --root DIR reads another checkout. The same
 * options also work as a JSON object on stdin.
 */
import { createHash } from 'node:crypto';
import { readFileSync, realpathSync } from 'node:fs';
import { readFile, readdir, realpath, lstat } from 'node:fs/promises';
import { basename, join, relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import {
  RAW_EVIDENCE_PATH,
  TEXT_FILE_EXT,
  linkReference,
  noteBody,
  normalizePassageText,
  resolvePassage,
  safeLocalPath,
  selectLocator,
  sourceReference,
} from './lib/locators-core.mjs';
import { judge } from './lib/baseline.mjs';
import { askedForHelp } from './lib/help.mjs';
import { inSelectedProductScope } from './lib/modeling-core.mjs';
import { findUnquotedColon, parseModelYaml, stripInlineComment } from './lib/model-yaml.mjs';

/**
 * Exact KB SHA-256 passage quote hash.
 */
export function computeQuoteHash(passage) {
  return `sha256:${createHash('sha256').update(normalizePassageText(passage), 'utf8').digest('hex')}`;
}

function splitFlowItems(inner) {
  const parts = [];
  let cur = '';
  let depthBracket = 0;
  let depthBrace = 0;
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < inner.length; i++) {
    const ch = inner[i];
    if (inDouble) {
      cur += ch;
      if (ch === '\\' && i + 1 < inner.length) { cur += inner[++i]; continue; }
      if (ch === '"') inDouble = false;
      continue;
    }
    if (inSingle) {
      cur += ch;
      if (ch === "'") {
        if (inner[i + 1] === "'") { cur += inner[++i]; continue; }
        inSingle = false;
      }
      continue;
    }
    if (ch === '"') { inDouble = true; cur += ch; continue; }
    if (ch === "'") { inSingle = true; cur += ch; continue; }
    if (ch === '[') depthBracket++;
    else if (ch === ']') depthBracket--;
    else if (ch === '{') depthBrace++;
    else if (ch === '}') depthBrace--;
    else if (ch === ',' && depthBracket === 0 && depthBrace === 0) {
      parts.push(cur.trim());
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (cur.trim() !== '') parts.push(cur.trim());
  return parts;
}

function parseScalar(raw) {
  const s = stripInlineComment(raw).trim();
  if (s === '' || s === 'null' || s === '~') return null;
  if (s === 'true') return true;
  if (s === 'false') return false;
  if (s.startsWith('"') && s.endsWith('"') && s.length >= 2) {
    try { return JSON.parse(s); } catch { return s.slice(1, -1); }
  }
  if (s.startsWith("'") && s.endsWith("'") && s.length >= 2) {
    return s.slice(1, -1).replace(/''/g, "'");
  }
  if (s.startsWith('[') && s.endsWith(']')) {
    const inner = s.slice(1, -1).trim();
    if (!inner) return [];
    return splitFlowItems(inner).map(parseScalar);
  }
  if (s.startsWith('{') && s.endsWith('}')) {
    const inner = s.slice(1, -1).trim();
    if (!inner) return {};
    const obj = {};
    for (const part of splitFlowItems(inner)) {
      const idx = findUnquotedColon(part);
      if (idx === -1) continue;
      const k = String(parseScalar(part.slice(0, idx)));
      const v = parseScalar(part.slice(idx + 1));
      obj[k] = v;
    }
    return obj;
  }
  if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?$/.test(s)) return Number(s);
  return s;
}

function parseFrontmatterFields(text) {
  const rawLines = String(text ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').split('\n');
  const lines = [];
  for (let i = 0; i < rawLines.length; i++) {
    const line = rawLines[i];
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    if (trimmed === '---' || trimmed === '...') continue;
    const indent = line.length - line.trimStart().length;
    lines.push({ indent, text: trimmed, raw: line, lineNo: i });
  }

  function readBlockScalar(startRawIdx, parentIndent, style) {
    const folded = style.startsWith('>');
    const chomp = style.endsWith('-') ? 'strip' : style.endsWith('+') ? 'keep' : 'clip';
    const collected = [];
    let blockIndent = null;
    let i = startRawIdx + 1;
    for (; i < rawLines.length; i++) {
      const l = rawLines[i];
      if (l.trim() === '') {
        collected.push('');
        continue;
      }
      const ind = l.length - l.trimStart().length;
      if (ind <= parentIndent) break;
      if (blockIndent === null) blockIndent = ind;
      collected.push(l.slice(Math.min(ind, blockIndent)));
    }
    while (collected.length > 0 && collected[collected.length - 1] === '' && chomp !== 'keep') {
      collected.pop();
    }
    const joined = folded ? collected.join(' ') : collected.join('\n');
    const result = chomp === 'strip' ? joined : joined + (collected.length ? '\n' : '');
    return { value: result, nextRawIdx: i };
  }

  function collectFlowSequence(startIdx, initialText) {
    let buf = '';
    let depth = 0;
    let inSingle = false;
    let inDouble = false;
    for (let li = startIdx; li < lines.length; li++) {
      const chunk = li === startIdx ? initialText : lines[li].text;
      for (let j = 0; j < chunk.length; j++) {
        const ch = chunk[j];
        if (inDouble) {
          buf += ch;
          if (ch === '\\' && j + 1 < chunk.length) { buf += chunk[++j]; continue; }
          if (ch === '"') inDouble = false;
          continue;
        }
        if (inSingle) {
          buf += ch;
          if (ch === "'") {
            if (chunk[j + 1] === "'") { buf += chunk[++j]; continue; }
            inSingle = false;
          }
          continue;
        }
        if (ch === '#' && (j === 0 || /\s/.test(chunk[j - 1]))) break;
        if (ch === '"') { inDouble = true; buf += ch; continue; }
        if (ch === "'") { inSingle = true; buf += ch; continue; }
        if (ch === '[') depth++;
        else if (ch === ']') {
          depth--;
          buf += ch;
          if (depth === 0) return { text: buf, next: li + 1, closed: true };
          if (depth < 0) return { text: buf, next: li + 1, closed: false };
          continue;
        }
        buf += ch;
      }
      buf += ' ';
    }
    return { text: buf, next: lines.length, closed: false };
  }

  function parseBlock(idx, minIndent) {
    if (idx >= lines.length || lines[idx].indent < minIndent) {
      return { value: null, next: idx };
    }
    const baseIndent = lines[idx].indent;
    const isSeq = lines[idx].text === '-' || lines[idx].text.startsWith('- ');
    if (isSeq) {
      const arr = [];
      let i = idx;
      while (i < lines.length && lines[i].indent === baseIndent) {
        const t = lines[i].text;
        if (!(t === '-' || t.startsWith('- '))) break;
        const rest = t === '-' ? '' : t.slice(2);
        const strippedRest = stripInlineComment(rest).trim();
        if (!strippedRest) {
          const child = parseBlock(i + 1, baseIndent + 1);
          arr.push(child.value);
          i = child.next;
          continue;
        }
        const colonIdx = findUnquotedColon(rest);
        if (colonIdx !== -1 && !strippedRest.startsWith('{') && !strippedRest.startsWith('[') && !strippedRest.startsWith('"') && !strippedRest.startsWith("'")) {
          // Inline mapping inside sequence item: `- key: value`
          const obj = {};
          const key = String(parseScalar(rest.slice(0, colonIdx)));
          const valRaw = rest.slice(colonIdx + 1).trim();
          const itemPropIndent = baseIndent + 2;
          const valNoComment = stripInlineComment(valRaw).trim();
          if (/^[|>][+-]?$/.test(valNoComment)) {
            const blk = readBlockScalar(lines[i].lineNo, itemPropIndent, valNoComment);
            obj[key] = blk.value;
            i++;
            while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
          } else if (valNoComment === '') {
            const child = parseBlock(i + 1, itemPropIndent + 1);
            obj[key] = child.value;
            i = child.next;
          } else {
            obj[key] = parseScalar(valRaw);
            i++;
          }
          // Parse remaining keys belonging to this mapping item.
          while (i < lines.length && lines[i].indent >= itemPropIndent) {
            if (lines[i].indent > itemPropIndent) break;
            const cIdx = findUnquotedColon(lines[i].text);
            if (cIdx === -1) break;
            const k2 = String(parseScalar(lines[i].text.slice(0, cIdx)));
            const v2Raw = lines[i].text.slice(cIdx + 1).trim();
            const v2NoComment = stripInlineComment(v2Raw).trim();
            if (/^[|>][+-]?$/.test(v2NoComment)) {
              const blk = readBlockScalar(lines[i].lineNo, lines[i].indent, v2NoComment);
              obj[k2] = blk.value;
              i++;
              while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
            } else if (v2NoComment === '') {
              const child = parseBlock(i + 1, lines[i].indent + 1);
              obj[k2] = child.value;
              i = child.next;
            } else {
              obj[k2] = parseScalar(v2Raw);
              i++;
            }
          }
          arr.push(obj);
        } else {
          arr.push(parseScalar(rest));
          i++;
        }
      }
      return { value: arr, next: i };
    }

    // Mapping
    const obj = {};
    let i = idx;
    while (i < lines.length && lines[i].indent === baseIndent) {
      const line = lines[i];
      if (line.text === '-' || line.text.startsWith('- ')) break;
      const cIdx = findUnquotedColon(line.text);
      if (cIdx === -1) { i++; continue; }
      const key = String(parseScalar(line.text.slice(0, cIdx)));
      const valRaw = line.text.slice(cIdx + 1).trim();
      const valNoComment = stripInlineComment(valRaw).trim();
      if (/^[|>][+-]?$/.test(valNoComment)) {
        const blk = readBlockScalar(line.lineNo, baseIndent, valNoComment);
        obj[key] = blk.value;
        i++;
        while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
      } else if (valNoComment.startsWith('[') && !valNoComment.endsWith(']')) {
        const seq = collectFlowSequence(i, valRaw);
        obj[key] = seq.closed ? parseScalar(seq.text) : null;
        i = seq.next;
      } else if (valNoComment === '') {
        if (i + 1 < lines.length && lines[i + 1].indent >= baseIndent) {
          const nextTrimmed = stripInlineComment(lines[i + 1].text).trim();
          if (lines[i + 1].indent > baseIndent && nextTrimmed.startsWith('[')) {
            const seq = collectFlowSequence(i + 1, lines[i + 1].text);
            obj[key] = seq.closed ? parseScalar(seq.text) : null;
            i = seq.next;
            continue;
          }
          const nextIsSameIndentSeq =
            lines[i + 1].indent === baseIndent &&
            (lines[i + 1].text === '-' || lines[i + 1].text.startsWith('- '));
          if (lines[i + 1].indent > baseIndent || nextIsSameIndentSeq) {
            const child = parseBlock(i + 1, nextIsSameIndentSeq ? baseIndent : baseIndent + 1);
            obj[key] = child.value;
            i = child.next;
            continue;
          }
        }
        obj[key] = null;
        i++;
      } else {
        obj[key] = parseScalar(valRaw);
        i++;
      }
    }
    return { value: obj, next: i };
  }

  if (lines.length === 0) return {};
  return parseBlock(0, 0).value ?? {};
}

function parseStrictProductScalar(raw) {
  const s = stripInlineComment(raw).trim();
  if (!s) return { ok: false };
  if (s.startsWith('"')) {
    try {
      const val = JSON.parse(s);
      if (typeof val === 'string') return { ok: true, value: val.trim() };
      return { ok: false };
    } catch {
      return { ok: false };
    }
  }
  if (s.startsWith("'")) {
    if (s.length < 2 || !s.endsWith("'")) return { ok: false };
    let closeIdx = -1;
    for (let i = 1; i < s.length; i++) {
      if (s[i] === "'") {
        if (s[i + 1] === "'") { i++; continue; }
        closeIdx = i;
        break;
      }
    }
    if (closeIdx !== s.length - 1) return { ok: false };
    return { ok: true, value: s.slice(1, -1).replace(/''/g, "'").trim() };
  }
  // Reject YAML node properties, collections, block scalars, or mapping colons so complex YAML fails closed.
  if (/^[&*!\[{|>?%]/.test(s)) return { ok: false };
  if (findUnquotedColon(s) !== -1) return { ok: false };
  if (s === 'null' || s === '~') return { ok: false };
  return { ok: true, value: s };
}

/**
 * Strictly parses a top-level `products:` frontmatter declaration supporting:
 * - single-line flow lists (`products: [alpha, beta]`)
 * - indented multiline flow lists (`products: [\n  "beta"\n]` and `products:\n  [\n    "beta"\n  ]`)
 * - block lists (`products:\n  - beta`)
 * - scalar strings (`products: beta`)
 *
 * Fails closed (`{ present: true, parsed: false, unreadable: true, products: null }`) whenever
 * `products:` is present with a non-empty value that cannot be parsed cleanly.
 */
export function parseFrontmatterProducts(frontmatterText) {
  const rawLines = String(frontmatterText ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').split('\n');
  const nextContentIdx = (fromIdx) => {
    for (let i = fromIdx; i < rawLines.length; i++) {
      const t = rawLines[i].trim();
      if (!t || t.startsWith('#')) continue;
      return i;
    }
    return -1;
  };

  const parseFlowListFromLines = (startLineIdx, initialText) => {
    let buf = '';
    let depthBracket = 0;
    let depthBrace = 0;
    let inSingle = false;
    let inDouble = false;
    let closed = false;
    let trailingGarbage = false;

    for (let li = startLineIdx; li < rawLines.length; li++) {
      const chunk = li === startLineIdx ? initialText : rawLines[li];
      for (let j = 0; j < chunk.length; j++) {
        const ch = chunk[j];
        if (inDouble) {
          buf += ch;
          if (ch === '\\' && j + 1 < chunk.length) { buf += chunk[++j]; continue; }
          if (ch === '"') inDouble = false;
          continue;
        }
        if (inSingle) {
          buf += ch;
          if (ch === "'") {
            if (chunk[j + 1] === "'") { buf += chunk[++j]; continue; }
            inSingle = false;
          }
          continue;
        }
        if (ch === '#' && (j === 0 || /\s/.test(chunk[j - 1]))) break;
        if (ch === '"') { inDouble = true; buf += ch; continue; }
        if (ch === "'") { inSingle = true; buf += ch; continue; }
        if (ch === '[') { depthBracket++; buf += ch; continue; }
        if (ch === ']') {
          depthBracket--;
          buf += ch;
          if (depthBracket < 0) return { ok: false, nextIdx: li + 1 };
          if (depthBracket === 0) {
            const after = stripInlineComment(chunk.slice(j + 1)).trim();
            if (after !== '') trailingGarbage = true;
            closed = true;
            break;
          }
          continue;
        }
        if (ch === '{') { depthBrace++; buf += ch; continue; }
        if (ch === '}') { depthBrace--; buf += ch; continue; }
        buf += ch;
      }

      if (inSingle || inDouble) return { ok: false, nextIdx: li + 1 };
      if (closed) {
        if (trailingGarbage || depthBrace !== 0) return { ok: false, nextIdx: li + 1 };
        const trimmedBuf = buf.trim();
        if (!trimmedBuf.startsWith('[') || !trimmedBuf.endsWith(']')) {
          return { ok: false, nextIdx: li + 1 };
        }
        const inner = trimmedBuf.slice(1, -1).trim();
        if (!inner) return { ok: true, items: [], nextIdx: li + 1 };
        const rawItems = splitFlowItems(inner);
        const items = [];
        for (const item of rawItems) {
          const parsedItem = parseStrictProductScalar(item);
          if (!parsedItem.ok || !parsedItem.value) return { ok: false, nextIdx: li + 1 };
          items.push(parsedItem.value);
        }
        return { ok: true, items, nextIdx: li + 1 };
      }
      buf += ' ';
    }
    return { ok: false, nextIdx: rawLines.length };
  };

  let found = false;
  let parsedProducts = null;

  for (let lineIdx = 0; lineIdx < rawLines.length; lineIdx++) {
    const line = rawLines[lineIdx];
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#') || trimmed === '---' || trimmed === '...') continue;
    const indent = line.length - line.trimStart().length;
    if (indent !== 0) continue;

    const cIdx = findUnquotedColon(line);
    if (cIdx === -1) continue;
    const key = String(parseScalar(line.slice(0, cIdx)));
    if (key !== 'products') continue;

    // Duplicate top-level `products:` key fails closed so a second entry cannot mask the first.
    if (found) {
      return { present: true, parsed: false, unreadable: true, products: null };
    }
    found = true;

    const rawRest = line.slice(cIdx + 1);
    const rest = stripInlineComment(rawRest).trim();

    if (rest !== '') {
      if (rest === 'null' || rest === '~') {
        parsedProducts = [];
        continue;
      }
      if (rest.startsWith('[')) {
        const flow = parseFlowListFromLines(lineIdx, rawRest.trim());
        if (!flow.ok) {
          return { present: true, parsed: false, unreadable: true, products: null };
        }
        parsedProducts = flow.items;
        lineIdx = flow.nextIdx - 1;
        continue;
      }
      const scalar = parseStrictProductScalar(rawRest);
      if (!scalar.ok) {
        return { present: true, parsed: false, unreadable: true, products: null };
      }
      const followIdx = nextContentIdx(lineIdx + 1);
      if (followIdx !== -1) {
        const followIndent = rawLines[followIdx].length - rawLines[followIdx].trimStart().length;
        if (followIndent > 0) {
          return { present: true, parsed: false, unreadable: true, products: null };
        }
      }
      parsedProducts = scalar.value ? [scalar.value] : [];
      continue;
    }

    // Empty rest after `products:` -> inspect indented block / multiline flow list / block sequence.
    const nextIdx = nextContentIdx(lineIdx + 1);
    if (nextIdx === -1) {
      parsedProducts = [];
      continue;
    }
    const nextLine = rawLines[nextIdx];
    const nextIndent = nextLine.length - nextLine.trimStart().length;
    const nextTrimmed = stripInlineComment(nextLine.trim()).trim();

    if (nextIndent === 0 && !(nextTrimmed === '-' || nextTrimmed.startsWith('- '))) {
      // Only treat `products:` as an empty list if the next column-0 line starts a valid YAML mapping key (`key: ` or `"key": `).
      if (/^(?:[A-Za-z0-9_.-]+|"(?:[^"\\]|\\.)*"|'(?:[^']|'')*')\s*:(?:\s|$)/.test(nextLine)) {
        parsedProducts = [];
        continue;
      }
      return { present: true, parsed: false, unreadable: true, products: null };
    }

    if (nextIndent > 0 && nextTrimmed.startsWith('[')) {
      const flow = parseFlowListFromLines(nextIdx, nextLine.trim());
      if (!flow.ok) {
        return { present: true, parsed: false, unreadable: true, products: null };
      }
      parsedProducts = flow.items;
      lineIdx = flow.nextIdx - 1;
      continue;
    }

    if (nextTrimmed === '-' || nextTrimmed.startsWith('- ')) {
      const seqIndent = nextIndent;
      const items = [];
      let li = nextIdx;
      for (; li < rawLines.length; li++) {
        const l = rawLines[li];
        const lt = l.trim();
        if (!lt || lt.startsWith('#')) continue;
        const ind = l.length - l.trimStart().length;
        if (ind < seqIndent) break;
        if (ind > seqIndent) {
          return { present: true, parsed: false, unreadable: true, products: null };
        }
        if (!(lt === '-' || lt.startsWith('- '))) {
          if (ind === 0) break;
          return { present: true, parsed: false, unreadable: true, products: null };
        }
        const itemRest = lt === '-' ? '' : lt.slice(2);
        const parsedItem = parseStrictProductScalar(itemRest);
        if (!parsedItem.ok || !parsedItem.value) {
          return { present: true, parsed: false, unreadable: true, products: null };
        }
        items.push(parsedItem.value);
      }
      parsedProducts = items;
      lineIdx = li - 1;
      continue;
    }

    // Single indented scalar string (if no further indented lines follow); anything else fails closed.
    const indentedScalar = parseStrictProductScalar(nextLine.trim());
    if (!indentedScalar.ok) {
      return { present: true, parsed: false, unreadable: true, products: null };
    }
    const afterNextIdx = nextContentIdx(nextIdx + 1);
    if (afterNextIdx !== -1) {
      const afterIndent = rawLines[afterNextIdx].length - rawLines[afterNextIdx].trimStart().length;
      if (afterIndent > 0) {
        return { present: true, parsed: false, unreadable: true, products: null };
      }
    }
    parsedProducts = indentedScalar.value ? [indentedScalar.value] : [];
    lineIdx = nextIdx;
  }

  if (!found) {
    return { present: false, parsed: true, unreadable: false, products: null };
  }
  return { present: true, parsed: true, unreadable: false, products: parsedProducts ?? [] };
}

function parseFrontmatter(markdown) {
  const clean = String(markdown ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const m = /^---\n([\s\S]*?)\n---(?:\n|$)/.exec(clean);
  if (!m) return {};
  const parsed = parseFrontmatterFields(m[1]);
  const fm = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {};
  const productsRes = parseFrontmatterProducts(m[1]);
  if (productsRes.present) {
    if (productsRes.unreadable) {
      delete fm.products;
      fm._productsUnreadable = true;
    } else {
      fm.products = productsRes.products;
    }
  }
  return fm;
}

function isFrontmatterInProductScope(fm, relPath, effectiveProduct, registeredProducts) {
  if (effectiveProduct && effectiveProduct !== '*' && fm?._productsUnreadable) {
    return false;
  }
  return inSelectedProductScope({ ...fm, path: relPath }, effectiveProduct, registeredProducts);
}

// ---------------------------------------------------------------------------
// Vault containment, symlink refusal, and product-scope helpers
// ---------------------------------------------------------------------------

async function readVaultProducts(base) {
  const out = new Set();
  try {
    const vaultMd = await readFile(join(base, '.kb/config/vault.md'), 'utf8');
    const fm = parseFrontmatter(vaultMd);
    const list = Array.isArray(fm.products) ? fm.products : fm.products ? [fm.products] : [];
    for (const p of list) {
      if (typeof p === 'string' && p.trim()) out.add(p.trim());
    }
  } catch { /* optional */ }
  try {
    const entries = await readdir(join(base, 'products'), { withFileTypes: true });
    for (const entry of entries) {
      if (entry.isDirectory()) out.add(entry.name);
    }
  } catch { /* optional */ }
  return [...out].sort();
}

/**
 * Safely reads a vault-relative file enforcing realpath containment, symlink refusal,
 * and selected-product scope for `products/<slug>/sources/_raw/...`.
 */
async function readContainedFile(base, relPath, { effectiveProduct = null, checkRawScope = false, cache } = {}) {
  const normalized = String(relPath ?? '').replace(/\\/g, '/').replace(/^\.\//, '');
  if (!safeLocalPath(normalized)) {
    throw new Error(`Invalid local path: ${relPath}`);
  }
  if (checkRawScope) {
    const rawMatch = RAW_EVIDENCE_PATH.exec(normalized);
    if (rawMatch?.[1] && effectiveProduct !== rawMatch[1]) {
      throw new Error(`Path is outside selected product KB evidence: ${normalized}`);
    }
  }
  const absCandidate = resolve(base, normalized);
  // Check lstat on each segment from base to target to refuse symlinks decisively.
  const segments = normalized.split('/');
  let walk = base;
  let st;
  for (const seg of segments) {
    walk = join(walk, seg);
    st = await lstat(walk);
    if (st.isSymbolicLink()) {
      throw new Error(`Evidence symlinks are not supported: ${normalized}`);
    }
  }
  const target = await realpath(absCandidate);
  const rel = relative(base, target);
  if (rel === '..' || rel.startsWith(`..${sep}`) || resolve(base, rel) !== target) {
    throw new Error(`Path is outside vault root: ${normalized}`);
  }
  if (rel.split(sep).join('/') !== normalized) {
    throw new Error(`Evidence symlinks are not supported: ${normalized}`);
  }
  if (!cache) return readFile(target, 'utf8');
  // Recheck containment and file identity even on a hit. Only successful reads are shared.
  const version = [st.dev, st.ino, st.size, st.mtimeMs, st.ctimeMs].join(':');
  const previous = cache.files.get(target);
  if (previous?.version === version) return previous.text;
  const text = await readFile(target, 'utf8');
  if (cache.files.size >= 8) cache.files.delete(cache.files.keys().next().value);
  cache.files.set(target, { version, text });
  return text;
}

async function walkVaultFiles(base, startRel, filterFn) {
  const out = [];
  const startAbs = resolve(base, startRel);
  async function visit(dirAbs, relPrefix) {
    let entries;
    try {
      entries = await readdir(dirAbs, { withFileTypes: true });
    } catch (err) {
      if (err.code === 'ENOENT' || err.code === 'ENOTDIR') return;
      throw err;
    }
    entries.sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      const childRel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
      if (entry.isSymbolicLink()) continue; // Never follow symlinks during vault scans
      if (entry.isDirectory()) {
        await visit(join(dirAbs, entry.name), childRel);
      } else if (entry.isFile() && filterFn(childRel)) {
        out.push(childRel);
      }
    }
  }
  try {
    const st = await lstat(startAbs);
    if (st.isSymbolicLink() || !st.isDirectory()) return out;
  } catch {
    return out;
  }
  await visit(startAbs, startRel);
  return out;
}

// ---------------------------------------------------------------------------
// Source index & citation computation
// ---------------------------------------------------------------------------

async function buildSourceIndex(base, effectiveProduct, registeredProducts) {
  const sourceDirs = ['sources'];
  if (effectiveProduct) {
    sourceDirs.push(`products/${effectiveProduct}/sources`);
  } else {
    for (const prod of registeredProducts) {
      sourceDirs.push(`products/${prod}/sources`);
    }
  }

  const notePaths = [];
  for (const dir of sourceDirs) {
    const found = await walkVaultFiles(
      base,
      dir,
      (rel) => rel.endsWith('.md') && !/(?:^|\/)sources\/_raw\//.test(rel),
    );
    notePaths.push(...found);
  }

  const byId = new Map();
  const byStem = new Map();
  const byPath = new Map();
  const ambiguousIds = new Set();
  const ambiguousStems = new Set();

  for (const relPath of notePaths) {
    let text;
    try {
      text = await readContainedFile(base, relPath, { effectiveProduct });
    } catch {
      continue;
    }
    const fm = parseFrontmatter(text);
    if (!isFrontmatterInProductScope(fm, relPath, effectiveProduct, registeredProducts)) {
      continue;
    }
    const rawPaths = fm.path == null ? [] : Array.isArray(fm.path) ? fm.path : [fm.path];
    const paths = rawPaths.map((p) => (typeof p === 'string' ? p.trim() : '')).filter(Boolean);
    const entry = {
      id: typeof fm.id === 'string' ? fm.id.trim() : '',
      path: relPath,
      stem: basename(relPath, '.md'),
      paths,
      scheme: typeof fm.locator_scheme === 'string' ? fm.locator_scheme.trim() : undefined,
      body: noteBody(text),
      products: fm.products,
      _productsUnreadable: Boolean(fm._productsUnreadable),
    };
    byPath.set(relPath, entry);
    if (entry.id) {
      if (byId.has(entry.id)) ambiguousIds.add(entry.id);
      else byId.set(entry.id, entry);
    }
    if (entry.stem) {
      if (byStem.has(entry.stem)) ambiguousStems.add(entry.stem);
      else byStem.set(entry.stem, entry);
    }
  }

  return { byId, byStem, byPath, ambiguousIds, ambiguousStems };
}

function lookupSource(index, sourceRef) {
  if (!sourceRef || typeof sourceRef !== 'string') return { source: null, ambiguous: false };
  const trimmed = sourceRef.trim();
  const normalized = trimmed.replace(/\\/g, '/').replace(/^\.\//, '');
  if (index.byPath.has(normalized)) return { source: index.byPath.get(normalized), ambiguous: false };
  if (index.byId.has(trimmed)) {
    if (index.ambiguousIds.has(trimmed)) return { source: null, ambiguous: true };
    return { source: index.byId.get(trimmed), ambiguous: false };
  }
  const stem = linkReference(trimmed);
  if (stem && index.byStem.has(stem)) {
    if (index.ambiguousStems.has(stem)) return { source: null, ambiguous: true };
    return { source: index.byStem.get(stem), ambiguous: false };
  }
  return { source: null, ambiguous: false };
}

/**
 * Resolves a passage from a source (by KB id, note stem, source note path, or direct raw file path)
 * and computes its exact KB SHA-256 `quote_hash`.
 */
export async function computePassageCitation(
  root,
  { source: sourceRef, locator, product = null, _sourceIndex = null, _base = null, _registeredProducts = null, _cache } = {},
) {
  const base = _base ?? (await realpath(root));
  const effectiveProduct = typeof product === 'string' && product.trim() ? product.trim() : null;
  const registeredProducts = _registeredProducts ?? (await readVaultProducts(base));
  const sourceIndex = _sourceIndex ?? (await buildSourceIndex(base, effectiveProduct, registeredProducts));

  if (!sourceRef || typeof sourceRef !== 'string') {
    return { ok: false, status: 'unresolved', reason: 'missing source', source: sourceRef ?? null, locator: locator ?? null };
  }

  const normalizedRef = sourceRef.trim().replace(/\\/g, '/').replace(/^\.\//, '');
  let sourceObj = null;
  let securityError = null;

  // 1. Try indexed Source notes (by path, kbId, or file stem).
  const lookup = lookupSource(sourceIndex, sourceRef);
  if (lookup.ambiguous) {
    return { ok: false, status: 'unresolved', reason: 'ambiguous source reference', source: sourceRef, locator: locator ?? null };
  }
  sourceObj = lookup.source;
  if (
    sourceObj &&
    effectiveProduct &&
    effectiveProduct !== '*' &&
    !isFrontmatterInProductScope(sourceObj, sourceObj.path, effectiveProduct, registeredProducts)
  ) {
    throw new Error(`Source is outside selected product scope (${effectiveProduct}): ${sourceObj.path || sourceRef}`);
  }

  // 2. Support direct raw evidence file path or direct local text file under sources/.
  const files = new Map();
  if (!sourceObj) {
    if (RAW_EVIDENCE_PATH.test(normalizedRef) || (safeLocalPath(normalizedRef) && TEXT_FILE_EXT.test(normalizedRef) && /(?:^|\/)sources\/_raw\//.test(normalizedRef))) {
      if (
        effectiveProduct &&
        effectiveProduct !== '*' &&
        !inSelectedProductScope({ path: normalizedRef }, effectiveProduct, registeredProducts)
      ) {
        throw new Error(`Path is outside selected product scope (${effectiveProduct}): ${normalizedRef}`);
      }
      // Enforce containment, symlink refusal, and product scope!
      const content = await readContainedFile(base, normalizedRef, {
        effectiveProduct,
        checkRawScope: true,
        cache: _cache,
      });
      if (
        /\.md$/i.test(normalizedRef) &&
        effectiveProduct &&
        effectiveProduct !== '*'
      ) {
        const fm = parseFrontmatter(content);
        if (!isFrontmatterInProductScope(fm, normalizedRef, effectiveProduct, registeredProducts)) {
          throw new Error(`Path is outside selected product scope (${effectiveProduct}): ${normalizedRef}`);
        }
      }
      files.set(normalizedRef, content);
      sourceObj = {
        id: normalizedRef,
        path: normalizedRef,
        paths: [normalizedRef],
        body: '',
        scheme: undefined,
      };
    } else if (safeLocalPath(normalizedRef) && normalizedRef.endsWith('.md')) {
      // Enforce product scope on direct Markdown source paths (both path and frontmatter `products:` tags).
      if (
        effectiveProduct &&
        effectiveProduct !== '*' &&
        !inSelectedProductScope({ path: normalizedRef }, effectiveProduct, registeredProducts)
      ) {
        throw new Error(`Source is outside selected product scope (${effectiveProduct}): ${normalizedRef}`);
      }
      try {
        const content = await readContainedFile(base, normalizedRef, { effectiveProduct });
        const fm = parseFrontmatter(content);
        if (
          effectiveProduct &&
          effectiveProduct !== '*' &&
          !isFrontmatterInProductScope(fm, normalizedRef, effectiveProduct, registeredProducts)
        ) {
          throw new Error(`Source is outside selected product scope (${effectiveProduct}): ${normalizedRef}`);
        }
        const rawPaths = fm.path == null ? [] : Array.isArray(fm.path) ? fm.path : [fm.path];
        sourceObj = {
          id: typeof fm.id === 'string' ? fm.id : normalizedRef,
          path: normalizedRef,
          paths: rawPaths.map((p) => (typeof p === 'string' ? p.trim() : '')).filter(Boolean),
          body: noteBody(content),
          scheme: typeof fm.locator_scheme === 'string' ? fm.locator_scheme : undefined,
          products: fm.products,
          _productsUnreadable: Boolean(fm._productsUnreadable),
        };
      } catch (err) {
        if (/symlink|outside/i.test(err.message)) throw err;
      }
    } else if (!safeLocalPath(normalizedRef) && /[\\/]|\.\./.test(normalizedRef)) {
      throw new Error(`Invalid local path: ${sourceRef}`);
    }
  }

  if (sourceObj && files.size === 0) {
    const selected = locator && selectLocator(sourceObj.paths, locator);
    const entry = selected?.entry;
    const paths = entry ? [entry, ...sourceObj.paths.filter(p => p !== entry)] : sourceObj.paths;
    for (const p of paths) {
      if (!safeLocalPath(p) || !TEXT_FILE_EXT.test(p)) continue;
      if (
        effectiveProduct &&
        effectiveProduct !== '*' &&
        !inSelectedProductScope({ path: p }, effectiveProduct, registeredProducts)
      ) {
        securityError = `Path is outside selected product scope (${effectiveProduct}): ${p}`;
        continue;
      }
      try {
        const text = await readContainedFile(base, p, { effectiveProduct, checkRawScope: true, cache: _cache });
        if (
          /\.md$/i.test(p) &&
          effectiveProduct &&
          effectiveProduct !== '*'
        ) {
          const fm = parseFrontmatter(text);
          if (!isFrontmatterInProductScope(fm, p, effectiveProduct, registeredProducts)) {
            securityError = `Path is outside selected product scope (${effectiveProduct}): ${p}`;
            continue;
          }
        }
        files.set(p, text);
        if (!entry || entry === p) break;
      } catch (err) {
        if (/symlink|outside/i.test(err.message)) {
          securityError = err.message;
        }
      }
    }
  }

  if (securityError && files.size === 0 && sourceObj?.paths?.length > 0) {
    throw new Error(securityError);
  }

  const passage = resolvePassage(sourceObj ?? undefined, locator, files, sourceRef, _cache?.lines);
  if (_cache?.lines.size > 8) _cache.lines.delete(_cache.lines.keys().next().value);
  if (passage.status !== 'resolved') {
    if (securityError && passage.reason === 'not a local text file') {
      throw new Error(securityError);
    }
    return {
      ok: false,
      status: passage.status === 'unresolved' ? 'unresolved' : passage.status,
      reason: passage.reason ?? passage.scheme ?? passage.status,
      scheme: passage.scheme ?? null,
      source: sourceRef,
      locator: locator ?? null,
    };
  }

  const excerpt = passage.lines.join('\n');
  const quote_hash = computeQuoteHash(excerpt);
  return {
    ok: true,
    status: 'resolved',
    source: sourceRef,
    locator,
    path: passage.path,
    startLine: passage.startLine,
    endLine: passage.endLine,
    excerpt,
    quote_hash,
  };
}

// ---------------------------------------------------------------------------
// Full vault verification across Markdown assertions + YAML KbClaims
// ---------------------------------------------------------------------------

export async function verifyVaultQuotes(root, opts = {}) {
  const base = await realpath(root);
  const effectiveProduct =
    typeof opts.product === 'string' && opts.product.trim() ? opts.product.trim() : null;
  const registeredProducts = await readVaultProducts(base);
  const sourceIndex = await buildSourceIndex(base, effectiveProduct, registeredProducts);

  const assertionDirs = ['assertions'];
  const modelDirs = ['model'];
  if (effectiveProduct) {
    assertionDirs.push(`products/${effectiveProduct}/assertions`);
    modelDirs.push(`products/${effectiveProduct}/model`);
  } else {
    for (const prod of registeredProducts) {
      assertionDirs.push(`products/${prod}/assertions`);
      modelDirs.push(`products/${prod}/model`);
    }
  }

  const modelOnly = Boolean(opts.modelOnly);
  const assertionFiles = [];
  if (!modelOnly) {
    for (const dir of assertionDirs) {
      assertionFiles.push(...(await walkVaultFiles(base, dir, (rel) => rel.endsWith('.md'))));
    }
  }
  const modelFiles = [];
  for (const dir of modelDirs) {
    modelFiles.push(...(await walkVaultFiles(base, dir, (rel) => rel.endsWith('.yaml') || rel.endsWith('.yml'))));
  }

  const results = [];
  const parseErrors = [];
  let checked = 0;
  let verified = 0;
  let mismatched = 0;
  let unresolved = 0;
  let unverified = 0;

  const cache = { files: new Map(), lines: new Map() };
  const evaluateCitation = async ({ id, file, source, locator, expectedHash }) => {
    // Only check records that declare a locator or a quote_hash.
    if (!locator && !expectedHash) return;
    checked++;
    if (!source || !locator) {
      unresolved++;
      results.push({
        id,
        file,
        source: source ?? null,
        locator: locator ?? null,
        status: 'unresolved',
        reason: !source ? 'missing source' : 'missing locator',
        expectedHash: expectedHash ?? null,
        actualHash: null,
        excerpt: null,
      });
      return;
    }

    let citation;
    try {
      citation = await computePassageCitation(base, {
        source,
        locator,
        product: effectiveProduct,
        _sourceIndex: sourceIndex,
        _base: base,
        _registeredProducts: registeredProducts,
        _cache: cache,
      });
    } catch (err) {
      unresolved++;
      results.push({
        id,
        file,
        source,
        locator,
        status: 'unresolved',
        reason: err instanceof Error ? err.message : String(err),
        expectedHash: expectedHash ?? null,
        actualHash: null,
        excerpt: null,
      });
      return;
    }

    if (!citation.ok) {
      unresolved++;
      results.push({
        id,
        file,
        source,
        locator,
        status: 'unresolved',
        resolutionStatus: citation.status ?? 'unresolved',
        locatorScheme: citation.scheme ?? null,
        reason: citation.reason ?? citation.status,
        expectedHash: expectedHash ?? null,
        actualHash: null,
        excerpt: null,
      });
      return;
    }

    if (!expectedHash) {
      unverified++;
      results.push({
        id,
        file,
        source,
        locator,
        status: 'unverified',
        expectedHash: null,
        actualHash: citation.quote_hash,
        excerpt: citation.excerpt,
      });
      return;
    }

    if (expectedHash === citation.quote_hash) {
      verified++;
      results.push({
        id,
        file,
        source,
        locator,
        status: 'verified',
        expectedHash,
        actualHash: citation.quote_hash,
        excerpt: citation.excerpt,
      });
    } else {
      mismatched++;
      results.push({
        id,
        file,
        source,
        locator,
        status: 'mismatch',
        expectedHash,
        actualHash: citation.quote_hash,
        excerpt: citation.excerpt,
      });
    }
  };

  // 1. Scan Markdown assertions/**/*.md
  for (const relPath of assertionFiles) {
    let text;
    try {
      text = await readContainedFile(base, relPath, { effectiveProduct });
    } catch {
      continue;
    }
    const fm = parseFrontmatter(text);
    if (!isFrontmatterInProductScope(fm, relPath, effectiveProduct, registeredProducts)) {
      continue;
    }
    const body = noteBody(text);
    const prov = fm.provenance && typeof fm.provenance === 'object' ? fm.provenance : {};
    const recordedSource = typeof prov.source === 'string' && prov.source.trim() ? prov.source.trim() : undefined;
    const resolvedSource = sourceReference(body, recordedSource);
    const locator = typeof prov.locator === 'string' && prov.locator.trim() ? prov.locator.trim() : undefined;
    const expectedHash = typeof prov.quote_hash === 'string' && prov.quote_hash.trim() ? prov.quote_hash.trim() : undefined;
    const id = typeof fm.id === 'string' && fm.id.trim() ? fm.id.trim() : basename(relPath, '.md');
    await evaluateCitation({ id, file: relPath, source: resolvedSource, locator, expectedHash });
  }

  // 2. Scan YAML model/**/*.yaml claims[] using the strict YAML/JSON model parser.
  for (const relPath of modelFiles) {
    let text;
    try {
      text = await readContainedFile(base, relPath, { effectiveProduct });
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      parseErrors.push({ file: relPath, code: err?.code ?? 'kb_read_error', error: message });
      results.push({
        id: relPath,
        file: relPath,
        source: null,
        locator: null,
        status: 'error',
        reason: message,
        expectedHash: null,
        actualHash: null,
        excerpt: null,
      });
      continue;
    }
    let doc;
    try {
      doc = parseModelYaml(text);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      parseErrors.push({ file: relPath, code: err?.code ?? 'kb_parse_error', error: message });
      results.push({
        id: relPath,
        file: relPath,
        source: null,
        locator: null,
        status: 'error',
        reason: message,
        expectedHash: null,
        actualHash: null,
        excerpt: null,
      });
      continue;
    }
    const claims = Array.isArray(doc?.claims) ? doc.claims : [];
    for (const claim of claims) {
      if (!claim || typeof claim !== 'object') continue;
      if (!inSelectedProductScope({ ...claim, notePath: relPath }, effectiveProduct, registeredProducts)) {
        continue;
      }
      const prov = claim.provenance && typeof claim.provenance === 'object' ? claim.provenance : {};
      const source = typeof prov.source === 'string' && prov.source.trim() ? prov.source.trim() : undefined;
      const locator = typeof prov.locator === 'string' && prov.locator.trim() ? prov.locator.trim() : undefined;
      const expectedHash = typeof prov.quote_hash === 'string' && prov.quote_hash.trim() ? prov.quote_hash.trim() : undefined;
      const id = typeof claim.id === 'string' && claim.id.trim() ? claim.id.trim() : relPath;
      await evaluateCitation({ id, file: relPath, source, locator, expectedHash });
    }
  }

  return {
    checked,
    verified,
    mismatched,
    unresolved,
    unverified,
    errors: parseErrors.length,
    parseErrors,
    results,
  };
}

// ---------------------------------------------------------------------------
// CLI & Rhizome module action entrypoint
// ---------------------------------------------------------------------------

function readStdinJson() {
  try {
    if (process.stdin.isTTY) return {};
    const raw = readFileSync(0, 'utf8').trim();
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('verify_quotes_input: expected a JSON object on stdin');
    }
    return parsed;
  } catch (error) {
    if (error.code === 'EAGAIN') return {};
    throw error;
  }
}

/** One line per citation that is broken, as opposed to one this check cannot read. */
const quoteFailures = (report) => report.results
  .filter((r) => ['mismatch', 'unresolved', 'error'].includes(r.status) && r.resolutionStatus !== 'unsupported')
  .map((r) => `${r.file} (${r.id}): ${r.status === 'mismatch' ? 'the source no longer has the quoted text' : r.reason}${r.source ? `, ${r.source} ${r.locator ?? ''}`.trimEnd() : ''}`);

async function main() {
  if (askedForHelp(import.meta.url)) return;
  const { values: flags } = parseArgs({
    allowPositionals: true,
    options: {
      root: { type: 'string' },
      product: { type: 'string' },
      source: { type: 'string' },
      locator: { type: 'string' },
      compute: { type: 'boolean' },
      strict: { type: 'boolean' },
      baseline: { type: 'string' },
      json: { type: 'boolean' },
      'model-only': { type: 'boolean' },
    },
  });
  const stdinInput = readStdinJson();
  const opts = { ...stdinInput, ...flags };
  const root = opts.root || process.cwd();

  if (opts.compute) {
    if (!opts.source || !opts.locator) {
      throw new Error('verify_quotes_usage: --compute requires --source and --locator');
    }
    const citation = await computePassageCitation(root, {
      source: opts.source,
      locator: opts.locator,
      product: opts.product ?? null,
    });
    if (!citation.ok) {
      process.stdout.write(`${JSON.stringify(citation, null, 2)}\n`);
      process.exitCode = 1;
      return;
    }
    const output = {
      source: citation.source,
      locator: citation.locator,
      path: citation.path,
      startLine: citation.startLine,
      endLine: citation.endLine,
      excerpt: citation.excerpt,
      quote_hash: citation.quote_hash,
    };
    process.stdout.write(`${JSON.stringify(output, null, 2)}\n`);
    return;
  }

  const { report, summary } = judge(await verifyVaultQuotes(root, {
    product: opts.product ?? null,
    modelOnly: Boolean(opts['model-only'] ?? opts.modelOnly),
  }), quoteFailures, opts.baseline);
  process.stdout.write(`${JSON.stringify(report, null, 2)}\n`);
  if (opts.strict || opts.baseline) process.stderr.write(summary);
  if (opts.strict && !report.ok) process.exitCode = 1;
}

if (process.argv[1] && import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href) {
  main().catch((error) => {
    const message = error instanceof Error ? error.message : String(error);
    process.stdout.write(`${JSON.stringify({ ok: false, error: message })}\n`);
    console.error(message);
    process.exitCode = 1;
  });
}
