#!/usr/bin/env node
/**
 * AO KB Graph-First Maintenance, Standalone Query, Traversal & Audit CLI (SPEC-0144 v5).
 *
 * Plain Node 22.0+ with zero third-party npm packages and zero `rzm` dependency.
 * Accepts both direct CLI flags and Rhizome module-action JSON on stdin.
 *
 * Subcommands:
 *   apply      - Atomic idempotent upsert into model/<topic>.yaml with validation & quote hashing
 *   link       - Convenience wrapper creating/upserting a reified-edge KbClaim
 *   cite       - Resolve passage & compute/verify AO SHA-256 quote_hash
 *   supersede  - Non-destructively add a supersedes KbClaim and mark old claim superseded
 *   query      - Standalone lexical & structured search across YAML RECORDs + Markdown spine
 *   traverse   - Standalone deterministic BFS graph traversal across YAML + Markdown edges
 *   audit      - Standalone full-vault audit + modeling-core builders + optional JudgePacket
 */
import { createHash, randomUUID } from 'node:crypto';
import { existsSync, readFileSync, realpathSync } from 'node:fs';
import { link, lstat, mkdir, readFile, readdir, realpath, rename, rm, stat, unlink, writeFile } from 'node:fs/promises';
import { basename, dirname, isAbsolute, join, posix, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import {
  linkReference,
  noteBody,
  safeLocalPath,
  sourceReference,
} from './lib/locators-core.mjs';
import {
  CANONICAL_PREDICATES,
  buildJudgePacket,
  buildThinIceReport,
  filterSnapshotForClient,
  inSelectedProductScope,
  normalizeAudience,
  resolveRecordProductScope,
} from './lib/modeling-core.mjs';
import {
  computePassageCitation,
  computeQuoteHash,
  verifyVaultQuotes,
} from './verify-quotes.mjs';

export const STANDARD_COLLECTIONS = Object.freeze([
  'items',
  'claims',
  'rules',
  'attributes',
  'transitions',
  'checks',
]);

const COLLECTION_TO_TYPE = Object.freeze({
  items: 'KbItem',
  claims: 'KbClaim',
  rules: 'KbRule',
  attributes: 'KbAttribute',
  transitions: 'KbTransition',
  checks: 'KbCheck',
});

const FIELD_ORDER_BY_COLLECTION = Object.freeze({
  items: [
    'id', 'kind', 'subkind', 'name', 'summary', 'surfaceKind', 'mode', 'order',
    'status', 'maturity', 'horizon', 'owner', 'actor', 'protocol', 'direction',
    'authScheme', 'autonomy', 'humanGate', 'canonicalKey', 'lifecycleStates',
    'formalSpecRefs', 'guidanceRefs', 'codeRefs', 'tags', 'sensitivity', 'products',
    'parent', 'concept', 'handledBy', 'dependsOn', 'enforces', 'governedBy',
    'automates', 'carries',
  ],
  claims: [
    'id', 'kind', 'subkind', 'headline', 'statement', 'predicate', 'status',
    'confidence', 'attestation', 'severity', 'priority', 'horizon', 'optionGroup',
    'decidedOn', 'deciders', 'reopeningCondition', 'observed', 'expected',
    'codeRefs', 'sensitivity', 'products', 'provenance', 'subjects', 'objects', 'evidence',
  ],
  rules: [
    'id', 'ruleKind', 'title', 'rulebook', 'category', 'severity', 'condition',
    'action', 'exception', 'confirmationStatus', 'appliesToSurfaceKinds',
    'sourceField', 'targetField', 'codeRefs', 'sensitivity', 'products', 'appliesTo',
    'sourceSystems', 'targetSystems',
  ],
  attributes: [
    'id', 'name', 'summary', 'dataType', 'cardinality', 'keyRole', 'nullable',
    'sensitivity', 'sourceSystems', 'sourceColumns', 'products', 'owner',
    'referencesEntity',
  ],
  transitions: [
    'id', 'transitionKind', 'name', 'guard', 'effect', 'sensitivity', 'products',
    'behavior', 'fromState', 'event', 'toState', 'emittedBy', 'handledBy', 'enforces',
  ],
  checks: [
    'id', 'checkKind', 'title', 'method', 'graderKind', 'metric', 'targetBar',
    'observed', 'score', 'evalStatus', 'latestRun', 'verifiedCommit',
    'formalSpecRef', 'codeRefs', 'sensitivity', 'products', 'subjects', 'verifies', 'evidence',
  ],
});

const PROVENANCE_FIELD_ORDER = Object.freeze([
  'source',
  'locator',
  'quote_hash',
  'speaker',
  'speaker_role',
  'extracted_by',
]);

const REFERENCE_FIELDS = Object.freeze([
  'subjects',
  'objects',
  'evidence',
  'parent',
  'concept',
  'handledBy',
  'dependsOn',
  'enforces',
  'governedBy',
  'automates',
  'carries',
  'appliesTo',
  'sourceSystems',
  'targetSystems',
  'owner',
  'referencesEntity',
  'behavior',
  'fromState',
  'event',
  'toState',
  'emittedBy',
  'verifies',
]);

const FIELD_SCHEMAS_BY_COLLECTION = Object.freeze({
  items: {
    integer: ['order'],
    boolean: [],
    string: [
      'id', 'kind', 'subkind', 'name', 'summary', 'surfaceKind', 'mode',
      'status', 'maturity', 'horizon', 'owner', 'actor', 'protocol', 'direction',
      'authScheme', 'autonomy', 'humanGate', 'canonicalKey', 'sensitivity',
    ],
    stringArray: [
      'lifecycleStates', 'formalSpecRefs', 'guidanceRefs', 'codeRefs', 'tags', 'products',
      'parent', 'concept', 'handledBy', 'dependsOn', 'enforces', 'governedBy',
      'automates', 'carries',
    ],
    strictRefs: {
      parent: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      concept: { types: ['Concept'], allowYaml: false, allowMarkdown: true },
      handledBy: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      dependsOn: { types: null, allowYaml: true, allowMarkdown: true },
      enforces: { types: ['KbRule'], allowYaml: true, allowMarkdown: false },
      governedBy: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      automates: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      carries: { types: null, allowYaml: true, allowMarkdown: true },
    },
  },
  claims: {
    integer: [],
    boolean: [],
    string: [
      'id', 'kind', 'subkind', 'headline', 'statement', 'predicate', 'status',
      'confidence', 'attestation', 'severity', 'priority', 'horizon', 'optionGroup',
      'decidedOn', 'reopeningCondition', 'observed', 'expected', 'sensitivity',
    ],
    stringArray: ['deciders', 'codeRefs', 'products', 'subjects', 'objects', 'evidence'],
    strictRefs: {
      subjects: { types: null, allowYaml: true, allowMarkdown: true },
      objects: { types: null, allowYaml: true, allowMarkdown: true },
      evidence: { types: null, allowYaml: true, allowMarkdown: true },
    },
  },
  rules: {
    integer: [],
    boolean: [],
    string: [
      'id', 'ruleKind', 'title', 'rulebook', 'category', 'severity', 'condition',
      'action', 'exception', 'confirmationStatus', 'sourceField', 'targetField', 'sensitivity',
    ],
    stringArray: [
      'appliesToSurfaceKinds', 'codeRefs', 'products', 'appliesTo',
      'sourceSystems', 'targetSystems',
    ],
    strictRefs: {
      appliesTo: { types: null, allowYaml: true, allowMarkdown: true },
      sourceSystems: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      targetSystems: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
    },
  },
  attributes: {
    integer: [],
    boolean: ['nullable'],
    string: ['id', 'name', 'summary', 'dataType', 'cardinality', 'keyRole', 'sensitivity'],
    stringArray: ['sourceSystems', 'sourceColumns', 'products', 'owner', 'referencesEntity'],
    strictRefs: {
      owner: { types: null, allowYaml: true, allowMarkdown: true },
      referencesEntity: { types: null, allowYaml: true, allowMarkdown: true },
    },
  },
  transitions: {
    integer: [],
    boolean: [],
    string: ['id', 'transitionKind', 'name', 'guard', 'effect', 'sensitivity'],
    stringArray: [
      'products', 'behavior', 'fromState', 'event', 'toState',
      'emittedBy', 'handledBy', 'enforces',
    ],
    strictRefs: {
      behavior: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
      fromState: { types: null, allowYaml: true, allowMarkdown: true },
      event: { types: null, allowYaml: true, allowMarkdown: true },
      toState: { types: null, allowYaml: true, allowMarkdown: true },
      emittedBy: { types: null, allowYaml: true, allowMarkdown: true },
      handledBy: { types: null, allowYaml: true, allowMarkdown: true },
      enforces: { types: ['KbRule'], allowYaml: true, allowMarkdown: false },
    },
  },
  checks: {
    integer: [],
    boolean: [],
    string: [
      'id', 'checkKind', 'title', 'method', 'graderKind', 'metric', 'targetBar',
      'observed', 'score', 'evalStatus', 'latestRun', 'verifiedCommit', 'formalSpecRef', 'sensitivity',
    ],
    stringArray: ['codeRefs', 'products', 'subjects', 'verifies', 'evidence'],
    strictRefs: {
      subjects: { types: null, allowYaml: true, allowMarkdown: true },
      verifies: { types: null, allowYaml: true, allowMarkdown: true },
      evidence: { types: null, allowYaml: true, allowMarkdown: true },
    },
  },
});

const VALID_MODEL_FILE_RE = /^(?:products\/[A-Za-z0-9_-]+\/)?model\/.+\.yaml$/;

function referenceFieldsForCollection(col) {
  const schema = FIELD_SCHEMAS_BY_COLLECTION[col];
  return schema ? Object.keys(schema.strictRefs) : REFERENCE_FIELDS;
}

// ===========================================================================
// 1. Self-contained YAML 1.2 Parser & Canonical Block YAML Serializer
// ===========================================================================

function stripInlineComment(raw) {
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (inDouble) {
      if (ch === '\\') { i++; continue; }
      if (ch === '"') inDouble = false;
      continue;
    }
    if (inSingle) {
      if (ch === "'") {
        if (raw[i + 1] === "'") { i++; continue; }
        inSingle = false;
      }
      continue;
    }
    if (ch === '"') { inDouble = true; continue; }
    if (ch === "'") { inSingle = true; continue; }
    if (ch === '#' && (i === 0 || /\s/.test(raw[i - 1]))) {
      return raw.slice(0, i).trimEnd();
    }
  }
  return raw.trimEnd();
}

function kbYamlUnsupported(message) {
  const err = new Error(`kb_yaml_unsupported: ${message}`);
  err.code = 'kb_yaml_unsupported';
  return err;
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
    else if (ch === ']') {
      depthBracket--;
      if (depthBracket < 0) throw kbYamlUnsupported('unbalanced "]" in YAML flow collection');
    } else if (ch === '{') depthBrace++;
    else if (ch === '}') {
      depthBrace--;
      if (depthBrace < 0) throw kbYamlUnsupported('unbalanced "}" in YAML flow collection');
    } else if (ch === ',' && depthBracket === 0 && depthBrace === 0) {
      const trimmed = cur.trim();
      if (trimmed === '') {
        throw kbYamlUnsupported('empty item in YAML flow collection');
      }
      parts.push(trimmed);
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (inSingle || inDouble || depthBracket !== 0 || depthBrace !== 0) {
    throw kbYamlUnsupported('unterminated string or unbalanced brackets/braces in YAML flow collection');
  }
  if (cur.trim() !== '') parts.push(cur.trim());
  return parts;
}

function findUnquotedColon(str) {
  let inSingle = false;
  let inDouble = false;
  let depthBracket = 0;
  let depthBrace = 0;
  for (let i = 0; i < str.length; i++) {
    const ch = str[i];
    if (inDouble) {
      if (ch === '\\') { i++; continue; }
      if (ch === '"') inDouble = false;
      continue;
    }
    if (inSingle) {
      if (ch === "'") {
        if (str[i + 1] === "'") { i++; continue; }
        inSingle = false;
      }
      continue;
    }
    if (ch === '"') { inDouble = true; continue; }
    if (ch === "'") { inSingle = true; continue; }
    if (ch === '[') { depthBracket++; continue; }
    if (ch === ']') { depthBracket--; continue; }
    if (ch === '{') { depthBrace++; continue; }
    if (ch === '}') { depthBrace--; continue; }
    if (ch === ':' && depthBracket === 0 && depthBrace === 0) {
      if (i + 1 === str.length || /\s/.test(str[i + 1])) return i;
    }
  }
  return -1;
}

function findFlowMappingColon(str) {
  let inSingle = false;
  let inDouble = false;
  let depthBracket = 0;
  let depthBrace = 0;
  let justClosedQuote = false;
  for (let i = 0; i < str.length; i++) {
    const ch = str[i];
    if (inDouble) {
      if (ch === '\\') { i++; continue; }
      if (ch === '"') { inDouble = false; justClosedQuote = true; }
      continue;
    }
    if (inSingle) {
      if (ch === "'") {
        if (str[i + 1] === "'") { i++; continue; }
        inSingle = false;
        justClosedQuote = true;
      }
      continue;
    }
    if (ch === '"') { inDouble = true; justClosedQuote = false; continue; }
    if (ch === "'") { inSingle = true; justClosedQuote = false; continue; }
    if (ch === '[') { depthBracket++; justClosedQuote = false; continue; }
    if (ch === ']') { depthBracket--; justClosedQuote = false; continue; }
    if (ch === '{') { depthBrace++; justClosedQuote = false; continue; }
    if (ch === '}') { depthBrace--; justClosedQuote = false; continue; }
    if (ch === ':' && depthBracket === 0 && depthBrace === 0) {
      if (justClosedQuote || i + 1 === str.length || /\s/.test(str[i + 1])) return i;
    }
    if (!/\s/.test(ch)) justClosedQuote = false;
  }
  return -1;
}

function assertSafeJsonNumbers(rawText) {
  const s = String(rawText ?? '');
  let inString = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (inString) {
      if (ch === '\\') {
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      continue;
    }
    if (ch === '"') {
      inString = true;
      continue;
    }
    if (ch === '-' || (ch >= '0' && ch <= '9')) {
      const m = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(s.slice(i));
      if (m) {
        const tok = m[0];
        const num = Number(tok);
        if (!tok.includes('.') && !/[eE]/.test(tok)) {
          if (!Number.isSafeInteger(num)) {
            throw kbYamlUnsupported(
              `integer outside JavaScript safe range (${tok}); quote as a string to preserve exact digits`,
            );
          }
        } else if (!Number.isFinite(num)) {
          throw kbYamlUnsupported(`non-finite number (${tok})`);
        }
        i += tok.length - 1;
      }
    }
  }
}

function parseJsonStrictNumbers(rawText) {
  const parsed = JSON.parse(rawText);
  assertSafeJsonNumbers(rawText);
  return parsed;
}

function parseYamlValue(raw, opts = {}) {
  const s = stripInlineComment(raw).trim();
  if (s === '' || s === 'null' || s === '~') return null;
  if (s === 'true') return true;
  if (s === 'false') return false;
  if (s.startsWith('"')) {
    let closeIdx = -1;
    for (let i = 1; i < s.length; i++) {
      if (s[i] === '\\') { i++; continue; }
      if (s[i] === '"') { closeIdx = i; break; }
    }
    if (closeIdx !== s.length - 1) {
      throw kbYamlUnsupported(`malformed or trailing tokens after double-quoted YAML scalar: ${s}`);
    }
    try {
      return JSON.parse(s);
    } catch {
      throw kbYamlUnsupported(`invalid double-quoted YAML scalar: ${s}`);
    }
  }
  if (s.startsWith("'")) {
    let closeIdx = -1;
    for (let i = 1; i < s.length; i++) {
      if (s[i] === "'") {
        if (s[i + 1] === "'") { i++; continue; }
        closeIdx = i;
        break;
      }
    }
    if (closeIdx !== s.length - 1) {
      throw kbYamlUnsupported(`malformed or trailing tokens after single-quoted YAML scalar: ${s}`);
    }
    return s.slice(1, -1).replace(/''/g, "'");
  }
  if (s.startsWith('[')) {
    if (!s.endsWith(']')) {
      throw kbYamlUnsupported('unterminated or multi-line YAML flow sequence is not supported');
    }
    const inner = s.slice(1, -1).trim();
    if (!inner) return [];
    return splitFlowItems(inner).map((item) => parseYamlValue(item, opts));
  }
  if (s.startsWith('{')) {
    if (!s.endsWith('}')) {
      throw kbYamlUnsupported('unterminated or multi-line YAML flow mapping is not supported');
    }
    const inner = s.slice(1, -1).trim();
    if (!inner) return {};
    const obj = {};
    for (const part of splitFlowItems(inner)) {
      const idx = findFlowMappingColon(part);
      if (idx === -1) {
        throw kbYamlUnsupported(`malformed entry in YAML flow mapping: ${part}`);
      }
      const rawKey = part.slice(0, idx).trim();
      if (!rawKey || rawKey === '?' || rawKey.startsWith('? ') || rawKey.startsWith('{') || rawKey.startsWith('[')) {
        throw kbYamlUnsupported(`unsupported key in YAML flow mapping: ${rawKey}`);
      }
      const rawVal = part.slice(idx + 1).trim();
      if (
        rawVal &&
        !rawVal.startsWith('{') &&
        !rawVal.startsWith('[') &&
        !rawVal.startsWith('"') &&
        !rawVal.startsWith("'") &&
        findUnquotedColon(rawVal) !== -1
      ) {
        throw kbYamlUnsupported(`malformed value in YAML flow mapping: ${part}`);
      }
      const k = String(parseYamlValue(rawKey, opts));
      const v = parseYamlValue(rawVal, opts);
      obj[k] = v;
    }
    return obj;
  }
  if (/^[+-]?(?:0|[1-9]\d*)$/.test(s)) {
    const num = Number(s);
    if (!Number.isSafeInteger(num)) {
      if (opts.preserveUnsafeIntegersAsText) return s;
      throw kbYamlUnsupported(
        `integer outside JavaScript safe range (${s}); quote as a string to preserve exact digits`,
      );
    }
    return num;
  }
  if (/^[+-]?(?:0|[1-9]\d*)\.\d+$/.test(s)) {
    const num = Number(s);
    if (!Number.isFinite(num)) {
      if (opts.preserveUnsafeIntegersAsText) return s;
      throw kbYamlUnsupported(`non-finite number (${s})`);
    }
    return num;
  }
  return s;
}

/**
 * Masks contents of single- and double-quoted strings with spaces and strips trailing
 * `#` comments so syntax checks never false-positive on quoted text or comments.
 */
function maskYamlQuotedAndComments(line) {
  let out = '';
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (inDouble) {
      if (ch === '\\' && i + 1 < line.length) {
        out += '  ';
        i++;
        continue;
      }
      if (ch === '"') {
        inDouble = false;
        out += '"';
      } else {
        out += ' ';
      }
      continue;
    }
    if (inSingle) {
      if (ch === "'") {
        if (line[i + 1] === "'") {
          out += '  ';
          i++;
          continue;
        }
        inSingle = false;
        out += "'";
      } else {
        out += ' ';
      }
      continue;
    }
    if (ch === '"') {
      inDouble = true;
      out += '"';
      continue;
    }
    if (ch === "'") {
      inSingle = true;
      out += "'";
      continue;
    }
    if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
      break;
    }
    out += ch;
  }
  return out.trimEnd();
}

