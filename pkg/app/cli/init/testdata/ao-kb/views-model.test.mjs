import assert from "node:assert/strict";
import test from "node:test";
import { isPositional, ownerKey } from "../../templates/starters/ao-kb/module/views/knowledge/lib/knowledge.ts";
import { sourceType } from "../../templates/starters/ao-kb/module/bindings/render.mjs";
import {
  BINDING_MANIFESTS,
  codePath,
  extractOwnRecord,
  isKeyedRecordRef,
  isMissingRecordError,
  kindOf,
  ownRecordQuery,
  productsOf,
  modelProducts,
  declaredEvidence,
  declarer,
  fieldRows,
  modelObservations,
  readBindingFreshness,
  syncCompare,
  typeSpec,
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/model.ts";

const str = (scalar) => ({ kind: "string", scalar });
const list = (...items) => ({ kind: "array", items: items.map(str) });
const obj = (entries) => ({
  kind: "object",
  entries: Object.entries(entries).map(([key, value]) => ({
    key,
    value: typeof value === "string" ? str(value) : value,
  })),
});
const FEATURES = "artifacts/_assets/_model/features.yaml";

test("endpoints open by their own fragment; positional records open as records", () => {
  const keyed = { notePath: FEATURES, kind: "EMBEDDED", fragment: "record:v1:def", nodeId: "record-v1-def" };
  assert.equal(ownerKey(keyed), `${FEATURES}#record:v1:def`);
  assert.equal(isPositional(keyed), false);
  const positional = { notePath: FEATURES, kind: "EMBEDDED", fragment: "record-pos:v1:h:123", nodeId: "record-pos-v1-123" };
  assert.equal(ownerKey(positional), `${FEATURES}#record-pos:v1:h:123`);
  assert.equal(isPositional(positional), true);
  const section = { notePath: "assertions/a.md", kind: "EMBEDDED", fragment: "connections-805", nodeId: "assertions/a.md#connections-805" };
  assert.equal(ownerKey(section), "assertions/a.md", "a Markdown section belongs to its note");
  assert.equal(ownerKey({ notePath: "assertions/a.md", kind: "NOTE" }), "assertions/a.md");
});

const spec = typeSpec(
  {
    type: {
      label: "Use case",
      annotations: { source: { key: { field: "id" }, title: ["name", "t"] } },
      fields: [
        { name: "v_name", sourcePath: "name", annotations: { field: { path: "name" } } },
        { name: "v_screens", annotations: { field: { path: "screens" }, references: { to: ["AOKBModel_screen"], values: "ELEMENTS", edge: { name: "serves", direction: "INBOUND" } } } },
        { name: "v_user", annotations: { field: { path: "user" }, references: { to: ["AOKBModel_user"], values: "VALUE", edge: { name: "serves", direction: "OUTBOUND" } } } },
        { name: "v_next", annotations: { field: { path: "next" }, references: { to: ["AOKBModel_flow"], values: "ELEMENTS" } } },
        { name: "v_supported_5f_by", annotations: { field: { path: "supported_by" }, references: { to: ["Assertion"], targetKey: ["$fileStem", "aoId"], values: "ELEMENTS", edge: { name: "evidenced-by", direction: "OUTBOUND" } } } },
      ],
    },
  },
  "AOKBModel_flow_single",
);

test("fields stay in authored order and each reference value shows its workspace link", () => {
  assert.equal(spec.label, "Use case");
  assert.equal(spec.references[0].name, "v_screens", "links are keyed by GraphQL field name");
  const to = (notePath, fragment) => ({ notePath, kind: fragment ? "EMBEDDED" : "NOTE", fragment });
  const link = (value, title, ref) => ({ value, resolved: !!ref, title: title ?? null, ref: ref ?? null });
  const rows = fieldRows(
    obj({ id: "FLOW-1", name: "Book", trigger: "Patient taps", screens: list("SCR-1", "SCR-gone", "*"), user: "PAT", next: list("FLOW-2"), supported_by: list("a-1", "a-missing"), implements: list("src/x.go") }),
    spec,
    {
      v_screens: [link("SCR-1", "Book screen", to("s.yaml", "record:v1:1")), link("SCR-gone"), link("*")],
      v_user: [link("PAT")],
      v_next: [link("FLOW-2", "Next flow", to("f.yaml", "record:v1:2"))],
      v_supported_5f_by: [link("a-1", "a-1 note title", to("assertions/a.md")), link("a-missing")],
    },
    new Map([["assertions/a.md", "A claim"]]),
  );
  assert.deepEqual(rows.map((r) => r.key), ["trigger", "screens", "user", "next", "supported_by"], "identity, title and code paths are shown elsewhere");
  assert.equal(rows[0].atoms, undefined, "a plain field is authored text");
  assert.deepEqual(rows[1].atoms.map((a) => a.target?.title ?? a.state), ["Book screen", "unresolved", "wildcard"]);
  assert.equal(rows[1].atoms[0].target.key, "s.yaml#record:v1:1");
  assert.deepEqual(rows[2].atoms.map((a) => a.state), ["unresolved"], "an ambiguous or missing key links nowhere");
  assert.deepEqual(rows[3].atoms.map((a) => [a.target?.title, a.state]), [["Next flow", "no edge"]], "a checked reference links but stays distinct from a relationship");
  assert.deepEqual(rows[4].atoms.map((a) => a.target?.title ?? a.state), ["A claim", "unresolved"], "a claim reads as it does elsewhere");
});

test("the declaring end of a stored edge is the one whose authored value names the other", () => {
  const flow = { key: "flow", aoValue: "FLOW-1", value: obj({ id: "FLOW-1", screens: list("SCR-1") }) };
  const screen = { key: "screen", aoValue: "SCR-1", value: obj({ id: "SCR-1" }) };
  assert.equal(declarer(screen, flow), "flow", "an INBOUND field stores screen → flow, authored by the flow");
  const feature = { key: "feature", aoValue: "F-1", value: obj({ flows: list("FLOW-1") }) };
  assert.equal(declarer(feature, flow), "feature");
  assert.equal(declarer({ key: "a" }, { key: "b" }), "a", "unknown values keep the stored source");
});

test("code paths are exact and never escape the configured roots", () => {
  assert.equal(codePath(" src/booking.go "), "src/booking.go");
  for (const raw of ["/etc/passwd", "../other/x.go", "src/../../x.go", "https://example.com/x.go", "C:\\x.go", ""])
    assert.equal(codePath(raw), undefined, raw);
});

test("model sync groups by file, names each row and changed claim, and missing dates are unknown", () => {
  const claim = (path, aoId, updatedAt) => ({ path, aoId, updatedAt, title: path, ref: { notePath: path, kind: "NOTE" } });
  const changed = claim("assertions/changed.md", "a-1", "2026-11-04");
  const older = claim("assertions/older.md", "a-2", "2026-10-01");
  const undated = claim("assertions/undated.md", "a-3", null);
  const claims = [changed, older, undated];
  const row = (key, notePath, evidence, supported) => ({
    key, ref: { notePath, kind: "EMBEDDED", fragment: key }, title: key, typeName: "AOKBModel_flow_single", aoValue: key,
    value: obj({ id: key, supported_by: list(...supported) }), evidence,
    links: {
      v_supported_5f_by: supported.map((value) => {
        const to = claims.find((a) => a.aoId === value);
        return { value, resolved: !!to, title: to?.title ?? null, ref: to?.ref ?? null };
      }),
    },
  });
  const rows = [
    row("F-1", FEATURES, [changed.path], ["a-1"]),
    row("F-2", FEATURES, [older.path], ["a-2"]),
    row("F-3", FEATURES, [undated.path, changed.path], ["a-3", "a-1", "a-gone"]),
    row("W-1", "flows.yaml", [changed.path], ["a-1"]),
  ];
  const result = modelObservations(
    [{ notePath: FEATURES, synced: "2026-10-20T09:00:00Z" }, { notePath: "flows.yaml", synced: null }],
    rows,
    { AOKBModel_flow_single: spec },
    [changed, older, undated],
  );
  assert.equal(result.sync.length, 1, "one entry per file, not per row");
  assert.deepEqual(result.sync[0].rows.map((r) => [r.record.key, r.changed.map((a) => a.aoId)]), [["F-1", ["a-1"]], ["F-3", ["a-1"]]]);
  assert.deepEqual(result.unknown.map((g) => [g.file.notePath, g.rows.map((r) => r.record.key)]), [[FEATURES, ["F-3"]], ["flows.yaml", ["W-1"]]]);
  assert.deepEqual(result.dangling.map((d) => [d.record.key, d.field, d.id]), [["F-3", "supported_by", "a-gone"]]);
  const capped = { ...row("F-4", FEATURES, [changed.path], ["a-1", "a-2"]), evidenceTruncated: true };
  const partial = modelObservations([], [capped], { AOKBModel_flow_single: spec }, [changed]);
  assert.deepEqual(partial.dangling, [], "a capped edge read does not change each value's native resolution");
  assert.deepEqual(partial.incomplete.map((r) => r.key), ["F-4"], "the capped read is disclosed");
  assert.equal(syncCompare("2026-11-04", "2026-11-04T00:00:00Z"), "not later");
  assert.equal(syncCompare("not a date", "2026-11-04"), "unknown");
});

test("declared evidence follows each value's native resolution, including file-stem citations", () => {
  const ref = { notePath: "assertions/claim-slug.md", kind: "NOTE" };
  const claim = { path: ref.notePath, aoId: "CLAIM-001", updatedAt: null, title: "Claim", ref };
  const record = {
    key: "F-1", ref: { notePath: FEATURES, kind: "EMBEDDED", fragment: "F-1" }, title: "F-1", typeName: "AOKBModel_flow_single", aoValue: "F-1",
    value: obj({ id: "F-1", supported_by: list("claim-slug", "CLAIM-001", "a-gone") }),
    evidence: [claim.path],
    links: {
      v_supported_5f_by: [
        { value: "claim-slug", resolved: true, title: "Claim", ref },
        { value: "CLAIM-001", resolved: true, title: "Claim", ref },
        { value: "a-gone", resolved: false, title: null, ref: null },
      ],
    },
  };
  const declared = declaredEvidence(record, spec, [claim]);
  assert.deepEqual(declared.map((d) => [d.field, d.id, d.assertion?.path]), [
    ["supported_by", "claim-slug", claim.path],
    ["supported_by", "CLAIM-001", claim.path],
    ["supported_by", "a-gone", undefined],
  ]);
  const result = modelObservations([], [record], { AOKBModel_flow_single: spec }, [claim]);
  assert.deepEqual(result.dangling.map((d) => d.id), ["a-gone"], "a citation by file stem is not dangling");
});

test("binding freshness is the compiler's published status, and only ready reads as current", async () => {
  const read = (model, knowledge = { status: "ready" }) => async (path) => {
    const doc = { [BINDING_MANIFESTS.model]: model, [BINDING_MANIFESTS.knowledge]: knowledge }[path];
    return doc === undefined || typeof doc === "string" ? doc : JSON.stringify(doc);
  };
  assert.deepEqual(await readBindingFreshness(read({ status: "ready" })), { state: "ready" });
  const failed = { status: "stale", sdlHash: "previous", diagnostics: [{ severity: "error", message: "metamodel.yaml: bad indentation" }] };
  const stale = await readBindingFreshness(read(failed));
  assert.equal(stale.state, "stale", "a failed refresh retains the previous generation, marked stale");
  assert.match(stale.notice, /^Product model bindings are stale/);
  assert.equal((await readBindingFreshness(read({ status: "ready" }, failed))).state, "stale", "stale knowledge admission is not current either");
  const error = await readBindingFreshness(read({ status: "error" }));
  assert.equal(error.state, "error");
  assert.match(error.notice, /^Product model bindings are incomplete/);
  for (const unreadable of [undefined, "{not json", { status: "pending" }]) {
    const unknown = await readBindingFreshness(read(unreadable));
    assert.equal(unknown.state, "unknown", JSON.stringify(unreadable));
    assert.match(unknown.notice, /could not be read/);
  }
  assert.equal((await readBindingFreshness(async () => { throw new Error("refused"); })).state, "unknown");
  // Below schemaVersion 8 the model stage is not applicable, never unreadable or not ready.
  const legacy = await readBindingFreshness(read({ status: "not applicable" }));
  assert.equal(legacy.state, "not applicable");
  assert.match(legacy.notice, /not applicable below schemaVersion 8/);
  assert.equal((await readBindingFreshness(read({ status: "not applicable" }, failed))).state, "stale", "stale knowledge admission still reads as stale");
  assert.equal((await readBindingFreshness(read({ status: "ready" }, { status: "not applicable" }))).state, "unknown", "knowledge admission is never not applicable");
});

test("a model type's kind reads the same for every origin the compiler emits", () => {
  for (const kind of ["question", "follow-up", "worker-job", "status-set", "a_b", "x-", "café"])
    for (const origin of ["single", "product", "account"])
      assert.equal(kindOf(sourceType(kind, origin)), kind);
});

test("product folders own their rows and shared model rows use authored tags", () => {
  const model = "artifacts/_assets/_model/features.yaml";
  const at = (notePath, typeName = "AOKBModel_feature_single") => ({ notePath, typeName });
  assert.deepEqual(productsOf(["alpha", "*"], at(model)), ["alpha", "*"]);
  assert.deepEqual(productsOf(undefined, at(`products/beta/${model}`, "AOKBModel_feature_product")), ["beta"]);
  assert.deepEqual(productsOf([], at(`products/beta/${model}`, "AOKBModel_feature_product")), ["beta"]);
  assert.deepEqual(productsOf(["alpha"], at(`products/beta/${model}`, "AOKBModel_feature_product")), ["beta"]);
  // Account rows are admitted only when tagged with the selected product or "*".
  assert.deepEqual(productsOf(undefined, at(model, "AOKBModel_feature_account")), ["*"]);
  assert.deepEqual(productsOf(undefined, at(model)), []);
});

test("contained rows inherit the model container's product tags", () => {
  const notePath = "artifacts/_assets/_model/collections.yaml";
  const collection = { notePath, fragment: "c1", typeName: "AOKBModel_collection_single" };
  const event = { notePath, fragment: "e1", typeName: "AOKBModel_event_single" };
  const membership = modelProducts([
    { ref: event, aoProductTags: ["beta"], workspace: { parentRef: collection } },
    {
      ref: collection,
      aoProductTags: ["alpha"],
      workspace: { parentRef: { notePath, typeName: "AOKBModelFile" } },
    },
  ]);
  assert.deepEqual(membership.get(`${notePath}#e1`), ["alpha"]);
  assert.deepEqual(membership.get(`${notePath}#c1`), ["alpha"]);
  const missing = modelProducts([{ ref: event, aoProductTags: ["beta"], workspace: { parentRef: collection } }]);
  assert.equal(missing.get(`${notePath}#e1`), undefined);
});

test("single model record reads use direct node(ref:) for keyed refs and typed root for positional or non-keyed refs", () => {
  const keyed = `${FEATURES}#record:v1:0123456789abcdef`;
  const positional = `${FEATURES}#record-pos:v1:hash123:0123456789abcdef`;
  const hashInPath = "artifacts/v#1/features.yaml#record:v1:0123456789abcdef";

  assert.equal(isKeyedRecordRef(keyed), true);
  assert.equal(isKeyedRecordRef("features.yaml#record:v1:abc123"), true);
  assert.equal(isKeyedRecordRef(positional), false);
  assert.equal(isKeyedRecordRef(hashInPath), false);
  assert.equal(isKeyedRecordRef(FEATURES), false);
  assert.equal(isKeyedRecordRef(`${FEATURES}#record:v1:`), false);
  assert.equal(isKeyedRecordRef(`${FEATURES}#record:v1:a:b`), false);
  assert.equal(isKeyedRecordRef("#record:v1:abc123"), false);

  const direct = ownRecordQuery("AOKBModel_feature_single", keyed, "title");
  assert.equal(direct.mode, "direct");
  assert.match(direct.query, /r: node\(ref: \$ref\) \{ __typename \.\.\. on AOKBModel_feature_single \{ title \} \}/);
  assert.doesNotMatch(direct.query, /aOKBModel_feature_single/);

  const typed = ownRecordQuery("AOKBModel_position_account", positional, "title");
  assert.equal(typed.mode, "typed");
  assert.match(typed.query, /r: aOKBModel_position_account\(first: 1, filters: \[\{field: "ref", op: eq, value: \$ref\}\]\)/);
  assert.doesNotMatch(typed.query, /node\(ref:/);

  assert.equal(ownRecordQuery("AOKBModel_feature_single", hashInPath, "title").mode, "typed");
});

test("single model record extraction verifies concrete type and canonical ref identity", () => {
  const typeName = "AOKBModel_feature_single";
  const keyed = `${FEATURES}#record:v1:abc123`;
  const record = {
    __typename: typeName,
    ref: { notePath: FEATURES, kind: "EMBEDDED", fragment: "record:v1:abc123", typeName },
    title: "Book an appointment",
  };

  assert.equal(extractOwnRecord("direct", { r: record }, typeName, keyed), record);
  assert.equal(extractOwnRecord("typed", { r: [record] }, typeName, keyed), record);
  assert.equal(extractOwnRecord("direct", { r: null }, typeName, keyed), null);
  assert.equal(extractOwnRecord("typed", { r: [] }, typeName, keyed), null);

  // Wrong concrete type: inline fragment omitted ref, __typename differs.
  assert.equal(
    extractOwnRecord("direct", { r: { __typename: "AOKBModel_screen_single" } }, typeName, keyed),
    null,
  );
  // Mismatched ref.typeName or canonical ref key is rejected.
  assert.equal(
    extractOwnRecord(
      "direct",
      { r: { ...record, ref: { ...record.ref, typeName: "AOKBModel_screen_single" } } },
      typeName,
      keyed,
    ),
    null,
  );
  assert.equal(
    extractOwnRecord(
      "direct",
      { r: { ...record, ref: { ...record.ref, fragment: "record:v1:other" } } },
      typeName,
      keyed,
    ),
    null,
  );
  assert.equal(
    extractOwnRecord(
      "direct",
      { r: { ...record, ref: { ...record.ref, notePath: "other.yaml" } } },
      typeName,
      keyed,
    ),
    null,
  );
  // Missing-record GraphQL errors are distinguished from transport and schema failures.
  for (const code of [
    "record_locator_unresolved",
    "record_locator_invalid",
    "record_locator_stale",
    "record_key_ambiguous",
    "record_identity_mismatch",
    "record_identity_changed",
    "record_type_mismatch",
  ]) {
    assert.equal(isMissingRecordError(new Error(code)), true, code);
  }
  assert.equal(isMissingRecordError(new Error("Failed to fetch")), false);
  assert.equal(isMissingRecordError(new Error('Unknown type "AOKBModel_missing"')), false);
  assert.equal(
    isMissingRecordError(new Error("record_locator_unresolved\ninternal database failure")),
    false,
  );
  assert.equal(isMissingRecordError(new Error("")), false);
  assert.equal(isMissingRecordError("record_locator_unresolved"), false);
});
