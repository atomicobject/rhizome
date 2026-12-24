export async function follow(rzm, input) {
  // Paired probe of a fixed traversal and one additional question at its boundary.
  // This recipe knows the meaning of KbClaim and uses unique authored IDs in this fixture.
  const { pathToFileURL } = await import('node:url')
  const kb = await import(
    pathToFileURL(process.cwd() + '/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs').href
  )
  const seen = []
  async function query(doc, variables) {
    const r = await rzm.ontologyQuery({ query: doc, variables })
    if (!r.ok || r.payload.errors?.length || r.payload.warnings?.length) {
      throw Error(JSON.stringify(r.payload?.errors || r.diagnostic || r.payload?.warnings))
    }
    for (const [alias, page] of Object.entries(r.payload.extensions?.typedRoots ?? {})) {
      if (page.status !== 'complete') throw Error('incomplete ' + alias)
    }
    return r.payload.data
  }
  const main = await query(
    `query($key:String!){
  kbItem(first:2,filters:[{field:"kbId",value:$key}]){
    kbId name ref{ref}
    about:neighborhood(direction:INBOUND,relation:"subjects",type:"KbClaim",first:12){
      truncated nodes{...on KbClaim {
        kbId status predicate evidenceIds evidence(first:12){...on Source{path}}
        answers:neighborhood(direction:INBOUND,first:12){
          truncated nodes{__typename
            ...on KbClaim{kbId predicate objectIds subjectIds subjects(first:12){...on KbClaim{kbId headline status}}}
            ...on KbCheck{kbId evalStatus}
          }
        }
        objects(first:12){...on KbRule{kbId title
          proof:neighborhood(direction:INBOUND,type:"KbCheck",first:12){truncated nodes{...on KbCheck{kbId evalStatus}}}
        }}
      }}
    }
  }
}`,
    { key: input.id },
  )
  if (main.kbItem.length !== 1) return { stop: 'ambiguous or missing' }
  const focus = main.kbItem[0]
  if (focus.about.truncated || focus.about.nodes.length !== 1) return { stop: 'narrow focus' }
  const item = focus.about.nodes[0]
  if (item.answers.truncated || item.objects.some((o) => o.proof?.truncated)) return { stop: 'cut page' }
  const edits = item.answers.nodes.filter((n) => n.__typename === 'KbClaim' && n.objectIds.includes(item.kbId))
  const proof = [
    ...item.objects.flatMap((o) => o.proof?.nodes ?? []),
    ...item.answers.nodes.filter((n) => n.__typename === 'KbCheck'),
  ]
  const replies = [...new Set(edits.flatMap((n) => n.subjects.map((s) => s.kbId)).filter(Boolean))]
  const fixed = {
    item: item.kbId,
    standing: item.status,
    changes: edits.map((e) => e.predicate).sort(),
    replies,
    checks: proof.map((p) => [p.kbId, p.evalStatus]).sort(),
    unresolved: item.evidenceIds.filter((k) => !item.evidence.some((e) => e.path === 'sources/' + k + '.md')),
  }
  if (!replies.length) return { fixed, stop: 'no resolved response' }
  async function passages(ids) {
    const rows = await kb.records(rzm, ids, {})
    if (ids.some((k) => rows.filter((row) => row.kbId === k).length !== 1)) {
      throw Error('ambiguous or missing claim')
    }
    return (await kb.passages(rzm, rows, { around: 0 })).map((p) => ({
      id: p.kbId,
      at: p.at,
      text: p.text,
      gap: p.gap,
    }))
  }
  async function traced(name, fn) {
    seen.push('start ' + name)
    const result = await fn()
    seen.push('end ' + name)
    return result
  }
  // The first packet and frontier have independent prerequisites after the nested query.
  const [more, sources] = await Promise.allSettled([
    traced('frontier', () =>
      query(
        `query($ids:[String!]!){
    incoming:groupCounts(type:"KbClaim",filters:[{field:"objectIds",op:in,values:$ids}],
      by:[{field:"predicate"}],first:6){total groups{values count} truncated}
  }`,
        { ids: replies },
      )),
    traced('passages', () => passages([item.kbId, ...replies])),
  ])
  if (more.status === 'rejected' || sources.status === 'rejected') {
    return { fixed, stop: 'incomplete', more, sources, seen }
  }
  const frontier = more.value.incoming
  const ret = { fixed, frontier, words: sources.value, seen }
  if (frontier.truncated) return { ...ret, stop: 'unexamined groups' }
  if (!frontier.total) return ret
  // This experiment follows one further hop. A general runner must enforce cycle and cost limits.
  const next = await query(
    `query($ids:[String!]!){
 changes:kbClaim(first:12,filters:[{field:"objectIds",op:in,values:$ids}]){
    kbId predicate objectIds subjectIds subjects(first:12){...on KbClaim{kbId headline}}
 }
}`,
    { ids: replies },
  )
  const ids = [...new Set(next.changes.flatMap((n) => n.subjects.map((s) => s.kbId)).filter(Boolean))]
  return {
    ...ret,
    next: next.changes,
    additional: ids.length ? await passages(ids) : [],
    stop: 'one extra hop only',
  }
}