/**
 * Fails closed on unsupported YAML 1.2 constructs (&anchor, *alias, <<: merge key,
 * explicit !!tag / !<...> / !local tag) anywhere outside quoted strings, comments,
 * and block scalar bodies.
 */
function assertSupportedYamlSyntax(text) {
  const rawLines = String(text ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').split('\n');
  let blockScalarParentIndent = null;

  for (let lineIdx = 0; lineIdx < rawLines.length; lineIdx++) {
    const line = rawLines[lineIdx];
    const trimmed = line.trim();
    const indent = line.length - line.trimStart().length;

    if (blockScalarParentIndent !== null) {
      if (trimmed === '' || indent > blockScalarParentIndent) continue;
      blockScalarParentIndent = null;
    }

    if (!trimmed || trimmed.startsWith('#') || trimmed === '---' || trimmed === '...') continue;

    const masked = maskYamlQuotedAndComments(trimmed);
    if (!masked) continue;

    // 1. Merge keys (`<<:`) anywhere outside quotes/comments (block or flow).
    if (/(?:^|[\s,{[\-])<<\s*:(?=\s|$|[\]},])/.test(masked)) {
      throw kbYamlUnsupported(`YAML merge key "<<" is not supported (line ${lineIdx + 1})`);
    }

    // 2. Explicit secondary/verbatim YAML tags anywhere outside quotes/comments.
    const secondaryTag = /!![A-Za-z0-9_/-]+/.exec(masked);
    if (secondaryTag) {
      throw kbYamlUnsupported(`explicit YAML tag "${secondaryTag[0]}" is not supported (line ${lineIdx + 1})`);
    }
    const verbatimTag = /!<[^>]+>/.exec(masked);
    if (verbatimTag) {
      throw kbYamlUnsupported(`explicit YAML tag "${verbatimTag[0]}" is not supported (line ${lineIdx + 1})`);
    }

    // 3. Flow-depth-aware scan for YAML node properties (`!`, `!local`, `&anchor`, `*alias`)
    // strictly at valid YAML value-start boundaries:
    // - Block context (flowDepth === 0): line start, after `- `, or after block `key: `.
    //   Commas inside plain block scalars (e.g. `Research, &Development`) are NOT boundaries.
    // - Flow context (flowDepth > 0): after `[`, `{`, `,`, or `:` (with zero or more spaces,
    //   catching flow pairs like `"name" :! 123` and `{"a":&x 1}`).
    let flowDepth = 0;
    let atValueStart = true;
    for (let i = 0; i < masked.length; i++) {
      const ch = masked[i];
      if (ch === ' ' || ch === '\t') continue;

      if ((ch === '[' || ch === '{') && (flowDepth > 0 || atValueStart)) {
        flowDepth++;
        atValueStart = true;
        continue;
      }
      if ((ch === ']' || ch === '}') && flowDepth > 0) {
        flowDepth--;
        atValueStart = false;
        continue;
      }
      if (flowDepth > 0 && (ch === ',' || ch === ':')) {
        atValueStart = true;
        continue;
      }
      if (flowDepth === 0) {
        if (ch === '-' && atValueStart && (i + 1 === masked.length || masked[i + 1] === ' ' || masked[i + 1] === '\t')) {
          atValueStart = true;
          continue;
        }
        if (ch === ':' && (i + 1 === masked.length || masked[i + 1] === ' ' || masked[i + 1] === '\t')) {
          atValueStart = true;
          continue;
        }
      }

      if (atValueStart) {
        const rest = masked.slice(i);
        const tagMatch = /^![^\s\[\]{},]*(?=\s|$|[\]},])/.exec(rest);
        if (tagMatch) {
          throw kbYamlUnsupported(`explicit YAML tag "${tagMatch[0]}" is not supported (line ${lineIdx + 1})`);
        }
        const anchorMatch = /^&[A-Za-z0-9_-]+/.exec(rest);
        if (anchorMatch) {
          throw kbYamlUnsupported(`YAML anchor "${anchorMatch[0]}" is not supported (line ${lineIdx + 1})`);
        }
        const aliasMatch = /^\*[A-Za-z0-9_-]+/.exec(rest);
        if (aliasMatch) {
          throw kbYamlUnsupported(`YAML alias "${aliasMatch[0]}" is not supported (line ${lineIdx + 1})`);
        }
        atValueStart = false;
      }
    }

    // Track block scalar headers (`|` / `>`) so indented scalar bodies are not scanned as YAML syntax.
    const colonIdx = findUnquotedColon(masked);
    if (colonIdx !== -1) {
      const afterColon = masked.slice(colonIdx + 1).trim();
      if (/^[|>][+-]?\d*[+-]?$/.test(afterColon)) {
        blockScalarParentIndent = masked.startsWith('- ') ? indent + 2 : indent;
      }
    } else if (/^-\s+[|>][+-]?\d*[+-]?$/.test(masked)) {
      blockScalarParentIndent = indent;
    }
  }
}

/**
 * Parses a YAML topic file (supporting block sequences, nested maps, flow arrays/objects,
 * quoted strings, and multiline block scalars `|`/`>`).
 */
export function parseModelYaml(text, opts = {}) {
  assertSupportedYamlSyntax(text);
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
    let joined;
    if (folded) {
      // Fold single newlines into spaces, keep blank lines as paragraph breaks
      joined = '';
      for (let k = 0; k < collected.length; k++) {
        if (collected[k] === '') {
          joined += '\n';
        } else {
          if (k > 0 && collected[k - 1] !== '') joined += ' ';
          joined += collected[k];
        }
      }
    } else {
      joined = collected.join('\n');
    }
    const result = chomp === 'strip' ? joined : joined + (collected.length ? '\n' : '');
    return { value: result, nextRawIdx: i };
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
        if (
          colonIdx !== -1 &&
          !strippedRest.startsWith('{') &&
          !strippedRest.startsWith('[') &&
          !strippedRest.startsWith('"') &&
          !strippedRest.startsWith("'")
        ) {
          const obj = {};
          const key = String(parseYamlValue(rest.slice(0, colonIdx), opts));
          const valRaw = rest.slice(colonIdx + 1).trim();
          const itemPropIndent = baseIndent + 2;
          const valNoComment = stripInlineComment(valRaw).trim();
          if (/^[|>][+-]?$/.test(valNoComment)) {
            const blk = readBlockScalar(lines[i].lineNo, itemPropIndent, valNoComment);
            obj[key] = blk.value;
            i++;
            while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
          } else if (valNoComment === '') {
            if (i + 1 < lines.length && lines[i + 1].indent > itemPropIndent) {
              const child = parseBlock(i + 1, itemPropIndent + 1);
              obj[key] = child.value;
              i = child.next;
            } else if (
              i + 1 < lines.length &&
              lines[i + 1].indent === itemPropIndent &&
              (lines[i + 1].text === '-' || lines[i + 1].text.startsWith('- '))
            ) {
              const child = parseBlock(i + 1, itemPropIndent);
              obj[key] = child.value;
              i = child.next;
            } else {
              obj[key] = null;
              i++;
            }
          } else {
            obj[key] = parseYamlValue(valRaw, opts);
            i++;
          }
          while (i < lines.length && lines[i].indent === itemPropIndent) {
            if (lines[i].text === '-' || lines[i].text.startsWith('- ')) break;
            const cIdx = findUnquotedColon(lines[i].text);
            if (cIdx === -1) {
              throw kbYamlUnsupported(`expected mapping key: value at line ${lines[i].lineNo + 1}`);
            }
            const k2 = String(parseYamlValue(lines[i].text.slice(0, cIdx), opts));
            const v2Raw = lines[i].text.slice(cIdx + 1).trim();
            const v2NoComment = stripInlineComment(v2Raw).trim();
            if (/^[|>][+-]?$/.test(v2NoComment)) {
              const blk = readBlockScalar(lines[i].lineNo, itemPropIndent, v2NoComment);
              obj[k2] = blk.value;
              i++;
              while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
            } else if (v2NoComment === '') {
              if (i + 1 < lines.length && lines[i + 1].indent > itemPropIndent) {
                const child = parseBlock(i + 1, itemPropIndent + 1);
                obj[k2] = child.value;
                i = child.next;
              } else if (
                i + 1 < lines.length &&
                lines[i + 1].indent === itemPropIndent &&
                (lines[i + 1].text === '-' || lines[i + 1].text.startsWith('- '))
              ) {
                const child = parseBlock(i + 1, itemPropIndent);
                obj[k2] = child.value;
                i = child.next;
              } else {
                obj[k2] = null;
                i++;
              }
            } else {
              obj[k2] = parseYamlValue(v2Raw, opts);
              i++;
            }
          }
          arr.push(obj);
        } else if (/^[|>][+-]?$/.test(strippedRest)) {
          const blk = readBlockScalar(lines[i].lineNo, baseIndent, strippedRest);
          arr.push(blk.value);
          i++;
          while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
        } else {
          arr.push(parseYamlValue(rest, opts));
          i++;
        }
      }
      return { value: arr, next: i };
    }

    const obj = {};
    let i = idx;
    while (i < lines.length && lines[i].indent === baseIndent) {
      const line = lines[i];
      if (line.text === '-' || line.text.startsWith('- ')) break;
      const cIdx = findUnquotedColon(line.text);
      if (cIdx === -1) {
        throw kbYamlUnsupported(`expected mapping key: value at line ${line.lineNo + 1}`);
      }
      const key = String(parseYamlValue(line.text.slice(0, cIdx), opts));
      const valRaw = line.text.slice(cIdx + 1).trim();
      const valNoComment = stripInlineComment(valRaw).trim();
      if (/^[|>][+-]?$/.test(valNoComment)) {
        const blk = readBlockScalar(line.lineNo, baseIndent, valNoComment);
        obj[key] = blk.value;
        i++;
        while (i < lines.length && lines[i].lineNo < blk.nextRawIdx) i++;
      } else if (valNoComment === '') {
        if (i + 1 < lines.length && lines[i + 1].indent >= baseIndent) {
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
        obj[key] = parseYamlValue(valRaw, opts);
        i++;
      }
    }
    return { value: obj, next: i };
  }

  if (lines.length === 0) return {};
  const trimmedAll = String(text ?? '').trim();
  if (trimmedAll.startsWith('{')) {
    if (trimmedAll.endsWith('}')) {
      try {
        const parsedJson = opts.preserveUnsafeIntegersAsText
          ? JSON.parse(trimmedAll)
          : parseJsonStrictNumbers(trimmedAll);
        if (parsedJson && typeof parsedJson === 'object' && !Array.isArray(parsedJson)) {
          return parsedJson;
        }
      } catch (err) {
        if (err?.code === 'kb_yaml_unsupported') throw err;
        if (lines.length === 1 && lines[0].text.startsWith('{') && lines[0].text.endsWith('}')) {
          const parsedFlow = parseYamlValue(lines[0].text, opts);
          if (parsedFlow && typeof parsedFlow === 'object' && !Array.isArray(parsedFlow)) {
            return parsedFlow;
          }
        }
      }
    }
    throw kbYamlUnsupported('unsupported or malformed top-level YAML flow mapping');
  }
  const parsedResult = parseBlock(0, 0);
  if (parsedResult.next < lines.length) {
    throw kbYamlUnsupported(`unexpected or unparseable YAML syntax at line ${lines[parsedResult.next].lineNo + 1}`);
  }
  const parsed = parsedResult.value;
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw kbYamlUnsupported('top-level model YAML document must be a mapping');
  }
  return parsed;
}

const YAML_RESERVED = new Set([
  'true', 'false', 'null', '~', 'yes', 'no', 'on', 'off', 'y', 'n',
]);

function formatYamlKey(key) {
  if (/^[A-Za-z_][A-Za-z0-9_-]*$/.test(key) && !YAML_RESERVED.has(key.toLowerCase())) {
    return key;
  }
  return JSON.stringify(key);
}

function formatYamlScalar(value) {
  if (value === null || value === undefined) return 'null';
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  if (typeof value === 'number') return Number.isFinite(value) ? String(value) : 'null';
  const str = String(value);
  if (
    str.length > 0 &&
    /^[A-Za-z][A-Za-z0-9_./-]*$/.test(str) &&
    !YAML_RESERVED.has(str.toLowerCase())
  ) {
    return str;
  }
  return JSON.stringify(str);
}

function orderedKeys(obj, preferredOrder = []) {
  const keys = Object.keys(obj).filter((k) => obj[k] !== undefined);
  const preferred = [];
  const rest = [];
  const prefSet = new Set(preferredOrder);
  for (const k of preferredOrder) {
    if (Object.prototype.hasOwnProperty.call(obj, k) && obj[k] !== undefined) {
      preferred.push(k);
    }
  }
  for (const k of keys) {
    if (!prefSet.has(k)) rest.push(k);
  }
  rest.sort((a, b) => a.localeCompare(b));
  return [...preferred, ...rest];
}

function isPrimitive(val) {
  return val === null || val === undefined || typeof val === 'string' || typeof val === 'number' || typeof val === 'boolean';
}

