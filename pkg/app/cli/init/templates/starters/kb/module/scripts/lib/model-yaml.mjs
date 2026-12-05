/**
 * Self-contained YAML 1.2 + JSON-format model YAML parser for KB scripts.
 *
 * Plain Node 22.0+ with zero third-party packages. Shared by `kb-graph.mjs`,
 * `verify-quotes.mjs`, and `check.mjs` so every tool parses block YAML,
 * flow YAML, and compact JSON-format YAML (`{"claims":[...]}`) identically
 * and fails closed on unsupported YAML constructs or malformed syntax.
 */

export function stripInlineComment(raw) {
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

export function kbYamlUnsupported(message) {
  const err = new Error(`kb_yaml_unsupported: ${message}`);
  err.code = 'kb_yaml_unsupported';
  return err;
}

export function splitFlowItems(inner) {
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

export function findUnquotedColon(str) {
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

export function parseJsonStrictNumbers(rawText) {
  const parsed = JSON.parse(rawText);
  assertSafeJsonNumbers(rawText);
  return parsed;
}

function parseYamlValue(raw, opts = {}) {
  const s = stripInlineComment(raw).trim();
  if (s === '' || s === '~' || s === 'null' || s === 'Null' || s === 'NULL') return null;
  if (s === 'true' || s === 'True' || s === 'TRUE') return true;
  if (s === 'false' || s === 'False' || s === 'FALSE') return false;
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
  if (/^[+-]?\.(?:inf|Inf|INF)$/.test(s) || /^\.(?:nan|NaN|NAN)$/.test(s)) {
    if (opts.preserveUnsafeIntegersAsText) return s;
    throw kbYamlUnsupported(`non-finite YAML float scalar (${s}); quote as a string if literal text is intended`);
  }
  if (/^[+-]?0x[0-9a-fA-F]+$/i.test(s)) {
    const sign = s.startsWith('-') ? -1 : 1;
    const digits = s.replace(/^[+-]?0x/i, '');
    const big = BigInt(`0x${digits}`) * BigInt(sign);
    if (big > BigInt(Number.MAX_SAFE_INTEGER) || big < BigInt(Number.MIN_SAFE_INTEGER)) {
      if (opts.preserveUnsafeIntegersAsText) return s;
      throw kbYamlUnsupported(
        `integer outside JavaScript safe range (${s}); quote as a string to preserve exact digits`,
      );
    }
    return Number(big);
  }
  if (/^[+-]?0o[0-7]+$/i.test(s) || /^[+-]?0[0-7]+$/.test(s)) {
    const sign = s.startsWith('-') ? -1 : 1;
    const digits = s.replace(/^[+-]?0o?/i, '');
    const big = BigInt(`0o${digits}`) * BigInt(sign);
    if (big > BigInt(Number.MAX_SAFE_INTEGER) || big < BigInt(Number.MIN_SAFE_INTEGER)) {
      if (opts.preserveUnsafeIntegersAsText) return s;
      throw kbYamlUnsupported(
        `integer outside JavaScript safe range (${s}); quote as a string to preserve exact digits`,
      );
    }
    return Number(big);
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
  if (/^[+-]?(?:(?:\d+\.\d*|\.\d+)(?:[eE][+-]?\d+)?|\d+[eE][+-]?\d+)$/.test(s)) {
    const num = Number(s);
    if (!Number.isFinite(num)) {
      if (opts.preserveUnsafeIntegersAsText) return s;
      throw kbYamlUnsupported(`non-finite number (${s})`);
    }
    return num;
  }
  return s;
}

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

    if (/(?:^|[\s,{[\-])<<\s*:(?=\s|$|[\]},])/.test(masked)) {
      throw kbYamlUnsupported(`YAML merge key "<<" is not supported (line ${lineIdx + 1})`);
    }

    const secondaryTag = /!![A-Za-z0-9_/-]+/.exec(masked);
    if (secondaryTag) {
      throw kbYamlUnsupported(`explicit YAML tag "${secondaryTag[0]}" is not supported (line ${lineIdx + 1})`);
    }
    const verbatimTag = /!<[^>]+>/.exec(masked);
    if (verbatimTag) {
      throw kbYamlUnsupported(`explicit YAML tag "${verbatimTag[0]}" is not supported (line ${lineIdx + 1})`);
    }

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
 * compact/multiline JSON-format YAML, quoted strings, and multiline block scalars `|`/`>`).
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
