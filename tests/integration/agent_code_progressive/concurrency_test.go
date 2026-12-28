//go:build integration

package integration

import "testing"

func TestPersistentClientBoundsFanoutWithoutLosingConnection(t *testing.T) {
	t.Parallel()

	node := nodePathOrSkip(t)
	fixture := newProgressiveCodeFixture(t)
	binary := buildProgressiveBinary(t)
	const script = `import assert from "node:assert/strict";
const {createClient}=await import(process.env.PROGRESSIVE_MODULE);
const client=createClient({executablePath:process.env.PROGRESSIVE_BINARY,vaultPath:process.env.PROGRESSIVE_VAULT});
try {
 const results=await Promise.allSettled(Array.from({length:40},()=>client.files({inputs:["notes/guide.md"],includeContent:true})));
 const passed=results.filter(r=>r.status==="fulfilled");
 const rejected=results.filter(r=>r.status==="rejected");
 assert.equal(passed.length,32);
 assert.equal(rejected.length,8);
 assert(passed.every(r=>r.value.ok));
 assert(rejected.every(r=>r.reason.code==="queue_full" && r.reason.details.mayHaveExecuted===false));
 const after=await client.files({inputs:["notes/guide.md"],includeContent:true});
 assert.equal(after.ok,true);
 assert.equal(after.payload.files[0].content,passed[0].value.payload.files[0].content);
} finally {await client.close();}
`
	fixture.runPersistent(t, node, binary, script, map[string]string{"PROGRESSIVE_VAULT": fixture.vault}, "files")
}