function canInlineArray(arr) {
  if (arr.length === 0) return true;
  if (arr.length > 8) return false;
  if (!arr.every(isPrimitive)) return false;
  const serialized = arr.map(formatYamlScalar);
  if (serialized.some((s) => s.includes('\\n'))) return false;
  const totalLen = serialized.reduce((sum, s) => sum + s.length + 2, 2);
  return totalLen <= 88;
}

function serializeYamlValue(value, indent, preferredChildOrder = []) {
  const pad = ' '.repeat(indent);
  if (isPrimitive(value)) {
    return formatYamlScalar(value);
  }
  if (Array.isArray(value)) {
    if (canInlineArray(value)) {
      return `[${value.map(formatYamlScalar).join(', ')}]`;
    }
    const lines = [];
    for (const item of value) {
      if (isPrimitive(item)) {
        lines.push(`${pad}- ${formatYamlScalar(item)}`);
      } else if (Array.isArray(item)) {
        if (canInlineArray(item)) {
          lines.push(`${pad}- [${item.map(formatYamlScalar).join(', ')}]`);
        } else {
          lines.push(`${pad}-`);
          lines.push(serializeYamlValue(item, indent + 2));
        }
      } else if (item && typeof item === 'object') {
        const keys = orderedKeys(item, preferredChildOrder);
        if (keys.length === 0) {
          lines.push(`${pad}- {}`);
          continue;
        }
        keys.forEach((k, idx) => {
          const v = item[k];
          const prefix = idx === 0 ? `${pad}- ` : `${pad}  `;
          const keyStr = formatYamlKey(k);
          const subOrder = k === 'provenance' ? PROVENANCE_FIELD_ORDER : [];
          if (isPrimitive(v) || (Array.isArray(v) && canInlineArray(v))) {
            lines.push(`${prefix}${keyStr}: ${serializeYamlValue(v, indent + 4, subOrder)}`);
          } else if (v && typeof v === 'object' && !Array.isArray(v) && Object.keys(v).filter((x) => v[x] !== undefined).length === 0) {
            lines.push(`${prefix}${keyStr}: {}`);
          } else {
            lines.push(`${prefix}${keyStr}:`);
            lines.push(serializeYamlValue(v, indent + 4, subOrder));
          }
        });
      }
    }
    return lines.join('\n');
  }
  if (typeof value === 'object') {
    const keys = orderedKeys(value, preferredChildOrder);
    if (keys.length === 0) return '{}';
    const lines = [];
    for (const k of keys) {
      const v = value[k];
      const keyStr = formatYamlKey(k);
      const subOrder = k === 'provenance' ? PROVENANCE_FIELD_ORDER : [];
      if (isPrimitive(v) || (Array.isArray(v) && canInlineArray(v))) {
        lines.push(`${pad}${keyStr}: ${serializeYamlValue(v, indent + 2, subOrder)}`);
      } else if (v && typeof v === 'object' && !Array.isArray(v) && Object.keys(v).filter((x) => v[x] !== undefined).length === 0) {
        lines.push(`${pad}${keyStr}: {}`);
      } else {
        lines.push(`${pad}${keyStr}:`);
        lines.push(serializeYamlValue(v, indent + 2, subOrder));
      }
    }
    return lines.join('\n');
  }
  return formatYamlScalar(value);
}

/**
 * Serializes a model topic document into canonical, deterministic, human-readable YAML 1.2.
 */
export function serializeModelYaml(doc) {
  if (!doc || typeof doc !== 'object') return '';
  const keys = orderedKeys(doc, STANDARD_COLLECTIONS);
  const sections = [];
  for (const key of keys) {
    const val = doc[key];
    if (val === undefined) continue;
    if (Array.isArray(val) && val.length === 0) continue;
    const keyStr = formatYamlKey(key);
    const childOrder = FIELD_ORDER_BY_COLLECTION[key] ?? ['id', 'kind', 'name', 'title'];
    if (Array.isArray(val)) {
      if (canInlineArray(val)) {
        sections.push(`${keyStr}: [${val.map(formatYamlScalar).join(', ')}]`);
      } else {
        sections.push(`${keyStr}:\n${serializeYamlValue(val, 2, childOrder)}`);
      }
    } else if (isPrimitive(val)) {
      sections.push(`${keyStr}: ${formatYamlScalar(val)}`);
    } else if (val && typeof val === 'object') {
      const subKeys = Object.keys(val).filter((k) => val[k] !== undefined);
      if (subKeys.length === 0) {
        sections.push(`${keyStr}: {}`);
      } else {
        sections.push(`${keyStr}:\n${serializeYamlValue(val, 2, childOrder)}`);
      }
    }
  }
  return sections.length > 0 ? `${sections.join('\n\n')}\n` : '{}\n';
}

// ===========================================================================
// 2. Vault Filesystem Helpers & Graph Loader (Zero-Rhizome)
// ===========================================================================

function sha256Hex(bufOrStr) {
  return createHash('sha256').update(bufOrStr).digest('hex');
}

function toStringList(value) {
  if (value == null) return [];
  if (typeof value === 'string') {
    const t = value.trim();
    return t ? [t] : [];
  }
  if (!Array.isArray(value)) return [];
  const out = [];
  const seen = new Set();
  for (const item of value) {
    if (typeof item !== 'string') continue;
    const t = item.trim();
    if (t && !seen.has(t)) {
      seen.add(t);
      out.push(t);
    }
  }
  return out;
}

function parseFrontmatter(markdown) {
  const clean = String(markdown ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const m = /^---\n([\s\S]*?)\n---(?:\n|$)/.exec(clean);
  if (!m) return {};
  return parseModelYaml(m[1], { preserveUnsafeIntegersAsText: true });
}

async function readSelection(base) {
  try {
    return JSON.parse(await readFile(join(base, '.rhizome/modules/ao-kb/bindings/selection.json'), 'utf8'));
  } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw error;
  }
}

async function readRegisteredProducts(base) {
  const set = new Set();
  try {
    const manifest = JSON.parse(
      await readFile(join(base, '.rhizome/modules/ao-kb/bindings/knowledge-manifest.json'), 'utf8'),
    );
    for (const p of manifest?.context?.products ?? []) {
      if (typeof p === 'string' && p.trim()) set.add(p.trim());
    }
  } catch { /* optional */ }
  try {
    const vaultMd = await readFile(join(base, '.kb/config/vault.md'), 'utf8');
    const fm = parseFrontmatter(vaultMd);
    for (const p of toStringList(fm.products)) set.add(p);
  } catch { /* optional */ }
  try {
    const entries = await readdir(join(base, 'products'), { withFileTypes: true });
    for (const e of entries) {
      if (e.isDirectory()) set.add(e.name);
    }
  } catch { /* optional */ }
  return [...set].sort();
}

