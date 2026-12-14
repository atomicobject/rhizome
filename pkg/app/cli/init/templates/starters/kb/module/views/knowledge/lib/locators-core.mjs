/** Pure browser-safe AO e9dce951 locator rules with expanded structured-text evidence extensions.
 * Zero Node built-in imports so both Node scripts and browser views can share one implementation.
 * resolvePassage consumes already-read source files; missing map entries mean unavailable files.
 * splitLines matches all Python str.splitlines separators, including CRLF and Unicode.
 * Body fallback line numbers are relative to the trimmed body, as in AO.
 */
export const HASH_STATUS = 'Passage hash not verified by Rhizome';
export const TEXT_FILE_EXT = /\.(md|txt|csv|tsv|json|jsonl|sql|yaml|yml|xml|tla|cfg)$/i;
export const RAW_EVIDENCE_PATH = /^(?:products\/([A-Za-z0-9_-]+)\/)?sources\/_raw\/.+\.(md|txt|csv|tsv|json|jsonl|sql|yaml|yml|xml|tla|cfg)$/i;

export function normalizePassageText(text) {
  return String(text ?? '').trim().split(/\s+/u).join(' ');
}

export function safeLocalPath(path) {
  return !!path && !/^(?:[\\/]|[a-z][a-z\d+.-]*:)/i.test(path) && !path.split(/[\\/]/).includes('..') && !path.includes('\0');
}

export function splitLines(text) {
  if (!text) return [];
  const lines = text.split(/\r\n|[\n\r\v\f\x1c-\x1e\x85\u2028\u2029]/);
  if (/[\n\r\v\f\x1c-\x1e\x85\u2028\u2029]$/.test(text)) lines.pop();
  return lines;
}

export function noteBody(text) {
  return text.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').replace(/^---\n(?:(.*?)\n)?---(?:\n|$)/s, '').replace(/^(?:[ \t]*\n)+/, '');
}

export function sourceReference(body, recorded) {
  if (recorded) return recorded;
  let inside = false;
  for (const line of body.split('\n')) {
    if (/^##\s+Sources\s*$/i.test(line.trim())) { inside = true; continue; }
    if (inside && line.startsWith('## ')) break;
    const match = inside && /\[\[([^\]|#^\n]+)/.exec(line);
    if (match) return linkReference(match[1]);
  }
}

export function linkReference(ref) {
  return ref.trim().replace(/\/+$/, '').split('/').pop()?.replace(/\.md$/, '') ?? '';
}

const linePattern = /^L(\d+)(?:-L(\d+))?$/;
const timestampPattern = /^\d{1,2}:\d{2}(?::\d{2})?(?:-\d{1,2}:\d{2}(?::\d{2})?)?$/;

/** Parse the selector without IO; undefined entry means AO's default-file rule. */
export function selectLocator(paths, locator) {
  let span = locator, entry;
  if (locator.includes('::')) {
    const at = locator.indexOf('::'), prefix = locator.slice(0, at).trim();
    const basenameMatches = paths.filter(p => p.split('/').pop() === prefix);
    if (!prefix || /^[-+]\d+$/.test(prefix) || /^0+$/.test(prefix)) return { status: 'malformed' };
    if (/^\d+$/.test(prefix) || paths.includes(prefix) || basenameMatches.length) {
      span = locator.slice(at + 2);
      if (!span.trim()) return { status: 'malformed' };
      entry = /^\d+$/.test(prefix) ? paths[Number(prefix) - 1] : paths.includes(prefix) ? prefix : basenameMatches.length === 1 ? basenameMatches[0] : undefined;
      if (!entry) return { status: 'unresolved', reason: 'selector names nothing' };
    }
  }
  return { status: 'selected', span, entry };
}

export function resolvePassage(source, locator, files, sourceRef, lineCache) {
  const result = value => ({ ...value, hashStatus: HASH_STATUS });
  if (sourceRef?.startsWith('view:') || sourceRef?.startsWith('review:')) return result({ status: 'unsupported', scheme: sourceRef.split(':')[0] });
  if (!source) return result({ status: 'unresolved', reason: 'unknown source' });
  if (locator === undefined || locator === '') return result({ status: 'document-only' });
  const selected = selectLocator(source.paths, locator);
  if (selected.status !== 'selected') return result(selected);
  let { span, entry } = selected;
  if (entry && (!safeLocalPath(entry) || !TEXT_FILE_EXT.test(entry) || !files.has(entry))) return result({ status: 'unresolved', reason: 'not a local text file' });
  entry ??= source.paths.find(p => safeLocalPath(p) && TEXT_FILE_EXT.test(p) && files.has(p));
  const text = entry === undefined ? source.body.replace(/^(?:[ \t]*\n)+/, '') : files.get(entry);
  if (text === undefined || (!entry && !text.trim())) return result({ status: 'source-text-missing' });
  span = span.trim();
  if (!span) return result({ status: 'malformed' });
  const rawScheme = ['line', 'section', 'timestamp'].includes(source.scheme ?? '') ? source.scheme : linePattern.test(span) ? 'line' : timestampPattern.test(span) ? 'timestamp' : 'section';
  const scheme = rawScheme === 'timestamp' && linePattern.test(span) ? 'line' : rawScheme;
  if (scheme === 'timestamp') return result({ status: 'unsupported', scheme });
  let lines = lineCache?.get(text);
  if (!lines) {
    lines = splitLines(text.replace(/^\uFEFF/, ''));
    lineCache?.set(text, lines);
  }
  let start = 0, end = 0;
  if (scheme === 'line') {
    const match = linePattern.exec(span);
    if (!match) return result({ status: 'malformed' });
    start = Number(match[1]) - 1; end = Number(match[2] ?? match[1]);
    if (start < 0 || end <= start || end > lines.length) return result({ status: 'unresolved', reason: 'span not found' });
  } else {
    const segments = span.split('>').map(s => s.trim());
    if (segments.some(s => !s)) return result({ status: 'malformed' });
    const headings = [];
    let fenced = false;
    lines.forEach((line, index) => {
      if (/^\s*(```|~~~)/.test(line)) { fenced = !fenced; return; }
      const match = !fenced && /^(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$/.exec(line);
      if (match) headings.push({ index, level: match[1].length, text: match[2].trim().normalize('NFC') });
    });
    let lo = 0, hi = lines.length, level = 0;
    for (const segment of segments) {
      const hit = headings.find(h => lo <= h.index && h.index < hi && h.level > level && h.text === segment.normalize('NFC'));
      if (!hit) return result({ status: 'unresolved', reason: 'span not found' });
      start = hit.index; level = hit.level;
      end = headings.find(h => h.index > start && h.level <= level)?.index ?? lines.length;
      lo = start + 1; hi = Math.min(end, hi); end = hi;
    }
  }
  return result({ status: 'resolved', path: entry ?? source.path, startLine: start + 1, endLine: end, lines: lines.slice(start, end), before: lines.slice(Math.max(0, start - 3), start), after: lines.slice(end, end + 3) });
}
