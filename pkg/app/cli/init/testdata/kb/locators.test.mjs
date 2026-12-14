import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolvePassage, splitLines, noteBody, sourceReference, safeLocalPath, HASH_STATUS } from '../../templates/starters/kb/module/views/knowledge/lib/locators.ts';
import { loadSourceDocument, sourceLines } from '../../templates/starters/kb/module/views/knowledge/lib/source-document.ts';
const cases=JSON.parse(readFileSync(new URL('../ao-kb/locator-parity/cases.json',import.meta.url)));
const golden=JSON.parse(readFileSync(new URL('../ao-kb/locator-parity/golden.json',import.meta.url)));
assert.equal(golden.toolkitCommit,'e9dce951ab4cd6aa9ccc734df96590bde25ccde9');
for (const [i,c] of cases.entries()) test(`AO parity: ${c.name}`,()=>{
 const actual=resolvePassage({path:'sources/source.md',paths:c.paths,body:c.body??'',scheme:c.scheme},c.locator,new Map(Object.entries(c.files)));
 const expected=golden.results[i];
 if(c.name.startsWith('timestamp')) { assert.equal(actual.status,'unsupported');assert.equal(actual.scheme,'timestamp'); }
 else {assert.equal(actual.status,expected.status);if(actual.status==='resolved') {assert.deepEqual(actual.lines,expected.lines);assert.equal(actual.endLine-actual.startLine+1,actual.lines.length);}}
 assert.equal(actual.hashStatus,HASH_STATUS);
});
test('body, source precedence, unsupported refs and path boundaries',()=>{
 assert.equal(noteBody('\ufeff---\r\nid: s\r\n---\r\n\r\n# A\r\n'),'# A\n');
 assert.equal(sourceReference('## Sources\n[[sources/first.md|First]]\n[[second]]'),'first');
 assert.equal(sourceReference('## Sources\n[[first]]','explicit'),'explicit');
 assert.equal(resolvePassage(undefined,'L1',new Map()).reason,'unknown source');
 assert.equal(resolvePassage({path:'sources/s.md',paths:[],body:''},undefined,new Map()).status,'document-only');
 assert.equal(resolvePassage(undefined,'field',new Map(),'view:foo').status,'unsupported');
 for(const p of ['/a','../a','a/../b','https://a','C:\\a','\\server\\a'])assert.equal(safeLocalPath(p),false);
 assert.deepEqual(splitLines('a\n\n'),['a','']);
});

test('line-span override resolves explicit L<start>-L<end> on timestamp sources while keeping timestamps unsupported', () => {
 const transcriptLines = Array.from({ length: 20 }, (_, i) => `Line ${i + 1}: transcript utterance ${i + 1}`);
 const files = new Map([['sources/_raw/call.txt', `${transcriptLines.join('\n')}\n`]]);
 const source = { path: 'sources/call.md', paths: ['sources/_raw/call.txt'], body: '', scheme: 'timestamp' };

 const lineSpan = resolvePassage(source, 'L12-L18', files);
 assert.equal(lineSpan.status, 'resolved');
 assert.equal(lineSpan.path, 'sources/_raw/call.txt');
 assert.equal(lineSpan.startLine, 12);
 assert.equal(lineSpan.endLine, 18);
 assert.equal(lineSpan.lines.length, 7);
 assert.equal(lineSpan.lines[0], 'Line 12: transcript utterance 12');
 assert.equal(lineSpan.lines[6], 'Line 18: transcript utterance 18');

 const singleLine = resolvePassage(source, 'L5', files);
 assert.equal(singleLine.status, 'resolved');
 assert.deepEqual(singleLine.lines, ['Line 5: transcript utterance 5']);

 const ts = resolvePassage(source, '01:23', files);
 assert.equal(ts.status, 'unsupported');
 assert.equal(ts.scheme, 'timestamp');

 const nonLine = resolvePassage(source, 'Introduction', files);
 assert.equal(nonLine.status, 'unsupported');
 assert.equal(nonLine.scheme, 'timestamp');
});

test('loadSourceDocument opens structured evidence extensions (csv, json, sql, yaml, xml, tla, cfg) via TEXT_FILE_EXT', async () => {
 const rawContents = {
  'sources/_raw/schema.sql': 'CREATE TABLE orders (\n  id UUID PRIMARY KEY\n);\n',
  'sources/_raw/spec.tla': '---- MODULE Orders ----\nINVARIANT PositiveTotal\n====\n',
  'sources/_raw/export.csv': 'id,total\nord-1,42\n',
 };
 const source = {
  path: 'sources/db-evidence.md',
  kbId: 'src-db',
  title: 'DB Evidence',
  content: '---\npath:\n  - sources/_raw/schema.sql\n  - sources/_raw/spec.tla\n  - sources/_raw/export.csv\n  - sources/_raw/diagram.png\n---\n',
  sourcePaths: [
   'sources/_raw/schema.sql',
   'sources/_raw/spec.tla',
   'sources/_raw/export.csv',
   'sources/_raw/diagram.png',
  ],
 };
 const data = {
  source: [source],
  assertion: [
   {
    path: 'assertions/order-pk.md',
    kbId: 'a-pk',
    title: 'Order PK',
    provenanceSource: 'sources/db-evidence.md',
    provenanceLocator: 'schema.sql::L1-L2',
    sourcesSection: {
     citations: [
      {
       recordedLink: '[[sources/db-evidence.md]]',
       sources: [{ path: 'sources/db-evidence.md' }],
      },
     ],
    },
   },
  ],
  concept: [],
  artifact: [],
  conflictRegistry: [],
 };
 const doc = await loadSourceDocument(source, data, async (p) => rawContents[p]);
 assert.deepEqual(
  doc.slots.map((s) => [s.path, s.status]),
  [
   ['sources/_raw/schema.sql', 'Available'],
   ['sources/_raw/spec.tla', 'Available'],
   ['sources/_raw/export.csv', 'Available'],
   ['sources/_raw/diagram.png', 'Not an eligible local text file'],
  ],
 );
 assert.equal(doc.files.length, 3);
 assert.equal(doc.citers.length, 1);
 assert.equal(doc.citers[0].passage.status, 'resolved');
 assert.equal(doc.citers[0].passage.path, 'sources/_raw/schema.sql');
 assert.deepEqual(doc.citers[0].passage.lines, ['CREATE TABLE orders (', '  id UUID PRIMARY KEY']);
});

test('source text highlights overlapping spans once and shows margins at their starts', () => {
 const file = { path: 'f', content: 'a\nb\nc\nd\ne' };
 const span = (path,startLine,endLine) => ({ passage: { status:'resolved', path, startLine, endLine } });
 const rows = sourceLines(file, [span('f',1,3), span('f',2,2), span('f',2,4), span('g',5,5)]);
 assert.deepEqual(rows.map(r => r.recorded), [true,true,true,true,false]);
 assert.deepEqual(rows.map(r => r.rows.length), [1,2,0,0,0]);
});