async function assertContainedPath(base, relPath, { mustExist = false } = {}) {
  const normalized = String(relPath ?? '').replace(/\\/g, '/').replace(/^\.\//, '');
  if (!safeLocalPath(normalized)) {
    throw new Error(`kb_invalid_path: invalid vault-relative path "${relPath}"`);
  }
  const segments = normalized.split('/');
  let walk = base;
  for (let i = 0; i < segments.length; i++) {
    walk = join(walk, segments[i]);
    try {
      const st = await lstat(walk);
      if (st.isSymbolicLink()) {
        throw new Error(`kb_symlink_refused: symlinks are not supported (${normalized})`);
      }
    } catch (err) {
      if (err.code === 'ENOENT') {
        if (mustExist) throw err;
        break;
      }
      throw err;
    }
  }
  const abs = resolve(base, normalized);
  const rel = relative(base, abs);
  if (rel === '..' || rel.startsWith(`..${sep}`) || resolve(base, rel) !== abs) {
    throw new Error(`kb_path_escape: path escapes vault root (${normalized})`);
  }
  return { abs, rel: normalized };
}

async function walkFiles(base, startRel, filterFn) {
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
      if (entry.isSymbolicLink()) continue;
      if (
        entry.isDirectory() &&
        (entry.name.endsWith('.lock') ||
          entry.name.endsWith('.lock.recover') ||
          entry.name.includes('.lock.stale.'))
      ) {
        continue;
      }
      const childRel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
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

function hydrateYamlRecord(raw, collection, relPath) {
  const rec = {
    ...raw,
    aoId: raw.id,
    notePath: relPath,
    _collection: collection,
    _type: COLLECTION_TO_TYPE[collection] ?? collection,
    _storage: 'yaml',
  };
  if (collection === 'claims' && raw.provenance && typeof raw.provenance === 'object') {
    if (raw.provenance.source !== undefined) rec.provenanceSource = raw.provenance.source;
    if (raw.provenance.locator !== undefined) rec.passageLocator = raw.provenance.locator;
    if (raw.provenance.quote_hash !== undefined) rec.provenanceQuoteHash = raw.provenance.quote_hash;
    if (raw.provenance.speaker !== undefined) rec.provenanceSpeaker = raw.provenance.speaker;
    if (raw.provenance.speaker_role !== undefined) rec.provenanceSpeakerRole = raw.provenance.speaker_role;
    if (raw.provenance.extracted_by !== undefined) rec.provenanceExtractedBy = raw.provenance.extracted_by;
  }
  return rec;
}

function extractMarkdownLinks(body) {
  const links = [];
  const connections = [];
  const sources = [];
  const lines = String(body ?? '').split('\n');
  let section = null;
  for (const line of lines) {
    const heading = /^##\s+(.+?)\s*$/.exec(line.trim());
    if (heading) {
      section = heading[1].toLowerCase();
      continue;
    }
    const connMatch = /^\s*-\s*([A-Za-z0-9_-]+)::\s*\[\[([^\]|#^\n]+)/.exec(line);
    if (section === 'connections' && connMatch) {
      connections.push({ relation: connMatch[1], target: linkReference(connMatch[2]) });
    }
    let m;
    const re = /\[\[([^\]|#^\n]+)/g;
    while ((m = re.exec(line)) !== null) {
      const target = linkReference(m[1]);
      if (!target) continue;
      if (section === 'sources') sources.push(target);
      else links.push(target);
    }
  }
  return { links, connections, sources };
}

function firstHeading(body) {
  const m = /^#\s+(.+?)\s*$/m.exec(String(body ?? ''));
  return m ? m[1].trim() : null;
}

/**
 * Loads the complete vault knowledge & modeling graph directly from disk (zero `rzm`).
 */
export async function loadVaultGraph(root, opts = {}) {
  const base = await realpath(root);
  const explicitProduct =
    opts.product !== undefined && opts.product !== null && opts.product !== ''
      ? opts.product
      : null;
  const selection = explicitProduct === null ? await readSelection(base) : null;
  const selectedProduct =
    explicitProduct ??
    (selection?.mode === 'native'
      ? null
      : typeof selection?.product === 'string' && selection.product.trim()
        ? selection.product.trim()
        : null);
  const registeredProducts = await readRegisteredProducts(base);

  const items = [];
  const claims = [];
  const rules = [];
  const attributes = [];
  const transitions = [];
  const checks = [];
  const extraRecords = [];
  const sources = [];
  const assertions = [];
  const concepts = [];
  const artifacts = [];

  const unreadableFiles = [];
  const buckets = { items, claims, rules, attributes, transitions, checks };

  // 1. Walk YAML model files: model/**/*.yaml and products/*/model/**/*.yaml
  const modelFiles = [
    ...(await walkFiles(base, 'model', (rel) => rel.endsWith('.yaml') || rel.endsWith('.yml'))),
  ];
  for (const prod of registeredProducts) {
    modelFiles.push(
      ...(await walkFiles(base, `products/${prod}/model`, (rel) => rel.endsWith('.yaml') || rel.endsWith('.yml'))),
    );
  }
  modelFiles.sort();

  for (const relPath of modelFiles) {
    let text;
    try {
      text = await readFile(resolve(base, relPath), 'utf8');
    } catch (err) {
      unreadableFiles.push({
        path: relPath,
        storage: 'yaml',
        code: err?.code ?? 'kb_read_error',
        error: err instanceof Error ? err.message : String(err),
      });
      continue;
    }
    let doc;
    try {
      doc = parseModelYaml(text);
    } catch (err) {
      unreadableFiles.push({
        path: relPath,
        storage: 'yaml',
        code: err?.code ?? 'kb_parse_error',
        error: err instanceof Error ? err.message : String(err),
      });
      continue;
    }
    for (const [colName, value] of Object.entries(doc)) {
      if (!Array.isArray(value)) continue;
      for (const raw of value) {
        if (!raw || typeof raw !== 'object' || !raw.id) continue;
        const hydrated = hydrateYamlRecord(raw, colName, relPath);
        if (buckets[colName]) buckets[colName].push(hydrated);
        else extraRecords.push(hydrated);
      }
    }
  }

  // 2. Walk Markdown spine: sources/, assertions/, concepts/, artifacts/ (+ products/<slug>/...)
  const mdDirs = [
    { dir: 'sources', type: 'Source', bucket: sources, skipRaw: true },
    { dir: 'assertions', type: 'Assertion', bucket: assertions },
    { dir: 'concepts', type: 'Concept', bucket: concepts },
    { dir: 'artifacts', type: 'Artifact', bucket: artifacts },
  ];
  for (const prod of registeredProducts) {
    mdDirs.push(
      { dir: `products/${prod}/sources`, type: 'Source', bucket: sources, skipRaw: true },
      { dir: `products/${prod}/assertions`, type: 'Assertion', bucket: assertions },
      { dir: `products/${prod}/concepts`, type: 'Concept', bucket: concepts },
      { dir: `products/${prod}/artifacts`, type: 'Artifact', bucket: artifacts },
    );
  }

  for (const spec of mdDirs) {
    const files = await walkFiles(base, spec.dir, (rel) => {
      if (!rel.endsWith('.md')) return false;
      if (spec.skipRaw && /(?:^|\/)sources\/_raw\//.test(rel)) return false;
      return true;
    });
    for (const relPath of files) {
      let text;
      try {
        text = await readFile(resolve(base, relPath), 'utf8');
      } catch (err) {
        unreadableFiles.push({
          path: relPath,
          storage: 'markdown',
          code: err?.code ?? 'kb_read_error',
          error: err instanceof Error ? err.message : String(err),
        });
        continue;
      }
      let fm;
      try {
        fm = parseFrontmatter(text);
      } catch (err) {
        unreadableFiles.push({
          path: relPath,
          storage: 'markdown',
          code: err?.code ?? 'kb_frontmatter_parse_error',
          error: err instanceof Error ? err.message : String(err),
        });
        continue;
      }
      const body = noteBody(text);
      const stem = basename(relPath, '.md');
      const prov = fm.provenance && typeof fm.provenance === 'object' ? fm.provenance : {};
      const extracted = extractMarkdownLinks(body);
      const fmId = typeof fm.id === 'string' && fm.id.trim() ? fm.id.trim() : null;
      const rec = {
        ...fm,
        id: fmId ?? stem,
        aoId: fmId ?? stem,
        _frontmatterId: fmId,
        stem,
        path: relPath,
        notePath: relPath,
        title: fm.headline ?? fm.name ?? fm.title ?? firstHeading(body) ?? stem,
        body,
        _type: spec.type,
        _collection: spec.dir.split('/').pop(),
        _storage: 'markdown',
        _mdLinks: extracted.links,
        _mdConnections: extracted.connections,
        _mdSources: extracted.sources,
      };
      if (spec.type === 'Assertion') {
        const src = sourceReference(body, typeof prov.source === 'string' ? prov.source : undefined);
        if (src) rec.provenanceSource = src;
        if (typeof prov.locator === 'string') rec.provenanceLocator = prov.locator;
        if (typeof prov.quote_hash === 'string') rec.provenanceQuoteHash = prov.quote_hash;
      }
      spec.bucket.push(rec);
    }
  }

  // 3. Load legacy `.kb/curation/_conflicts.md` (and products/<slug>/.kb/curation/_conflicts.md) if present.
  const conflicts = [];
  const conflictPaths = [
    '.kb/curation/_conflicts.md',
    ...registeredProducts.map((prod) => `products/${prod}/.kb/curation/_conflicts.md`),
  ];
  for (const relPath of conflictPaths) {
    let text;
    try {
      text = await readFile(resolve(base, relPath), 'utf8');
    } catch (err) {
      if (err && err.code === 'ENOENT') continue;
      unreadableFiles.push({
        path: relPath,
        storage: 'markdown',
        code: err?.code ?? 'kb_read_error',
        error: err instanceof Error ? err.message : String(err),
      });
      continue;
    }
    let currentGroup = '';
    let current = null;
    const flush = () => {
      if (!current) return;
      const fields = current.fields;
      const rawState = String(fields.state ?? fields.status ?? '').trim().toLowerCase();
      const groupLower = currentGroup.toLowerCase();
      const status =
        rawState ||
        (groupLower.includes('settled') || groupLower.includes('resolved') ? 'resolved' : 'open');
      const impactText = String(fields['impact override'] ?? fields.impact ?? '').trim().toLowerCase();
      const severity = String(fields.severity ?? '').trim().toLowerCase() || (impactText.includes('blocking') ? 'high' : 'medium');
      const blocking = impactText.includes('blocking') && !impactText.includes('non-blocking');
      conflicts.push({
        id: current.id,
        aoId: current.id,
        title: current.title,
        status,
        severity,
        blocking,
        claims: current.claims,
        notePath: relPath,
        path: relPath,
        _type: 'ConflictEntry',
        _storage: 'markdown',
      });
      current = null;
    };
    for (const rawLine of text.replace(/\r\n?/g, '\n').split('\n')) {
      const h2 = /^##\s+(.+?)\s*$/.exec(rawLine);
      if (h2) {
        flush();
        currentGroup = h2[1].trim();
        continue;
      }
      const h3 = /^###\s+(cf-[A-Za-z0-9_-]+)(?::\s*(.+?))?\s*$/.exec(rawLine);
      if (h3) {
        flush();
        current = {
          id: h3[1].trim(),
          title: (h3[2] || h3[1]).trim(),
          fields: {},
          claims: [],
        };
        continue;
      }
      if (!current) continue;
      const fld = /^\s*-\s+\*\*([^*]+)\*\*:\s*(.+?)\s*$/.exec(rawLine);
      if (fld) {
        const key = fld[1].trim().toLowerCase();
        const val = fld[2].trim();
        current.fields[key] = val;
        for (const m of val.matchAll(/\[\[([^\]]+)\]\]/g)) {
          const stem = linkReference(m[1]);
          if (stem && !current.claims.includes(stem)) current.claims.push(stem);
        }
      }
    }
    flush();
  }

  const allRecords = [
    ...items,
    ...claims,
    ...rules,
    ...attributes,
    ...transitions,
    ...checks,
    ...extraRecords,
    ...sources,
    ...assertions,
    ...concepts,
    ...artifacts,
  ];

  const byId = new Map();
  const byStem = new Map();
  const byPath = new Map();
  const mdByStem = new Map();
  const mdByAoId = new Map();
  const addMdEntry = (map, key, rec) => {
    if (!key) return;
    let list = map.get(key);
    if (!list) {
      list = [];
      map.set(key, list);
    }
    if (!list.some((existing) => existing.notePath === rec.notePath)) {
      list.push(rec);
    }
  };
  for (const rec of allRecords) {
    const id = String(rec.aoId ?? rec.id ?? '').trim();
    if (id && !byId.has(id)) byId.set(id, rec);
    if (rec.stem && !byStem.has(rec.stem)) byStem.set(rec.stem, rec);
    if (rec.notePath && !byPath.has(rec.notePath)) byPath.set(rec.notePath, rec);
    if (rec._storage === 'markdown') {
      addMdEntry(mdByStem, rec.stem, rec);
      if (rec._frontmatterId) addMdEntry(mdByAoId, rec._frontmatterId, rec);
    }
  }

  unreadableFiles.sort((a, b) => a.path.localeCompare(b.path));

  return {
    base,
    selectedProduct,
    registeredProducts,
    items,
    claims,
    rules,
    attributes,
    transitions,
    checks,
    extraRecords,
    sources,
    assertions,
    conflicts,
    concepts,
    artifacts,
    allRecords,
    unreadableFiles,
    byId,
    byStem,
    byPath,
    mdByStem,
    mdByAoId,
  };
}

const SOURCE_OWNERSHIP_PATH = '.rhizome/source-ownership.yml';

/**
 * Reads `.rhizome/source-ownership.yml` using the same contract as Rhizome's native
 * writers (`pkg/sourceownership` and `agentic-engineering/write-lib.mjs`).
 * Returns `[]` if absent; throws on malformed/unreadable declarations (fail closed).
 */
function readSourceOwnership(root) {
  let text;
  try {
    text = readFileSync(join(root, SOURCE_OWNERSHIP_PATH), 'utf8');
  } catch (err) {
    if (err && err.code === 'ENOENT') return [];
    throw err;
  }
  const sources = [];
  let source = null;
  let inPaths = false;
  const scalar = (v) =>
    v
      .replace(/\s+#.*$/, '')
      .trim()
      .replace(/^(["'])(.*)\1$/, '$2');
  for (const [i, line] of text.split(/\r?\n/).entries()) {
    if (/^\s*(#.*)?$/.test(line) || /^sources:\s*(\[\s*\])?\s*(#.*)?$/.test(line)) continue;
    const entry = line.match(/^(\s*)(- +)?(owner|reason|paths):\s*(.*)$/);
    const item = line.match(/^\s+- +(.*)$/);
    if (entry && (entry[2] || source)) {
      if (entry[2]) sources.push((source = { owner: '', reason: '', paths: [] }));
      const value = scalar(entry[4]);
      inPaths = entry[3] === 'paths' && value === '';
      if (entry[3] !== 'paths') {
        source[entry[3]] = value;
      } else if (value.startsWith('[') && value.endsWith(']')) {
        source.paths.push(...value.slice(1, -1).split(',').map(scalar).filter(Boolean));
      } else if (value) {
        throw new Error(`${SOURCE_OWNERSHIP_PATH} line ${i + 1}: paths must be a list`);
      }
    } else if (item && inPaths) {
      source.paths.push(scalar(item[1]));
    } else {
      throw new Error(`${SOURCE_OWNERSHIP_PATH} line ${i + 1} is not a source owner, reason, or path`);
    }
  }
  for (const [i, s] of sources.entries()) {
    if (!s.owner || !s.reason || !s.paths.length) {
      throw new Error(`${SOURCE_OWNERSHIP_PATH} entry ${i + 1} needs owner, reason, and paths`);
    }
  }
  return sources;
}

/**
 * Refuses writes to paths reserved by `.rhizome/source-ownership.yml`, matching both
 * the vault-relative path and its realpath-resolved physical location.
 */
function assertWritableBySourceOwnership(base, relFile) {
  const normalizedRel = relFile.split(sep).join('/');
  const caseInsensitive = process.platform === 'darwin' || process.platform === 'win32';
  const eqPath = (a, b) => (caseInsensitive ? a.toLowerCase() === b.toLowerCase() : a === b);
  const realRoot = realpathSync(base);
  const fullPath = join(base, relFile);
  let physicalAbs;
  if (existsSync(fullPath)) {
    physicalAbs = realpathSync(fullPath);
  } else {
    let parent = dirname(fullPath);
    while (!existsSync(parent)) {
      const nextParent = dirname(parent);
      if (nextParent === parent) break;
      parent = nextParent;
    }
    physicalAbs = join(realpathSync(parent), relative(parent, fullPath));
  }
  const physical = relative(realRoot, physicalAbs).split(sep).join('/');
  if (eqPath(normalizedRel, SOURCE_OWNERSHIP_PATH) || eqPath(physical, SOURCE_OWNERSHIP_PATH)) {
    const err = new Error(
      `kb_source_owned: ${normalizedRel} is read-only (source ownership configuration): Change source ownership explicitly in repository configuration.`,
    );
    err.code = 'kb_source_owned';
    throw err;
  }

  let sources;
  try {
    sources = readSourceOwnership(base);
  } catch (cause) {
    const err = new Error(
      `kb_source_ownership_invalid: cannot read ${SOURCE_OWNERSHIP_PATH} (${cause instanceof Error ? cause.message : cause}); nothing was written`,
    );
    err.code = 'kb_source_ownership_invalid';
    throw err;
  }
  if (!sources.length) return;
  const matchesGlob = posix.matchesGlob;
  if (typeof matchesGlob !== 'function') {
    const err = new Error(
      `kb_source_ownership_unsupported: checking ${SOURCE_OWNERSHIP_PATH} needs Node 20.17 or later; nothing was written`,
    );
    err.code = 'kb_source_ownership_unsupported';
    throw err;
  }
  const matchesPattern = (candidate, pattern) =>
    matchesGlob(candidate, pattern) ||
    (caseInsensitive && matchesGlob(candidate.toLowerCase(), pattern.toLowerCase()));
  const owner = sources.find((s) =>
    s.paths.some((pattern) => matchesPattern(normalizedRel, pattern) || matchesPattern(physical, pattern)),
  );
  if (owner) {
    const err = new Error(
      `kb_source_owned: ${normalizedRel} is read-only (${owner.owner}): ${owner.reason}`,
    );
    err.code = 'kb_source_owned';
    throw err;
  }
}

// ===========================================================================
// 3. `apply`, `link`, `cite`, `supersede` (Atomic Maintenance)
// ===========================================================================

function extractConventionPredicates(rules) {
  const allowed = new Set();
  for (const rule of rules) {
    if (String(rule?.ruleKind ?? '').trim().toLowerCase() !== 'modeling_convention') continue;
    for (const field of ['allowedPredicates', 'predicates', 'customPredicates']) {
      for (const p of toStringList(rule[field])) allowed.add(p);
    }
    for (const textField of [rule.action, rule.condition, rule.title]) {
      if (typeof textField !== 'string') continue;
      // Match `predicates: [a, b]`
      for (const listMatch of textField.matchAll(/predicates?\s*[:=]\s*\[([^\]]+)\]/gi)) {
        for (const item of listMatch[1].split(',')) {
          const clean = item.trim().replace(/^["'`]|["'`]$/g, '');
          if (clean) allowed.add(clean);
        }
      }
      // Match backticked snake_case identifiers like `reconciles_against`
      const tickRe = /`([a-z][a-z0-9_-]{1,60})`/g;
      let m;
      while ((m = tickRe.exec(textField)) !== null) {
        allowed.add(m[1]);
      }
      // Match double- or single-quoted identifiers after `predicate(s)`, e.g. `predicate "reconciles_against"` or `predicate: "reconciles_against"`
      const quotedPredPhraseRe =
        /\bpredicates?\b(?:\s*[:=]\s*|\s+)(["'][a-z][a-z0-9_-]{1,60}["'](?:\s*(?:,|\/|\bor\b|\band\b)\s*["'][a-z][a-z0-9_-]{1,60}["'])*)/gi;
      let pm;
      while ((pm = quotedPredPhraseRe.exec(textField)) !== null) {
        const innerRe = /["']([a-z][a-z0-9_-]{1,60})["']/g;
        let im;
        while ((im = innerRe.exec(pm[1])) !== null) {
          allowed.add(im[1]);
        }
      }
    }
  }
  return allowed;
}

function collectRecordRefIds(rec, col = null) {
  const refs = [];
  const seen = new Set();
  const add = (val) => {
    for (const s of toStringList(val)) {
      if (!seen.has(s)) {
        seen.add(s);
        refs.push(s);
      }
    }
  };
  const fields = col ? referenceFieldsForCollection(col) : REFERENCE_FIELDS;
  for (const f of fields) {
    if (rec[f] !== undefined) add(rec[f]);
  }
  if (rec.provenance && typeof rec.provenance === 'object' && rec.provenance.source) {
    add(rec.provenance.source);
  }
  return refs;
}

function assertValidModelPath(relFile) {
  if (!VALID_MODEL_FILE_RE.test(relFile)) {
    const err = new Error(
      `kb_invalid_model_path: target file must match model/<path>.yaml or products/<slug>/model/<path>.yaml (${relFile})`,
    );
    err.code = 'kb_invalid_model_path';
    throw err;
  }
}

function isPidRunning(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    if (err.code === 'ESRCH') return false;
    return true;
  }
}

function isTransientWinFsError(err) {
  return (
    process.platform === 'win32' &&
    (err?.code === 'EPERM' || err?.code === 'EACCES' || err?.code === 'EBUSY')
  );
}

function isContendedLockError(err) {
  return err?.code === 'EEXIST' || isTransientWinFsError(err);
}

async function unlinkRetry(filePath, attempts = 6) {
  for (let attempt = 0; attempt < attempts; attempt++) {
    try {
      await unlink(filePath);
      return;
    } catch (err) {
      if (err?.code === 'ENOENT') return;
      if (isTransientWinFsError(err) && attempt + 1 < attempts) {
        await new Promise((r) => setTimeout(r, 15 * (attempt + 1)));
        continue;
      }
      throw err;
    }
  }
}

async function renameRetry(src, dest, attempts = 6) {
  for (let attempt = 0; attempt < attempts; attempt++) {
    try {
      await rename(src, dest);
      return;
    } catch (err) {
      if (isTransientWinFsError(err) && attempt + 1 < attempts) {
        await new Promise((r) => setTimeout(r, 20 * (attempt + 1)));
        continue;
      }
      throw err;
    }
  }
}

async function withFileLock(absFile, fn, { timeoutMs = 10_000 } = {}) {
  await mkdir(dirname(absFile), { recursive: true });
  const lockPath = `${absFile}.lock`;
  const recoverPath = `${lockPath}.recover`;
  const token = randomUUID();
  const candidate = `${lockPath}.${token}.tmp`;
  const recoverCandidate = `${recoverPath}.${token}.tmp`;
  const ownerBytes = JSON.stringify({ pid: process.pid, token, acquiredAt: Date.now() });
  const deadline = Date.now() + timeoutMs;
  let acquired = false;

  await writeFile(candidate, ownerBytes, 'utf8');
  try {
    while (!acquired) {
      try {
        await link(candidate, lockPath);
        acquired = true;
      } catch (err) {
        if (!isContendedLockError(err)) throw err;

        // Serialize stale-lock inspection + takeover behind an atomic `.recover` link mutex.
        // Ordinary writers NEVER delete another writer's `.recover` mutex, eliminating stale-recovery races.
        let gotRecover = false;
        await writeFile(recoverCandidate, ownerBytes, 'utf8');
        try {
          await link(recoverCandidate, recoverPath);
          gotRecover = true;
        } catch (recErr) {
          if (!isContendedLockError(recErr)) throw recErr;
        } finally {
          await unlinkRetry(recoverCandidate).catch(() => {});
        }

        if (gotRecover) {
          try {
            let shouldRecover = false;
            let lockMissing = false;
            try {
              const owner = JSON.parse(await readFile(lockPath, 'utf8'));
              // Never evict a lock whose owner PID is alive, regardless of age.
              if (Number.isInteger(owner?.pid) && owner.pid > 0 && !isPidRunning(owner.pid)) {
                shouldRecover = true;
              }
            } catch (readErr) {
              if (readErr.code === 'ENOENT') {
                lockMissing = true;
              }
            }

            if (shouldRecover || lockMissing) {
              let unlinkContended = false;
              if (shouldRecover) {
                await unlinkRetry(lockPath).catch((unlinkErr) => {
                  if (unlinkErr.code === 'ENOENT') return;
                  if (isTransientWinFsError(unlinkErr)) {
                    unlinkContended = true;
                    return;
                  }
                  throw unlinkErr;
                });
              }
              if (!unlinkContended) {
                try {
                  await link(candidate, lockPath);
                  acquired = true;
                } catch (takeoverErr) {
                  if (!isContendedLockError(takeoverErr)) throw takeoverErr;
                }
              }
            }
          } finally {
            try {
              const recOwner = JSON.parse(await readFile(recoverPath, 'utf8'));
              if (recOwner?.token === token) {
                await unlinkRetry(recoverPath).catch(() => {});
              }
            } catch {
              // ignore if already gone
            }
          }
          if (acquired) break;
        }

        if (Date.now() >= deadline) {
          let detail = '';
          try {
            const recOwner = JSON.parse(await readFile(recoverPath, 'utf8'));
            if (Number.isInteger(recOwner?.pid) && !isPidRunning(recOwner.pid)) {
              detail = ` (stale recovery lock held by dead PID ${recOwner.pid} at ${recoverPath}; remove it to recover)`;
            }
          } catch {
            // no stale recovery lock
          }
          const lockErr = new Error(`kb_file_locked: could not acquire lock for ${absFile}${detail}`);
          lockErr.code = 'kb_file_locked';
          throw lockErr;
        }
        await new Promise((r) => setTimeout(r, 15 + Math.floor(Math.random() * 20)));
      }
    }
  } finally {
    await unlinkRetry(candidate).catch(() => {});
  }

  try {
    return await fn();
  } finally {
    try {
      const owner = JSON.parse(await readFile(lockPath, 'utf8'));
      if (owner?.token === token) {
        await unlinkRetry(lockPath).catch(() => {});
      }
    } catch {
      // ignore if already gone
    }
  }
}

function resolveStrictReference(target, refSpec, proposedYamlById, vault, { recordId, col, field }) {
  if (refSpec.allowYaml) {
    const yamlRec = proposedYamlById.get(target);
    if (yamlRec) {
      if (refSpec.types && !refSpec.types.includes(yamlRec._type)) {
        const err = new Error(
          `kb_ref_unresolved: record "${recordId}" (${col}) field "${field}" references "${target}" of type "${yamlRec._type}", expected ${refSpec.types.join(' | ')}`,
        );
        err.code = 'kb_ref_unresolved';
        throw err;
      }
      return yamlRec;
    }
  }

  if (refSpec.allowMarkdown) {
    const filterTyped = (list) =>
      refSpec.types ? list.filter((m) => refSpec.types.includes(m._type)) : list;

    // Match Rhizome's exact lookup precedence: $fileStem first, then frontmatter id / aoId.
    const stemMatches = filterTyped(vault.mdByStem.get(target) ?? []);
    if (stemMatches.length > 1) {
      const err = new Error(
        `kb_ref_ambiguous: record "${recordId}" (${col}) field "${field}" references ambiguous target "${target}" (${stemMatches.map((m) => m.notePath).join(', ')})`,
      );
      err.code = 'kb_ref_ambiguous';
      throw err;
    }
    if (stemMatches.length === 1) {
      return stemMatches[0];
    }

    const aoIdMatches = filterTyped(vault.mdByAoId.get(target) ?? []);
    if (aoIdMatches.length > 1) {
      const err = new Error(
        `kb_ref_ambiguous: record "${recordId}" (${col}) field "${field}" references ambiguous target "${target}" (${aoIdMatches.map((m) => m.notePath).join(', ')})`,
      );
      err.code = 'kb_ref_ambiguous';
      throw err;
    }
    if (aoIdMatches.length === 1) {
      return aoIdMatches[0];
    }
  }

  const err = new Error(
    `kb_ref_unresolved: record "${recordId}" (${col}) field "${field}" references unknown target "${target}"`,
  );
  err.code = 'kb_ref_unresolved';
  throw err;
}

function validateRecordFieldTypes(col, rec) {
  if (rec.id === undefined || rec.id === null) {
    const err = new Error(`kb_missing_id: every record in "${col}" must have a non-empty string "id"`);
    err.code = 'kb_missing_id';
    throw err;
  }
  if (typeof rec.id !== 'string') {
    const err = new Error(`kb_invalid_field_type: record in "${col}" field "id" must be a non-empty string`);
    err.code = 'kb_invalid_field_type';
    throw err;
  }
  const id = rec.id.trim();
  if (!id) {
    const err = new Error(`kb_missing_id: every record in "${col}" must have a non-empty string "id"`);
    err.code = 'kb_missing_id';
    throw err;
  }

  const schema = FIELD_SCHEMAS_BY_COLLECTION[col];
  if (!schema) {
    if (rec.products !== undefined && rec.products !== null) {
      if (!Array.isArray(rec.products) || !rec.products.every((el) => typeof el === 'string' && el.trim().length > 0)) {
        const err = new Error(
          `kb_invalid_field_type: record "${id}" (${col}) field "products" must be an array of non-empty strings`,
        );
        err.code = 'kb_invalid_field_type';
        throw err;
      }
    }
    return id;
  }

  for (const f of schema.integer) {
    const val = rec[f];
    if (val !== undefined && val !== null) {
      if (typeof val !== 'number' || !Number.isSafeInteger(val)) {
        const err = new Error(
          `kb_invalid_field_type: record "${id}" (${col}) field "${f}" must be a safe integer`,
        );
        err.code = 'kb_invalid_field_type';
        throw err;
      }
    }
  }

  for (const f of schema.boolean) {
    const val = rec[f];
    if (val !== undefined && val !== null && typeof val !== 'boolean') {
      const err = new Error(
        `kb_invalid_field_type: record "${id}" (${col}) field "${f}" must be a boolean`,
      );
      err.code = 'kb_invalid_field_type';
      throw err;
    }
  }

  for (const f of schema.string) {
    if (f === 'id') continue;
    const val = rec[f];
    if (val !== undefined && val !== null && typeof val !== 'string') {
      const err = new Error(
        `kb_invalid_field_type: record "${id}" (${col}) field "${f}" must be a string`,
      );
      err.code = 'kb_invalid_field_type';
      throw err;
    }
  }

  for (const f of schema.stringArray) {
    const val = rec[f];
    if (val !== undefined && val !== null) {
      if (!Array.isArray(val) || !val.every((el) => typeof el === 'string' && el.trim().length > 0)) {
        const err = new Error(
          `kb_invalid_field_type: record "${id}" (${col}) field "${f}" must be an array of non-empty strings`,
        );
        err.code = 'kb_invalid_field_type';
        throw err;
      }
    }
  }

  if (col === 'claims' && rec.provenance !== undefined && rec.provenance !== null) {
    if (typeof rec.provenance !== 'object' || Array.isArray(rec.provenance)) {
      const err = new Error(
        `kb_invalid_field_type: record "${id}" (claims) field "provenance" must be an object`,
      );
      err.code = 'kb_invalid_field_type';
      throw err;
    }
    for (const pf of PROVENANCE_FIELD_ORDER) {
      const pv = rec.provenance[pf];
      if (pv !== undefined && pv !== null && typeof pv !== 'string') {
        const err = new Error(
          `kb_invalid_field_type: record "${id}" (claims) field "provenance.${pf}" must be a string`,
        );
        err.code = 'kb_invalid_field_type';
        throw err;
      }
    }
  }

  return id;
}

function normalizeIncomingCollections(payload) {
  const out = {};
  if (!payload || typeof payload !== 'object' || Array.isArray(payload)) {
    throw new Error('kb_invalid_payload: expected a JSON object with collection arrays');
  }
  const addTo = (col, list) => {
    if (!Array.isArray(list)) {
      throw new Error(`kb_invalid_payload: collection "${col}" must be an array`);
    }
    (out[col] ??= []).push(...list);
  };
  for (const [k, v] of Object.entries(payload)) {
    if (k === 'extraCollections') {
      if (!v || typeof v !== 'object' || Array.isArray(v)) {
        throw new Error('kb_invalid_payload: extraCollections must be an object');
      }
      for (const [ek, ev] of Object.entries(v)) {
        addTo(ek, ev);
      }
      continue;
    }
    if (Array.isArray(v)) {
      addTo(k, v);
    }
  }
  return out;
}

const BATCH_TYPE_TO_COLLECTION = Object.freeze({
  KbItem: 'items', item: 'items', items: 'items',
  KbClaim: 'claims', claim: 'claims', claims: 'claims',
  KbRule: 'rules', rule: 'rules', rules: 'rules',
  KbAttribute: 'attributes', attribute: 'attributes', attributes: 'attributes',
  KbTransition: 'transitions', transition: 'transitions', transitions: 'transitions',
  KbCheck: 'checks', check: 'checks', checks: 'checks',
});

function mergeBatchObject(merged, obj) {
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
    throw new Error('kb_invalid_batch: each batch entry must be a JSON object');
  }
  const explicitCol =
    obj.collection ?? obj._collection ?? BATCH_TYPE_TO_COLLECTION[obj.recordType ?? obj._type];
  if (explicitCol) {
    const rec = { ...obj };
    delete rec.collection;
    delete rec._collection;
    delete rec.recordType;
    delete rec._type;
    (merged[explicitCol] ??= []).push(rec);
  } else {
    const normalized = normalizeIncomingCollections(obj);
    for (const [col, list] of Object.entries(normalized)) {
      (merged[col] ??= []).push(...list);
    }
  }
}

function parseBatchArray(arr) {
  const merged = {};
  for (const obj of arr) {
    mergeBatchObject(merged, obj);
  }
  return merged;
}

function parseBatchJsonl(rawText) {
  const trimmedWhole = String(rawText ?? '').trim();
  if (!trimmedWhole) return {};
  // Support whole-file JSON object or JSON array as well as line-delimited JSONL.
  try {
    const whole = parseJsonStrictNumbers(trimmedWhole);
    if (Array.isArray(whole)) return parseBatchArray(whole);
    if (whole && typeof whole === 'object') {
      const merged = {};
      mergeBatchObject(merged, whole);
      return merged;
    }
  } catch (err) {
    if (err?.code === 'kb_yaml_unsupported') throw err;
    // Fall through to line-by-line JSONL parsing.
  }

  const merged = {};
  for (const line of String(rawText ?? '').split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const obj = parseJsonStrictNumbers(trimmed);
    mergeBatchObject(merged, obj);
  }
  return merged;
}

function parseApplyPayload(rawText, isBatch) {
  if (isBatch) return parseBatchJsonl(rawText);
  const parsed = parseJsonStrictNumbers(rawText);
  if (Array.isArray(parsed)) return parseBatchArray(parsed);
  return parsed;
}

function hashesMatch(currentHash, expectedHash) {
  if (!expectedHash) return true;
  const exp = String(expectedHash).trim();
  if (exp === currentHash) return true;
  if (currentHash.startsWith('sha256:') && exp === currentHash.slice(7)) return true;
  if (exp.startsWith('sha256:') && exp.slice(7) === currentHash) return true;
  return false;
}

async function applyModelBatchUnlocked(
  base,
  absFile,
  relFile,
  {
    payload,
    expectedHash = null,
    product = null,
    recomputeHashes = false,
    _existingBytes = undefined,
    _existingDoc = undefined,
    _vault = undefined,
  } = {},
) {
  // 1. Read existing file & check optimistic concurrency hash.
  let existingBytes = _existingBytes;
  if (existingBytes === undefined) {
    existingBytes = null;
    try {
      existingBytes = await readFile(absFile);
    } catch (err) {
      if (err.code !== 'ENOENT') throw err;
    }
  }
  const currentHash = existingBytes == null ? 'empty' : `sha256:${sha256Hex(existingBytes)}`;
  if (expectedHash && !hashesMatch(currentHash, expectedHash)) {
    const err = new Error(
      `kb_conflict_stale_revision: ${relFile} has revision "${currentHash}", expected "${expectedHash}"`,
    );
    err.code = 'kb_conflict_stale_revision';
    err.currentHash = currentHash;
    err.expectedHash = expectedHash;
    throw err;
  }

  const existingDoc =
    _existingDoc !== undefined
      ? _existingDoc
      : existingBytes == null
        ? {}
        : parseModelYaml(existingBytes.toString('utf8'));
  const incoming = normalizeIncomingCollections(payload);
  const vault = _vault ?? (await loadVaultGraph(base, { product }));

  // 2. Validate field types, IDs, uniqueness within batch, and no cross-collection ID collisions.
  const batchIds = new Map();
  for (const [col, records] of Object.entries(incoming)) {
    for (const rec of records) {
      if (!rec || typeof rec !== 'object' || Array.isArray(rec)) {
        throw new Error(`kb_invalid_record: every entry in "${col}" must be an object`);
      }
      const id = validateRecordFieldTypes(col, rec);
      if (batchIds.has(id)) {
        throw new Error(
          `kb_duplicate_id: duplicate id "${id}" in batch (already seen in "${batchIds.get(id)}")`,
        );
      }
      batchIds.set(id, col);

      // Check existing collections in target file for wrong collection.
      for (const [exCol, exList] of Object.entries(existingDoc)) {
        if (exCol === col || !Array.isArray(exList)) continue;
        if (exList.some((r) => r && r.id === id)) {
          throw new Error(
            `kb_collection_conflict: id "${id}" already exists in collection "${exCol}" of ${relFile}, cannot insert into "${col}"`,
          );
        }
      }

      // Check across all vault YAML model files for wrong collection or duplicate ID owned by another file.
      for (const existingVaultRec of vault.allRecords) {
        if (existingVaultRec._storage !== 'yaml') continue;
        const existingId = String(existingVaultRec.aoId ?? existingVaultRec.id ?? '').trim();
        if (existingId !== id) continue;
        if (existingVaultRec._collection !== col) {
          const err = new Error(
            `kb_collection_conflict: id "${id}" already exists in collection "${existingVaultRec._collection}" (${existingVaultRec.notePath}), cannot insert into "${col}"`,
          );
          err.code = 'kb_collection_conflict';
          throw err;
        }
        if (existingVaultRec.notePath && existingVaultRec.notePath !== relFile) {
          const err = new Error(
            `kb_duplicate_id: id "${id}" already exists in ${existingVaultRec.notePath}, cannot write duplicate into ${relFile}`,
          );
          err.code = 'kb_duplicate_id';
          throw err;
        }
      }
    }
  }

  // 3. Build proposed vault graph (existing vault + existing file + incoming batch records).
  const pathParts = relFile.split('/');
  const pathProduct = pathParts[0] === 'products' && pathParts.length >= 2 ? pathParts[1] : null;
  const effectiveRegisteredProducts = [
    ...new Set([...vault.registeredProducts, ...(pathProduct ? [pathProduct] : [])]),
  ].sort();

  const proposedYamlById = new Map();
  for (const rec of vault.allRecords) {
    if (rec._storage === 'yaml') {
      const id = String(rec.aoId ?? rec.id ?? '').trim();
      if (id && !proposedYamlById.has(id)) proposedYamlById.set(id, rec);
    }
  }
  for (const [exCol, exList] of Object.entries(existingDoc)) {
    if (!Array.isArray(exList)) continue;
    for (const raw of exList) {
      if (!raw || typeof raw !== 'object' || !raw.id) continue;
      const id = String(raw.id).trim();
      if (id && !proposedYamlById.has(id)) {
        proposedYamlById.set(id, hydrateYamlRecord(raw, exCol, relFile));
      }
    }
  }
  for (const [col, records] of Object.entries(incoming)) {
    for (const rec of records) {
      proposedYamlById.set(rec.id.trim(), hydrateYamlRecord(rec, col, relFile));
    }
  }

  const effectiveSelectedProduct =
    product !== null && product !== undefined && product !== ''
      ? product
      : vault.selectedProduct ?? null;

  // 4. Collect allowed predicates: CANONICAL_PREDICATES + modeling_convention rules (vault + incoming).
  const canonicalSet = new Set(CANONICAL_PREDICATES);
  const conventionRules = [
    ...vault.rules,
    ...(incoming.rules ?? []),
  ];
  const customPredicates = extractConventionPredicates(conventionRules);

  const warnings = [];

  // 5. Validate STRICT refs, predicates, kind profiles, cross-product refs, and compute missing quote hashes.
  for (const [col, records] of Object.entries(incoming)) {
    const colSchema = FIELD_SCHEMAS_BY_COLLECTION[col];
    for (let idx = 0; idx < records.length; idx++) {
      const rec = structuredClone(records[idx]);
      records[idx] = rec;

      // Validate all STRICT reference targets against the proposed vault graph using exact engine keys.
      const resolvedStrictTargets = new Map();
      if (colSchema?.strictRefs) {
        for (const [field, refSpec] of Object.entries(colSchema.strictRefs)) {
          const targets = rec[field];
          if (!Array.isArray(targets) || targets.length === 0) continue;
          for (const rawTarget of targets) {
            const target = rawTarget.trim();
            const resolved = resolveStrictReference(target, refSpec, proposedYamlById, vault, {
              recordId: rec.id,
              col,
              field,
            });
            resolvedStrictTargets.set(target, resolved);
          }
        }
      }

      // Compute source record's effective product scope from BOTH path AND authored `products` tags,
      // falling back to explicit --product or persisted selection.json for untagged account-level records.
      const sourceScope = resolveRecordProductScope(
        { ...rec, notePath: relFile },
        effectiveRegisteredProducts,
      );
      const sourceEffectiveProducts =
        sourceScope.kind === 'product'
          ? sourceScope.products
          : sourceScope.source === 'implicit-shared' &&
              effectiveSelectedProduct &&
              effectiveSelectedProduct !== '*'
            ? [effectiveSelectedProduct]
            : null;
      const citationProduct =
        sourceEffectiveProducts?.length === 1
          ? sourceEffectiveProducts[0]
          : pathProduct ?? effectiveSelectedProduct;

      if (col === 'claims') {
        const pred = typeof rec.predicate === 'string' ? rec.predicate.trim() : '';
        if (pred && !canonicalSet.has(pred) && !customPredicates.has(pred)) {
          throw new Error(
            `kb_invalid_predicate: predicate "${pred}" on claim "${rec.id}" is not in CANONICAL_PREDICATES or declared by a KbRule(ruleKind: "modeling_convention")`,
          );
        }

        const kind = String(rec.kind ?? '').trim().toLowerCase();
        if (kind === 'decision') {
          const hasDecidedOn = typeof rec.decidedOn === 'string' && rec.decidedOn.trim().length > 0;
          const hasDeciders = toStringList(rec.deciders).length > 0;
          if (!hasDecidedOn || !hasDeciders) {
            warnings.push({
              code: 'DECISION_PROFILE_INCOMPLETE',
              id: rec.id,
              message: `Decision claim "${rec.id}" should specify both decidedOn and deciders.`,
            });
          }
        }
        if (kind === 'specimen') {
          const hasObserved = typeof rec.observed === 'string' && rec.observed.trim().length > 0;
          const hasExpected = typeof rec.expected === 'string' && rec.expected.trim().length > 0;
          if (!hasObserved && !hasExpected) {
            throw new Error(
              `kb_invalid_specimen: specimen claim "${rec.id}" requires "observed" or "expected"`,
            );
          }
        }

        // Automatic quote_hash computation when provenance.source + provenance.locator are present.
        if (rec.provenance && typeof rec.provenance === 'object') {
          const provSource = typeof rec.provenance.source === 'string' ? rec.provenance.source.trim() : '';
          const provLocator = typeof rec.provenance.locator === 'string' ? rec.provenance.locator.trim() : '';
          const hasHash = typeof rec.provenance.quote_hash === 'string' && rec.provenance.quote_hash.trim().length > 0;
          if (provSource && provLocator && (!hasHash || recomputeHashes)) {
            try {
              const citation = await computePassageCitation(base, {
                source: provSource,
                locator: provLocator,
                product: citationProduct,
              });
              if (citation.ok) {
                rec.provenance.quote_hash = citation.quote_hash;
              } else {
                warnings.push({
                  code: 'QUOTE_HASH_UNRESOLVED',
                  id: rec.id,
                  message: `Could not resolve passage (${provSource} @ ${provLocator}): ${citation.reason ?? citation.status}`,
                });
              }
            } catch (err) {
              warnings.push({
                code: 'QUOTE_HASH_ERROR',
                id: rec.id,
                message: err instanceof Error ? err.message : String(err),
              });
            }
          }
        }
      }

      if (col === 'items') {
        const kind = String(rec.kind ?? '').trim().toLowerCase();
        if (kind === 'step' && toStringList(rec.parent).length === 0) {
          warnings.push({
            code: 'STEP_MISSING_PARENT',
            id: rec.id,
            message: `Step item "${rec.id}" is missing a parent workflow reference.`,
          });
        }
      }

      // Cross-product reference guard (both source and target scoped from path + authored `products` tags).
      if (sourceEffectiveProducts && sourceEffectiveProducts.length > 0) {
        const refIds = collectRecordRefIds(rec, col);
        for (const refId of refIds) {
          let targetRec =
            resolvedStrictTargets.get(refId) ??
            proposedYamlById.get(refId) ??
            vault.byPath.get(refId) ??
            null;
          if (!targetRec) {
            const stemMatches = vault.mdByStem.get(refId) ?? [];
            if (stemMatches.length === 1) {
              targetRec = stemMatches[0];
            } else if (stemMatches.length === 0) {
              const aoIdMatches = vault.mdByAoId.get(refId) ?? [];
              if (aoIdMatches.length === 1) {
                targetRec = aoIdMatches[0];
              }
            }
            if (!targetRec) {
              const stem = linkReference(refId);
              targetRec = stem ? vault.byStem.get(stem) ?? null : null;
            }
          }
          if (!targetRec) continue;
          const targetScope = resolveRecordProductScope(targetRec, effectiveRegisteredProducts);
          if (targetScope.kind === 'product') {
            const overlaps = sourceEffectiveProducts.some((p) => targetScope.products.includes(p));
            if (!overlaps) {
              const err = new Error(
                `kb_cross_product_ref: record "${rec.id}" in product(s) [${sourceEffectiveProducts.join(', ')}] cannot reference "${refId}" belonging exclusively to product(s): ${targetScope.products.join(', ')}`,
              );
              err.code = 'kb_cross_product_ref';
              throw err;
            }
          }
        }
      }
    }
  }

  // 6. Idempotent upsert by `id` into existingDoc.
  const nextDoc = structuredClone(existingDoc);
  let inserted = 0;
  let updated = 0;

  for (const [col, records] of Object.entries(incoming)) {
    if (!Array.isArray(nextDoc[col])) nextDoc[col] = [];
    const targetArr = nextDoc[col];
    for (const rec of records) {
      const existingIdx = targetArr.findIndex((r) => r && r.id === rec.id);
      if (existingIdx !== -1) {
        targetArr[existingIdx] = rec;
        updated++;
      } else {
        targetArr.push(rec);
        inserted++;
      }
    }
  }

  let totalRecords = 0;
  for (const val of Object.values(nextDoc)) {
    if (Array.isArray(val)) totalRecords += val.length;
  }

  // 7. Re-verify source ownership under the lock, then serialize & write atomically.
  assertWritableBySourceOwnership(base, relFile);
  const yamlOut = serializeModelYaml(nextDoc);
  const bytesOut = Buffer.from(yamlOut, 'utf8');
  const revisionHash = `sha256:${sha256Hex(bytesOut)}`;

  await mkdir(dirname(absFile), { recursive: true });
  const tmpFile = `${absFile}.tmp.${process.pid}.${Date.now()}.${Math.random().toString(16).slice(2)}`;
  try {
    await writeFile(tmpFile, bytesOut);
    await renameRetry(tmpFile, absFile);
  } catch (err) {
    await unlinkRetry(tmpFile).catch(() => {});
    throw err;
  }

  return {
    ok: true,
    file: relFile,
    revisionHash,
    inserted,
    updated,
    totalRecords,
    warnings,
  };
}

/**
 * Atomically validates and upserts records into a model YAML topic file.
 */
export async function applyModelBatch(
  root,
  {
    file,
    payload,
    expectedHash = null,
    product = null,
    recomputeHashes = false,
    lockTimeoutMs = 10_000,
  } = {},
) {
  if (!file || typeof file !== 'string') {
    throw new Error('kb_missing_file: --file model/<topic>.yaml is required');
  }
  const base = await realpath(root);
  const { abs: absFile, rel: relFile } = await assertContainedPath(base, file);
  assertValidModelPath(relFile);
  assertWritableBySourceOwnership(base, relFile);

  return await withFileLock(
    absFile,
    () =>
      applyModelBatchUnlocked(base, absFile, relFile, {
        payload,
        expectedHash,
        product,
        recomputeHashes,
      }),
    { timeoutMs: lockTimeoutMs },
  );
}

/**
 * Convenience wrapper creating/upserting a reified-edge KbClaim.
 */
export async function linkModelNodes(
  root,
  {
    file,
    id,
    from,
    predicate,
    to,
    kind = 'relation',
    headline = null,
    statement = null,
    source = null,
    locator = null,
    confidence = null,
    status = 'active',
    expectedHash = null,
    product = null,
  } = {},
) {
  if (!id) throw new Error('kb_link_usage: --id is required');
  if (!from) throw new Error('kb_link_usage: --from is required');
  if (!predicate) throw new Error('kb_link_usage: --predicate is required');
  if (!to) throw new Error('kb_link_usage: --to is required');

  const claim = {
    id,
    kind: kind || 'relation',
    predicate,
    subjects: toStringList(from),
    objects: toStringList(to),
    status,
  };
  if (headline) claim.headline = headline;
  if (statement) claim.statement = statement;
  if (confidence) claim.confidence = confidence;
  if (source || locator) {
    claim.provenance = {};
    if (source) claim.provenance.source = source;
    if (locator) claim.provenance.locator = locator;
  }

  return await applyModelBatch(root, {
    file,
    payload: { claims: [claim] },
    expectedHash,
    product,
  });
}

/**
 * Resolves a passage & computes/verifies its AO SHA-256 quote_hash.
 */
export async function citePassage(
  root,
  { source, locator, expectedHash = null, product = null } = {},
) {
  if (!source || !locator) {
    throw new Error('kb_cite_usage: --source and --locator are required');
  }
  let citation;
  try {
    citation = await computePassageCitation(root, { source, locator, product });
  } catch (err) {
    return {
      ok: false,
      source,
      locator,
      status: 'unresolved',
      reason: err instanceof Error ? err.message : String(err),
      expectedHash,
      quote_hash: null,
      excerpt: null,
    };
  }
  if (!citation.ok) {
    return {
      ok: false,
      source,
      locator,
      status: 'unresolved',
      reason: citation.reason ?? citation.status,
      expectedHash,
      quote_hash: null,
      excerpt: null,
    };
  }
  let status = 'computed';
  if (expectedHash) {
    status = citation.quote_hash === expectedHash ? 'verified' : 'mismatch';
  }
  return {
    ok: status !== 'mismatch',
    source: citation.source,
    locator: citation.locator,
    path: citation.path,
    startLine: citation.startLine,
    endLine: citation.endLine,
    excerpt: citation.excerpt,
    quote_hash: citation.quote_hash,
    expectedHash,
    status,
  };
}

/**
 * Non-destructively adds a `supersedes` KbClaim and marks `--old` as `status: "superseded"` in `--file`.
 */
export async function supersedeClaim(
  root,
  {
    file,
    oldId,
    newId,
    id = null,
    reason = null,
    expectedHash = null,
    product = null,
  } = {},
) {
  if (!file || typeof file !== 'string') throw new Error('kb_supersede_usage: --file is required');
  if (!oldId || !newId) throw new Error('kb_supersede_usage: --old and --new are required');
  if (String(oldId).trim() === String(newId).trim()) {
    const err = new Error('kb_supersede_same_id: --new must be a distinct claim id from --old');
    err.code = 'kb_supersede_same_id';
    throw err;
  }

  const base = await realpath(root);
  const { abs: absFile, rel: relFile } = await assertContainedPath(base, file);
  assertValidModelPath(relFile);
  assertWritableBySourceOwnership(base, relFile);

  return await withFileLock(absFile, async () => {
    let existingBytes = null;
    try {
      existingBytes = await readFile(absFile);
    } catch (err) {
      if (err.code !== 'ENOENT') throw err;
    }

    const currentHash = existingBytes == null ? 'empty' : `sha256:${sha256Hex(existingBytes)}`;
    if (expectedHash && !hashesMatch(currentHash, expectedHash)) {
      const err = new Error(
        `kb_conflict_stale_revision: ${relFile} has revision "${currentHash}", expected "${expectedHash}"`,
      );
      err.code = 'kb_conflict_stale_revision';
      err.currentHash = currentHash;
      err.expectedHash = expectedHash;
      throw err;
    }

    const existingDoc = existingBytes == null ? {} : parseModelYaml(existingBytes.toString('utf8'));
    const existingOld = Array.isArray(existingDoc.claims)
      ? existingDoc.claims.find((c) => c && c.id === oldId)
      : null;

    if (!existingOld) {
      const err = new Error(
        `kb_supersede_missing_old: claim "${oldId}" was not found in claims[] of ${relFile}`,
      );
      err.code = 'kb_supersede_missing_old';
      throw err;
    }

    const vault = await loadVaultGraph(base, { product });
    const newStem = linkReference(newId);
    const newInExisting = Object.values(existingDoc).some(
      (list) => Array.isArray(list) && list.some((r) => r && r.id === newId),
    );
    const newExists =
      newInExisting || vault.byId.has(newId) || Boolean(newStem && vault.byStem.has(newStem));
    if (!newExists) {
      const err = new Error(
        `kb_supersede_missing_new: replacement target "${newId}" was not found in the vault graph`,
      );
      err.code = 'kb_supersede_missing_new';
      throw err;
    }

    const claimId =
      id ||
      `cl-supersedes-${String(oldId).replace(/[^A-Za-z0-9_-]/g, '-')}-by-${String(newId).replace(/[^A-Za-z0-9_-]/g, '-')}`;

    const supersedesRec = {
      id: claimId,
      kind: 'relation',
      headline: `Supersedes ${oldId} with ${newId}`,
      predicate: 'supersedes',
      status: 'active',
      subjects: [newId],
      objects: [oldId],
    };
    if (reason) supersedesRec.statement = reason;

    const claimsToApply = [
      { ...existingOld, status: 'superseded' },
      supersedesRec,
    ];

    const result = await applyModelBatchUnlocked(base, absFile, relFile, {
      payload: { claims: claimsToApply },
      expectedHash,
      product,
      _existingBytes: existingBytes,
      _existingDoc: existingDoc,
      _vault: vault,
    });

    return {
      ...result,
      supersedesClaimId: claimId,
      oldId,
      newId,
      oldClaimMarkedSuperseded: true,
    };
  });
}

// ===========================================================================
// 4. Standalone Zero-Rhizome `query`, `traverse`, `audit`
// ===========================================================================

const TYPE_ALIASES = Object.freeze({
  item: 'KbItem', kbitem: 'KbItem', items: 'KbItem',
  claim: 'KbClaim', kbclaim: 'KbClaim', claims: 'KbClaim',
  rule: 'KbRule', kbrule: 'KbRule', rules: 'KbRule',
  attribute: 'KbAttribute', kbattribute: 'KbAttribute', attributes: 'KbAttribute',
  transition: 'KbTransition', kbtransition: 'KbTransition', transitions: 'KbTransition',
  check: 'KbCheck', kbcheck: 'KbCheck', checks: 'KbCheck',
  source: 'Source', sources: 'Source',
  assertion: 'Assertion', assertions: 'Assertion',
  concept: 'Concept', concepts: 'Concept',
  artifact: 'Artifact', artifacts: 'Artifact',
});

function recordTitle(rec) {
  return String(rec.name ?? rec.title ?? rec.headline ?? rec.statement ?? rec.aoId ?? rec.id ?? '');
}

function recordKind(rec) {
  return String(rec.kind ?? rec.ruleKind ?? rec.checkKind ?? rec.transitionKind ?? rec.artifactType ?? '');
}

function recordStatus(rec) {
  return String(rec.status ?? rec.evalStatus ?? rec.confirmationStatus ?? '');
}

function recordSearchableText(rec) {
  const parts = [];
  for (const [k, v] of Object.entries(rec)) {
    if (k.startsWith('_')) continue;
    if (typeof v === 'string') parts.push(v);
    else if (Array.isArray(v)) {
      for (const el of v) {
        if (typeof el === 'string') parts.push(el);
      }
    } else if (v && typeof v === 'object') {
      for (const sv of Object.values(v)) {
        if (typeof sv === 'string') parts.push(sv);
      }
    }
  }
  return parts.join(' ').toLowerCase();
}

/**
 * Standalone zero-Rhizome search & filter across YAML RECORDs and Markdown spine.
 */
export async function queryVaultGraph(
  root,
  {
    text = null,
    type = null,
    kind = null,
    predicate = null,
    status = null,
    product = null,
    limit = 50,
  } = {},
) {
  const vault = await loadVaultGraph(root, { product });
  const targetType = type ? (TYPE_ALIASES[String(type).trim().toLowerCase()] ?? type) : null;
  const normKind = kind ? String(kind).trim().toLowerCase() : null;
  const normPred = predicate ? String(predicate).trim().toLowerCase() : null;
  const normStatus = status ? String(status).trim().toLowerCase() : null;
  const words = text ? String(text).trim().toLowerCase().split(/\s+/).filter(Boolean) : [];

  const matched = [];
  for (const rec of vault.allRecords) {
    if (!inSelectedProductScope(rec, vault.selectedProduct, vault.registeredProducts)) continue;
    if (targetType && String(rec._type).toLowerCase() !== String(targetType).toLowerCase()) continue;
    if (normKind && recordKind(rec).toLowerCase() !== normKind) continue;
    if (normPred && String(rec.predicate ?? '').toLowerCase() !== normPred) continue;
    if (normStatus && recordStatus(rec).toLowerCase() !== normStatus) continue;

    let score = 0;
    if (words.length > 0) {
      const hay = recordSearchableText(rec);
      const titleLower = recordTitle(rec).toLowerCase();
      const idLower = String(rec.aoId ?? rec.id ?? '').toLowerCase();
      let allPresent = true;
      for (const w of words) {
        if (!hay.includes(w)) {
          allPresent = false;
          break;
        }
        // Rank by title/id hits + total occurrences
        if (idLower === w) score += 20;
        else if (idLower.includes(w)) score += 8;
        if (titleLower.includes(w)) score += 10;
        let pos = 0;
        let count = 0;
        while ((pos = hay.indexOf(w, pos)) !== -1 && count < 20) {
          count++;
          pos += w.length;
        }
        score += count;
      }
      if (!allPresent) continue;
    }

    matched.push({
      id: rec.aoId ?? rec.id,
      type: rec._type,
      storage: rec._storage,
      kind: recordKind(rec) || null,
      predicate: rec.predicate ?? null,
      status: recordStatus(rec) || null,
      title: recordTitle(rec),
      path: rec.notePath,
      score,
      record: rec,
    });
  }

  matched.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score;
    return String(a.id).localeCompare(String(b.id));
  });

  const cap = Number.isFinite(Number(limit)) && Number(limit) > 0 ? Number(limit) : 50;
  const sliced = matched.slice(0, cap).map(({ record: _raw, ...summary }) => summary);
  const unreadableFiles = (vault.unreadableFiles ?? []).filter((u) =>
    inSelectedProductScope({ notePath: u.path }, vault.selectedProduct, vault.registeredProducts),
  );
  return {
    ok: true,
    mode: 'standalone-fs',
    selectedProduct: vault.selectedProduct,
    incomplete: unreadableFiles.length > 0,
    unreadableFiles,
    total: matched.length,
    truncated: matched.length > sliced.length,
    results: sliced,
  };
}

/**
 * Builds the complete directed adjacency graph across YAML RECORDs and Markdown spine.
 */
function buildAdjacencyGraph(vault) {
  const scopedRecords = vault.allRecords.filter((rec) =>
    inSelectedProductScope(rec, vault.selectedProduct, vault.registeredProducts),
  );
  const scopedById = new Map();
  const scopedByStem = new Map();
  for (const rec of scopedRecords) {
    const id = String(rec.aoId ?? rec.id ?? '').trim();
    if (id && !scopedById.has(id)) scopedById.set(id, rec);
    if (rec.stem && !scopedByStem.has(rec.stem)) scopedByStem.set(rec.stem, rec);
  }

  const resolveCanonicalId = (rawRef) => {
    const trimmed = String(rawRef ?? '').trim();
    if (!trimmed) return null;
    if (scopedById.has(trimmed)) return trimmed;
    const stem = linkReference(trimmed);
    if (stem && scopedByStem.has(stem)) {
      const hit = scopedByStem.get(stem);
      return String(hit.aoId ?? hit.id);
    }
    return trimmed;
  };

  const outEdges = new Map();
  const inEdges = new Map();
  const seenEdgeKeys = new Set();

  const addEdge = (from, to, relation, extra = {}) => {
    if (!from || !to || from === to) return;
    const via = extra.viaClaimId ?? '';
    const key = `${from}|${to}|${relation}|${via}`;
    if (seenEdgeKeys.has(key)) return;
    seenEdgeKeys.add(key);
    const edge = { from, to, relation, ...extra };
    if (!outEdges.has(from)) outEdges.set(from, []);
    if (!inEdges.has(to)) inEdges.set(to, []);
    outEdges.get(from).push(edge);
    inEdges.get(to).push(edge);
  };

  for (const rec of scopedRecords) {
    const fromId = String(rec.aoId ?? rec.id ?? '').trim();
    if (!fromId) continue;

    if (rec._storage === 'yaml') {
      for (const field of referenceFieldsForCollection(rec._collection)) {
        if (rec[field] === undefined) continue;
        for (const rawTarget of toStringList(rec[field])) {
          const toId = resolveCanonicalId(rawTarget);
          addEdge(fromId, toId, field);
        }
      }
      if (rec.provenanceSource) {
        const toId = resolveCanonicalId(rec.provenanceSource);
        addEdge(fromId, toId, 'provenance_source');
      }
      // Also emit direct semantic reified edge for KbClaim(predicate) connecting subjects -> objects!
      if (rec._collection === 'claims' && rec.predicate) {
        const subs = toStringList(rec.subjects).map(resolveCanonicalId).filter(Boolean);
        const objs = toStringList(rec.objects).map(resolveCanonicalId).filter(Boolean);
        for (const s of subs) {
          for (const o of objs) {
            addEdge(s, o, rec.predicate, { viaClaimId: fromId });
          }
        }
      }
    } else {
      // Markdown spine edges
      if (rec.provenanceSource) {
        addEdge(fromId, resolveCanonicalId(rec.provenanceSource), 'provenance_source');
      }
      for (const s of rec._mdSources ?? []) {
        addEdge(fromId, resolveCanonicalId(s), 'cites_source');
      }
      for (const conn of rec._mdConnections ?? []) {
        addEdge(fromId, resolveCanonicalId(conn.target), conn.relation);
      }
      if (rec.connections && typeof rec.connections === 'object' && !Array.isArray(rec.connections)) {
        for (const [relName, targets] of Object.entries(rec.connections)) {
          for (const t of toStringList(targets)) {
            addEdge(fromId, resolveCanonicalId(t), relName);
          }
        }
      }
      for (const t of toStringList(rec.supported_by ?? rec.supportingAssertions)) {
        addEdge(fromId, resolveCanonicalId(t), 'supported_by');
      }
      for (const t of toStringList(rec.extractedAssertionIds)) {
        addEdge(fromId, resolveCanonicalId(t), 'extracted_assertion');
      }
      for (const t of rec._mdLinks ?? []) {
        addEdge(fromId, resolveCanonicalId(t), 'wiki_link');
      }
    }
  }

  return { scopedById, scopedByStem, outEdges, inEdges, resolveCanonicalId };
}

/**
 * Standalone deterministic BFS graph traversal up to `hops` over YAML RECORDs + Markdown spine.
 */
export async function traverseVaultGraph(
  root,
  {
    id,
    hops = undefined,
    depth = undefined,
    direction = 'both',
    predicate = null,
    product = null,
  } = {},
) {
  if (!id || typeof id !== 'string') {
    throw new Error('kb_traverse_usage: --id <nodeId> is required');
  }
  const dir = String(direction || 'both').toLowerCase();
  if (!['both', 'out', 'in'].includes(dir)) {
    throw new Error(`kb_traverse_usage: --direction must be "both", "out", or "in" (got "${direction}")`);
  }
  const rawHops = hops !== undefined ? hops : depth !== undefined ? depth : 2;
  const maxHops = Number.isFinite(Number(rawHops)) && Number(rawHops) >= 0 ? Math.min(Number(rawHops), 12) : 2;
  const predFilter = predicate ? String(predicate).trim().toLowerCase() : null;

  const vault = await loadVaultGraph(root, { product });
  const graph = buildAdjacencyGraph(vault);
  const startId = graph.resolveCanonicalId(id) ?? id.trim();
  const found = graph.scopedById.has(startId);

  const visitedDepth = new Map([[startId, 0]]);
  const queue = [{ nodeId: startId, depth: 0 }];
  const collectedEdges = [];
  const collectedEdgeKeys = new Set();

  while (queue.length > 0) {
    const { nodeId, depth } = queue.shift();
    if (depth >= maxHops) continue;

    const candidates = [];
    if (dir === 'out' || dir === 'both') {
      for (const e of graph.outEdges.get(nodeId) ?? []) {
        candidates.push({ edge: e, nextId: e.to });
      }
    }
    if (dir === 'in' || dir === 'both') {
      for (const e of graph.inEdges.get(nodeId) ?? []) {
        candidates.push({ edge: e, nextId: e.from });
      }
    }

    // Deterministic edge ordering
    candidates.sort((a, b) => {
      const k1 = `${a.edge.from}|${a.edge.relation}|${a.edge.to}|${a.edge.viaClaimId ?? ''}`;
      const k2 = `${b.edge.from}|${b.edge.relation}|${b.edge.to}|${b.edge.viaClaimId ?? ''}`;
      return k1.localeCompare(k2);
    });

    for (const { edge, nextId } of candidates) {
      if (predFilter && String(edge.relation).toLowerCase() !== predFilter) continue;
      const edgeKey = `${edge.from}|${edge.to}|${edge.relation}|${edge.viaClaimId ?? ''}`;
      if (!collectedEdgeKeys.has(edgeKey)) {
        collectedEdgeKeys.add(edgeKey);
        collectedEdges.push(edge);
      }
      if (!visitedDepth.has(nextId)) {
        visitedDepth.set(nextId, depth + 1);
        queue.push({ nodeId: nextId, depth: depth + 1 });
      }
    }
  }

  const nodes = [...visitedDepth.entries()]
    .sort((a, b) => a[1] - b[1] || a[0].localeCompare(b[0]))
    .map(([nodeId, depth]) => {
      const rec = graph.scopedById.get(nodeId);
      if (!rec) {
        return { id: nodeId, depth, resolved: false, type: null, title: nodeId, path: null };
      }
      return {
        id: nodeId,
        depth,
        resolved: true,
        type: rec._type,
        storage: rec._storage,
        kind: recordKind(rec) || null,
        predicate: rec.predicate ?? null,
        status: recordStatus(rec) || null,
        title: recordTitle(rec),
        path: rec.notePath,
      };
    });

  const unreadableFiles = (vault.unreadableFiles ?? []).filter((u) =>
    inSelectedProductScope({ notePath: u.path }, vault.selectedProduct, vault.registeredProducts),
  );
  return {
    ok: true,
    root: startId,
    found,
    hops: maxHops,
    direction: dir,
    predicate: predFilter,
    selectedProduct: vault.selectedProduct,
    incomplete: unreadableFiles.length > 0,
    unreadableFiles,
    nodes,
    edges: collectedEdges,
    mode: 'standalone-fs',
  };
}

/**
 * Standalone full-vault audit executing all modeling-core builders + optional quote verification & JudgePacket.
 */
export async function auditVaultGraph(
  root,
  {
    product = null,
    verifyQuotes = false,
    modelOnly = false,
    packet = false,
    packetOnly = false,
    emitJudgePacket = null,
    verbose = false,
    focus = null,
    audience = null,
  } = {},
) {
  const vault = await loadVaultGraph(root, { product });

  let quoteVerification = null;
  if (verifyQuotes) {
    quoteVerification = await verifyVaultQuotes(vault.base, {
      product: vault.selectedProduct,
      modelOnly: Boolean(modelOnly),
    });
    const statusByKey = new Map();
    for (const r of quoteVerification.results) {
      statusByKey.set(`${r.file}|${r.id}`, r);
    }
    const applyQuoteHit = (record, hit) => {
      if (!hit) return;
      if (hit.resolutionStatus === 'unsupported') {
        record.quoteVerificationStatus = 'unsupported';
        record.quoteUnsupportedScheme = hit.locatorScheme ?? hit.reason ?? 'unsupported';
        return;
      }
      record.quoteVerified = hit.status === 'verified';
      record.quoteVerificationStatus = hit.status;
    };
    for (const claim of vault.claims) {
      applyQuoteHit(claim, statusByKey.get(`${claim.notePath}|${claim.aoId}`));
    }
    for (const assertion of vault.assertions) {
      applyQuoteHit(assertion, statusByKey.get(`${assertion.notePath}|${assertion.aoId}`));
    }
  }

  // Detect broken references across scoped YAML RECORDs.
  const brokenReferences = [];
  for (const rec of [
    ...vault.items,
    ...vault.claims,
    ...vault.rules,
    ...vault.attributes,
    ...vault.transitions,
    ...vault.checks,
    ...vault.extraRecords,
  ]) {
    if (!inSelectedProductScope(rec, vault.selectedProduct, vault.registeredProducts)) continue;
    for (const field of referenceFieldsForCollection(rec._collection)) {
      if (rec[field] === undefined) continue;
      for (const target of toStringList(rec[field])) {
        const stem = linkReference(target);
        if (!vault.byId.has(target) && !(stem && vault.byStem.has(stem))) {
          brokenReferences.push({
            sourceId: rec.aoId,
            sourceFile: rec.notePath,
            field,
            targetId: target,
          });
        }
      }
    }
  }
  brokenReferences.sort((a, b) =>
    `${a.sourceId}|${a.field}|${a.targetId}`.localeCompare(`${b.sourceId}|${b.field}|${b.targetId}`),
  );

  const unreadableFiles = (vault.unreadableFiles ?? []).filter((u) =>
    inSelectedProductScope({ notePath: u.path }, vault.selectedProduct, vault.registeredProducts),
  );
  const incomplete = unreadableFiles.length > 0;

  const snapshot = {
    selectedProduct: vault.selectedProduct,
    registeredProducts: vault.registeredProducts,
    items: vault.items,
    claims: vault.claims,
    rules: vault.rules,
    attributes: vault.attributes,
    transitions: vault.transitions,
    checks: vault.checks,
    concepts: vault.concepts,
    assertions: vault.assertions,
    conflicts: vault.conflicts ?? [],
    sources: vault.sources,
    artifacts: vault.artifacts,
    truncated: incomplete,
    truncatedRoots: unreadableFiles.map((u) => u.path),
  };

  const normalizedAudience = normalizeAudience(audience);
  const clientFilter =
    normalizedAudience === 'client'
      ? filterSnapshotForClient(snapshot, {
          selectedProduct: vault.selectedProduct,
          registeredProducts: vault.registeredProducts,
        })
      : null;
  const auditSnapshot = clientFilter ? clientFilter.snapshot : snapshot;
  const restrictedIds = clientFilter ? clientFilter.restrictedIds : new Set();

  const visibleBrokenReferences =
    normalizedAudience === 'client'
      ? brokenReferences.filter(
          (b) => !restrictedIds.has(b.sourceId) && !restrictedIds.has(b.targetId),
        )
      : brokenReferences;

  const visibleQuoteVerification =
    quoteVerification && normalizedAudience === 'client'
      ? (() => {
          const filteredResults = quoteVerification.results.filter(
            (r) => !restrictedIds.has(r.id) && !restrictedIds.has(r.source),
          );
          return {
            checked: filteredResults.length,
            verified: filteredResults.filter((r) => r.status === 'verified').length,
            mismatched: filteredResults.filter((r) => r.status === 'mismatch').length,
            unresolved: filteredResults.filter((r) => r.status === 'unresolved').length,
            unverified: filteredResults.filter((r) => r.status === 'unverified').length,
            results: filteredResults,
          };
        })()
      : quoteVerification;

  const scopeFilter = (arr) =>
    vault.selectedProduct && vault.selectedProduct !== '*'
      ? arr.filter((r) => inSelectedProductScope(r, vault.selectedProduct, vault.registeredProducts))
      : arr;

  const scopedItems = scopeFilter(auditSnapshot.items);
  const scopedClaims = scopeFilter(auditSnapshot.claims);
  const scopedRules = scopeFilter(auditSnapshot.rules);
  const scopedAttributes = scopeFilter(auditSnapshot.attributes);
  const scopedTransitions = scopeFilter(auditSnapshot.transitions);
  const scopedChecks = scopeFilter(auditSnapshot.checks);
  const scopedConcepts = scopeFilter(auditSnapshot.concepts);

  const report = buildThinIceReport(auditSnapshot, {
    selectedProduct: vault.selectedProduct,
    registeredProducts: vault.registeredProducts,
  });

  if (incomplete) {
    const unreadableFindings = unreadableFiles.map((u) => ({
      code: 'UNREADABLE_MODEL_FILE',
      severity: 'high',
      rule: 'read.completeness.unreadable_file',
      subjectRef: u.path,
      message: `Failed to read/parse ${u.storage} file ${u.path}: ${u.error}`,
      ids: [u.path],
      subjectIds: [u.path],
      evidenceRefs: [u.path],
      details: { path: u.path, storage: u.storage, code: u.code, error: u.error },
    }));
    report.findings = [...unreadableFindings, ...(report.findings ?? [])];
    const rebuiltCounts = {
      total: report.findings.length,
      critical: 0,
      high: 0,
      medium: 0,
      low: 0,
      byCode: {},
    };
    for (const f of report.findings) {
      rebuiltCounts[f.severity] = (rebuiltCounts[f.severity] ?? 0) + 1;
      rebuiltCounts.byCode[f.code] = (rebuiltCounts.byCode[f.code] ?? 0) + 1;
    }
    report.counts = rebuiltCounts;
    report.status =
      rebuiltCounts.critical > 0 || rebuiltCounts.high > 0
        ? 'thin_ice'
        : rebuiltCounts.total > 0
          ? 'caution'
          : 'sound';
    report.incomplete = true;
    report.unreadableFiles = unreadableFiles;
  } else {
    report.incomplete = false;
    report.unreadableFiles = [];
  }

  const {
    workflows,
    behaviors,
    systemMap,
    invariantCoverage,
    hypothesisArena,
    logicalDataModel,
  } = report.layers;

  const layerSummary = {
    workflows: {
      workflowCount: workflows.workflows.length,
      unassignedStepCount: workflows.unassignedSteps.length,
      flagCount: workflows.flags.length,
    },
    behaviors: {
      behaviorCount: behaviors.behaviors.length,
      nodeCount: behaviors.nodes.length,
      edgeCount: behaviors.edges.length,
      proofCount: behaviors.proofs.length,
      flagCount: behaviors.flags.length,
    },
    systemMap: {
      componentCount: systemMap.components.length,
      contractCount: systemMap.contracts.length,
      surfaceKinds: Object.keys(systemMap.surfaceGroups),
      flagCount: systemMap.flags.length,
    },
    invariantCoverage: {
      ...invariantCoverage.summary,
      activeSurfaces: invariantCoverage.activeSurfaces,
      flagCount: invariantCoverage.flags.length,
    },
    hypothesisArena: {
      groupCount: hypothesisArena.groups.length,
      openTensionCount: hypothesisArena.groups.reduce((sum, g) => sum + g.openTensions.length, 0),
      decisionCount: hypothesisArena.groups.reduce((sum, g) => sum + g.decisions.length, 0),
      flagCount: hypothesisArena.flags.length,
    },
    logicalDataModel: {
      entityCount: logicalDataModel.entities.length,
      foreignKeyCount: logicalDataModel.foreignKeys.length,
      ambientLinkCount: logicalDataModel.ambientLinks.length,
      multiSystemMappingCount: logicalDataModel.multiSystemMappings.length,
      flagCount: logicalDataModel.flags.length,
    },
  };

  const needPacket = Boolean(packet || packetOnly || emitJudgePacket);
  let judgePacket = null;
  if (needPacket) {
    judgePacket = buildJudgePacket(auditSnapshot, {
      selectedProduct: vault.selectedProduct,
      registeredProducts: vault.registeredProducts,
      thinIceReport: report,
      clientFilter,
      quoteResults: visibleQuoteVerification?.results ?? null,
      focus,
      audience: normalizedAudience,
    });
    judgePacket.incomplete = incomplete;
    judgePacket.unreadableFiles = unreadableFiles;
  }

  let judgePacketPath = null;
  if (emitJudgePacket) {
    const targetPath = resolve(vault.base, String(emitJudgePacket));
    let physicalTarget;
    if (existsSync(targetPath)) {
      physicalTarget = realpathSync(targetPath);
    } else {
      let parent = dirname(targetPath);
      while (!existsSync(parent)) {
        const nextParent = dirname(parent);
        if (nextParent === parent) break;
        parent = nextParent;
      }
      physicalTarget = join(realpathSync(parent), relative(parent, targetPath));
    }
    const relTarget = relative(vault.base, targetPath);
    const relPhysical = relative(vault.base, physicalTarget);
    if (relTarget && !relTarget.startsWith('..') && !isAbsolute(relTarget)) {
      assertWritableBySourceOwnership(vault.base, relTarget.split(sep).join('/'));
    }
    if (relPhysical && !relPhysical.startsWith('..') && !isAbsolute(relPhysical)) {
      assertWritableBySourceOwnership(vault.base, relPhysical.split(sep).join('/'));
    }
    await mkdir(dirname(targetPath), { recursive: true });
    const tmpFile = `${targetPath}.tmp.${process.pid}.${Date.now()}.${Math.random().toString(16).slice(2)}`;
    const bytesOut = Buffer.from(`${JSON.stringify(judgePacket, null, 2)}\n`, 'utf8');
    try {
      await writeFile(tmpFile, bytesOut);
      await renameRetry(tmpFile, targetPath);
    } catch (err) {
      await unlinkRetry(tmpFile).catch(() => {});
      throw err;
    }
    judgePacketPath = targetPath;
  }

  if (packetOnly) {
    return judgePacket;
  }

  const FINDINGS_CAP = 50;
  const QUOTE_ISSUES_CAP = 30;
  const allQuoteIssues = visibleQuoteVerification
    ? visibleQuoteVerification.results
        .filter((r) => r.status !== 'verified')
        .map(({ excerpt: _excerpt, ...rest }) => rest)
    : [];

  const quoteVerificationSummary = visibleQuoteVerification
    ? {
        checked: visibleQuoteVerification.checked,
        verified: visibleQuoteVerification.verified,
        mismatched: visibleQuoteVerification.mismatched,
        unresolved: visibleQuoteVerification.unresolved,
        unverified: visibleQuoteVerification.unverified,
        totalIssues: allQuoteIssues.length,
      }
    : null;

  const compactQuoteVerification = visibleQuoteVerification
    ? {
        checked: visibleQuoteVerification.checked,
        verified: visibleQuoteVerification.verified,
        mismatched: visibleQuoteVerification.mismatched,
        unresolved: visibleQuoteVerification.unresolved,
        unverified: visibleQuoteVerification.unverified,
        summary: quoteVerificationSummary,
        totalIssues: allQuoteIssues.length,
        issuesTruncated: allQuoteIssues.length > QUOTE_ISSUES_CAP,
        issues: allQuoteIssues.slice(0, QUOTE_ISSUES_CAP),
      }
    : null;

  const verboseQuoteVerification = visibleQuoteVerification
    ? {
        ...visibleQuoteVerification,
        summary: quoteVerificationSummary,
        totalIssues: allQuoteIssues.length,
        issuesTruncated: false,
        issues: allQuoteIssues,
      }
    : null;

  const allFindings = report.findings ?? [];
  const compactReport = {
    status: report.status,
    incomplete: report.incomplete,
    unreadableFiles: report.unreadableFiles,
    truncated: report.truncated,
    truncatedRoots: report.truncatedRoots,
    selectedProduct: report.selectedProduct,
    selectedProducts: report.selectedProducts ?? null,
    counts: report.counts,
    totalFindings: allFindings.length,
    countsByCode: report.counts?.byCode ?? {},
    findingsTruncated: allFindings.length > FINDINGS_CAP,
    findings: allFindings.slice(0, FINDINGS_CAP),
  };

  const verboseReport = {
    ...report,
    totalFindings: allFindings.length,
    countsByCode: report.counts?.byCode ?? {},
    findingsTruncated: false,
  };

  const out = {
    ok: !incomplete,
    mode: 'standalone-fs',
    selectedProduct: vault.selectedProduct,
    incomplete,
    unreadableFiles,
    counts: {
      items: scopedItems.length,
      claims: scopedClaims.length,
      rules: scopedRules.length,
      attributes: scopedAttributes.length,
      transitions: scopedTransitions.length,
      checks: scopedChecks.length,
      concepts: scopedConcepts.length,
      assertions: scopeFilter(auditSnapshot.assertions).length,
      sources: scopeFilter(auditSnapshot.sources).length,
      artifacts: scopeFilter(auditSnapshot.artifacts).length,
      brokenReferences: visibleBrokenReferences.length,
      unreadableFiles: unreadableFiles.length,
    },
    brokenReferences: visibleBrokenReferences,
    quoteVerification: verbose ? verboseQuoteVerification : compactQuoteVerification,
    report: verbose ? verboseReport : compactReport,
    layerSummary,
  };

  if (verbose) {
    out.layers = report.layers;
  }
  if (judgePacketPath) {
    out.judgePacketPath = judgePacketPath;
  }
  if (packet) {
    out.judgePacket = judgePacket;
  }

  return out;
}

// ===========================================================================
// 5. CLI & Rhizome Module Action Entrypoint
// ===========================================================================

function readRawStdin() {
  try {
    if (process.stdin.isTTY) return '';
    return readFileSync(0, 'utf8');
  } catch (error) {
    if (error.code === 'EAGAIN' || error.code === 'EOF') return '';
    throw error;
  }
}

async function main() {
  const { values: flags, positionals } = parseArgs({
    allowPositionals: true,
    options: {
      root: { type: 'string' },
      command: { type: 'string' },
      file: { type: 'string' },
      input: { type: 'string' },
      'expected-hash': { type: 'string' },
      product: { type: 'string' },
      batch: { type: 'boolean' },
      'recompute-hashes': { type: 'boolean' },
      id: { type: 'string' },
      from: { type: 'string' },
      predicate: { type: 'string' },
      to: { type: 'string' },
      kind: { type: 'string' },
      headline: { type: 'string' },
      statement: { type: 'string' },
      source: { type: 'string' },
      locator: { type: 'string' },
      confidence: { type: 'string' },
      status: { type: 'string' },
      old: { type: 'string' },
      new: { type: 'string' },
      reason: { type: 'string' },
      text: { type: 'string' },
      type: { type: 'string' },
      limit: { type: 'string' },
      hops: { type: 'string' },
      depth: { type: 'string' },
      direction: { type: 'string' },
      'verify-quotes': { type: 'boolean' },
      'model-only': { type: 'boolean' },
      packet: { type: 'boolean' },
      'packet-only': { type: 'boolean' },
      'emit-judge-packet': { type: 'string' },
      verbose: { type: 'boolean' },
      focus: { type: 'string' },
      audience: { type: 'string' },
    },
  });

  const cliCommand = positionals[0] || flags.command || null;
  // Only read stdin when running as a Rhizome module action (!cliCommand) or `apply` without `--input`.
  // Reading fd 0 unconditionally blocks indefinitely on Windows when spawned with an open pipe (e.g. execFile).
  const needsStdin = !cliCommand || (cliCommand === 'apply' && !flags.input);
  const rawStdin = needsStdin ? readRawStdin() : '';

  // If invoked as a Rhizome module action (no CLI subcommand, JSON object on stdin):
  let actionInput = {};
  if (!cliCommand && rawStdin.trim()) {
    const parsed = parseJsonStrictNumbers(rawStdin.trim());
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('kb_action_input: expected a JSON object on stdin');
    }
    actionInput = parsed;
  }

  const opts = { ...actionInput, ...flags };
  const command = cliCommand || actionInput.command;
  const root = opts.root || process.cwd();

  if (!command) {
    throw new Error(
      'usage: kb-graph.mjs <apply|link|cite|supersede|query|traverse|audit> [options]',
    );
  }

  let result;
  switch (command) {
    case 'apply': {
      let payload;
      if (opts.input) {
        const trimmedInput = String(opts.input).trim();
        const raw =
          trimmedInput.startsWith('{') || trimmedInput.startsWith('[')
            ? trimmedInput
            : await readFile(resolve(root, opts.input), 'utf8');
        payload = parseApplyPayload(raw, Boolean(opts.batch));
      } else if (cliCommand && rawStdin.trim()) {
        payload = parseApplyPayload(rawStdin, Boolean(opts.batch));
      } else if (actionInput.payload) {
        payload = actionInput.payload;
      } else if (Object.keys(actionInput).some((k) => Array.isArray(actionInput[k]))) {
        payload = actionInput;
      } else {
        throw new Error('kb_apply_usage: provide --input <json-file-or-inline-json> or JSON on stdin');
      }
      result = await applyModelBatch(root, {
        file: opts.file,
        payload,
        expectedHash: opts['expected-hash'] ?? opts.expectedHash ?? null,
        product: opts.product ?? null,
        recomputeHashes: Boolean(opts['recompute-hashes'] ?? opts.recomputeHashes),
      });
      break;
    }

    case 'link': {
      result = await linkModelNodes(root, {
        file: opts.file,
        id: opts.id,
        from: opts.from,
        predicate: opts.predicate,
        to: opts.to,
        kind: opts.kind ?? 'relation',
        headline: opts.headline ?? null,
        statement: opts.statement ?? null,
        source: opts.source ?? null,
        locator: opts.locator ?? null,
        confidence: opts.confidence ?? null,
        status: opts.status ?? 'active',
        expectedHash: opts['expected-hash'] ?? opts.expectedHash ?? null,
        product: opts.product ?? null,
      });
      break;
    }

    case 'cite': {
      result = await citePassage(root, {
        source: opts.source,
        locator: opts.locator,
        expectedHash: opts['expected-hash'] ?? opts.expectedHash ?? null,
        product: opts.product ?? null,
      });
      if (!result.ok) process.exitCode = 1;
      break;
    }

    case 'supersede': {
      result = await supersedeClaim(root, {
        file: opts.file,
        oldId: opts.old ?? opts.oldId,
        newId: opts.new ?? opts.newId,
        id: opts.id ?? null,
        reason: opts.reason ?? null,
        expectedHash: opts['expected-hash'] ?? opts.expectedHash ?? null,
        product: opts.product ?? null,
      });
      break;
    }

    case 'query': {
      result = await queryVaultGraph(root, {
        text: opts.text ?? null,
        type: opts.type ?? null,
        kind: opts.kind ?? null,
        predicate: opts.predicate ?? null,
        status: opts.status ?? null,
        product: opts.product ?? null,
        limit: opts.limit !== undefined ? Number(opts.limit) : 50,
      });
      break;
    }

    case 'traverse': {
      const rawHops = opts.hops ?? opts.depth;
      result = await traverseVaultGraph(root, {
        id: opts.id,
        hops: rawHops !== undefined ? Number(rawHops) : 2,
        direction: opts.direction ?? 'both',
        predicate: opts.predicate ?? null,
        product: opts.product ?? null,
      });
      break;
    }

    case 'audit': {
      result = await auditVaultGraph(root, {
        product: opts.product ?? null,
        verifyQuotes: Boolean(opts['verify-quotes'] ?? opts.verifyQuotes),
        modelOnly: Boolean(opts['model-only'] ?? opts.modelOnly),
        packet: Boolean(opts.packet),
        packetOnly: Boolean(opts['packet-only'] ?? opts.packetOnly),
        emitJudgePacket: opts['emit-judge-packet'] ?? opts.emitJudgePacket ?? null,
        verbose: Boolean(opts.verbose),
        focus: opts.focus ?? null,
        audience: opts.audience ?? null,
      });
      if (result.ok === false || result.incomplete === true) process.exitCode = 1;
      break;
    }

    default:
      throw new Error(`kb_unknown_command: unknown subcommand "${command}"`);
  }

  process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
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

if (isDirectMain()) {
  main().catch((error) => {
    const message = error instanceof Error ? error.message : String(error);
    const code = error?.code || message.split(':')[0] || 'kb_error';
    process.stdout.write(`${JSON.stringify({ ok: false, code, error: message })}\n`);
    console.error(message);
    process.exitCode = 1;
  });
}
