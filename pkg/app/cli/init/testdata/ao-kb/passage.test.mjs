import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, symlink, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { readEvidence } from '../../templates/starters/ao-kb/module/scripts/read-evidence.mjs';
import { readPassage, readVaultText } from '../../templates/starters/ao-kb/module/views/knowledge/lib/passage.ts';
test('composition retains selector slots and exact context',async()=>{
 const source={path:'sources/s.md',body:'# Fallback\nbody',paths:['https://example.com/raw','missing.txt','sources/_raw/t.txt']};
 const read=async p=>p.endsWith('/t.txt')?'zero\none\ntwo\nthree\nfour\n':undefined;
 assert.equal((await readPassage(source,'2::L1',undefined,read)).status,'unresolved');
 const passage=await readPassage(source,'3::L2-L3',undefined,read);
 assert.deepEqual(passage,{status:'resolved',path:'sources/_raw/t.txt',startLine:2,endLine:3,lines:['one','two'],before:['zero'],after:['three','four'],hashStatus:'Passage hash not verified by Rhizome'});
 assert.equal((await readPassage(source,'L1',undefined,async()=>undefined)).lines[0],'# Fallback');
});
test('action reads bytes faithfully and confines real paths',async()=>{
 const root=await mkdtemp(join(tmpdir(),'ao-evidence-'));
 try {
  await mkdir(join(root,'sources/_raw'),{recursive:true});await mkdir(join(root,'.kb/index'),{recursive:true});
  const text='\ufeff---\r\nid: raw\r\n---\r\n# Exact\r\n';await writeFile(join(root,'sources/_raw/raw.md'),text);
  await writeFile(join(root,'.kb/index/kb-weights.json'),'{}');
  assert.deepEqual(await readEvidence(root,'sources/_raw/raw.md'),{content:text});
  assert.deepEqual(await readEvidence(root,'.kb/index/kb-weights.json'),{content:'{}'});
  await symlink('/etc/hosts',join(root,'sources/_raw/escape.txt'));
  for(const path of ['../outside','/etc/hosts','https://example.com','sources/source.md','sources/_raw/escape.txt','sources/_raw/missing.txt'])await assert.rejects(readEvidence(root,path));
 } finally {await rm(root,{recursive:true,force:true});}
});
test('browser access rejects unsafe paths and handles action envelopes',async()=>{
 const original=globalThis.fetch;const calls=[];
 try {
  globalThis.fetch=async(url,options)=>{calls.push([url,options]);return url.startsWith('/api/v1/files')?new Response('{}',{status:400}):Response.json({status:'ok',result:{content:'saved'}});};
  assert.equal(await readVaultText('../no'),undefined);assert.equal(calls.length,0);
  assert.equal(await readVaultText('.kb/index/kb-weights.json'),'saved');assert.equal(calls.length,2);
  globalThis.fetch=async url=>url.startsWith('/api/v1/files')?Response.json({content:'served'}):Response.json({status:'refused',reason:'untrusted'});
  assert.equal(await readVaultText('.kb/index/kb-weights.json'),'served');
  globalThis.fetch=async()=>Response.json({status:'refused',reason:'untrusted'});
  await assert.rejects(readVaultText('.kb/index/kb-weights.json'));
  globalThis.fetch=async()=>{throw new Error('offline');};await assert.rejects(readVaultText('sources/_raw/raw.md'));
 } finally {globalThis.fetch=original;}
});

test('missing optional files use the HTTP status without relying on OS error text', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url) => {
    if (url.startsWith('/api/v1/actions')) {
      return Response.json({status:'ok', result:{content:'saved'}});
    }
    if (url.includes('refused')) return Response.json({error:'Access is denied.'}, {status:400});
    return Response.json({error:'The system cannot find the path specified.'}, {status:404});
  });
  assert.equal(await readVaultText('products/alpha/decisions.md'), undefined);
  await assert.rejects(readVaultText('refused.md'), /Source text could not be read/);
  assert.equal(await readVaultText('.kb/index/kb-weights.json'), 'saved');
});

// The files API follows an in-vault symlink and names its target; the read-evidence action
// refuses one. Evidence reads refuse it on both routes, so trust never changes what a view shows.
test('a symlinked saved analysis or raw evidence file is refused through the files API too',async()=>{
 const original=globalThis.fetch;const calls=[];
 try {
  globalThis.fetch=async url=>{calls.push(url);return url.startsWith('/api/v1/files')?Response.json({path:decodeURIComponent(url.split('path=')[1]),resolvedPath:'notes/other.json',content:'aliased'}):Response.json({status:'ok',result:{content:'saved'}});};
  for(const path of ['.kb/index/kb-weights.json','sources/_raw/raw.md'])await assert.rejects(readVaultText(path),/symlink/,path);
  assert.ok(calls.every(url=>url.startsWith('/api/v1/files')),'a refused alias never falls back to the action');
  assert.equal(await readVaultText('.kb/config/products.md'),'aliased','other vault files follow the files API');
  globalThis.fetch=async()=>Response.json({path:'.kb/index/kb-weights.json',content:'served'});
  assert.equal(await readVaultText('.kb/index/kb-weights.json'),'served');
 } finally {globalThis.fetch=original;}
});

// The files API cleans a path before it reads it, so evidence is classified, and read on both
// routes, by the path the server reads, not by how the citation spells it.
test('a non-canonical spelling of evidence is still refused as a symlink and reaches the action canonical',async()=>{
 const original=globalThis.fetch;const calls=[];
 try {
  globalThis.fetch=async url=>{calls.push(url);return url.startsWith('/api/v1/files')?Response.json({path:'cleaned',resolvedPath:'notes/other.md',content:'aliased'}):Response.json({status:'ok',result:{content:'saved'}});};
  for(const path of [' sources/_raw/example.md','./sources/_raw/example.md','sources//_raw/example.md','sources/./_raw/example.md','sources\\_raw\\example.md','./.kb/index/kb-weights.json','.KB/index/kb-weights.json'])await assert.rejects(readVaultText(path),/symlink/,path);
  for(const path of ['./../outside.md','/sources/_raw/example.md','.'])assert.equal(await readVaultText(path),undefined,path);
  const sent=[];
  globalThis.fetch=async(url,options)=>{sent.push(url.startsWith('/api/v1/files')?decodeURIComponent(url.split('path=')[1]):JSON.parse(options.body).path);return url.startsWith('/api/v1/files')?new Response('{}',{status:400}):Response.json({status:'ok',result:{content:'saved'}});};
  assert.equal(await readVaultText('./sources//_raw/example.md'),'saved');
  assert.deepEqual(sent,['sources/_raw/example.md','sources/_raw/example.md']);
 } finally {globalThis.fetch=original;}
});

test('refused default file never becomes a fallback excerpt; selected files read alone',async()=>{
 const source={path:'sources/s.md',paths:['sources/_raw/a.txt','sources/_raw/b.txt'],body:'fallback'};
 assert.equal((await readPassage(source,'L1',undefined,async()=>{throw new Error('refused');})).status,'unresolved');
 const seen=[];const result=await readPassage(source,'2::L1',undefined,async p=>{seen.push(p);return 'selected';});
 assert.deepEqual(seen,['sources/_raw/b.txt']);assert.deepEqual(result.lines,['selected']);
});
