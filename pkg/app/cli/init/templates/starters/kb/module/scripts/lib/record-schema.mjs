/**
 * What a KB record may hold: the tables `kb-graph.mjs apply` validates against, and the text
 * `kb-graph.mjs schema` prints from them.
 */
import { readFileSync } from 'node:fs';
import {
  CANONICAL_PREDICATES,
  CHECK_KINDS,
  CLAIM_KINDS,
  CLOSED_STATUSES,
  FAILING_EVAL_STATUSES,
  INACTIVE_DECISION_STATUSES,
  ITEM_KINDS,
  PASSING_EVAL_STATUSES,
  PK_KEY_ROLES,
  RESTRICTED_SENSITIVITIES,
  RULE_KINDS,
  SEVERITY_RANK,
} from './modeling-core.mjs';
import { ALLOWED_CONNECTION_PREDICATES, ALLOWED_STATUSES } from '../assertions.mjs';

export const STANDARD_COLLECTIONS = Object.freeze([
  'items',
  'claims',
  'rules',
  'attributes',
  'transitions',
  'checks',
]);

export const COLLECTION_TO_TYPE = Object.freeze({
  items: 'KbItem',
  claims: 'KbClaim',
  rules: 'KbRule',
  attributes: 'KbAttribute',
  transitions: 'KbTransition',
  checks: 'KbCheck',
});

export const PROVENANCE_FIELD_ORDER = Object.freeze([
  'source',
  'locator',
  'quote_hash',
  'speaker',
  'speaker_role',
  'extracted_by',
]);

export const FIELD_SCHEMAS_BY_COLLECTION = Object.freeze({
  items: {
    integer: ['order'],
    boolean: [],
    string: [
      'id', 'kind', 'subkind', 'name', 'summary', 'surfaceKind', 'mode',
      'status', 'maturity', 'horizon', 'optionGroup', 'owner', 'actor', 'protocol', 'direction',
      'authScheme', 'autonomy', 'humanGate', 'canonicalKey', 'sensitivity', 'organization',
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
      organization: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
    },
  },
  claims: {
    integer: [],
    boolean: [],
    string: [
      'id', 'kind', 'subkind', 'headline', 'statement', 'predicate', 'status',
      'confidence', 'attestation', 'severity', 'priority', 'horizon', 'validFrom', 'validUntil', 'optionGroup',
      'decidedOn', 'reopeningCondition', 'observed', 'expected', 'sensitivity',
      'due', 'when', 'closedOn', 'ticket',
    ],
    stringArray: ['deciders', 'codeRefs', 'products', 'subjects', 'objects', 'evidence', 'owner', 'legacyIds'],
    strictRefs: {
      owner: { types: ['KbItem'], allowYaml: true, allowMarkdown: false },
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

export const FOLLOW_UP_STATUSES = new Set(['open', 'done', 'dropped']);
export const FOLLOW_UP_WHENS = new Set(['today', 'this-week', 'next-meeting', 'this-iteration', 'unspecified']);


/** Fields a kind asks for beyond its types. `apply` refuses a record without `required` or any of
 * `oneOf`, and warns about one without `expected`. */
export const KIND_NEEDS = Object.freeze({
  items: { step: { expected: ['parent'] } },
  claims: {
    decision: { expected: ['decidedOn', 'deciders'] },
    'follow-up': {
      required: ['owner', 'status', 'provenance.source', 'provenance.locator'],
      also: [
        `status (checked): ${[...FOLLOW_UP_STATUSES].join(' | ')}. A done or dropped one needs closedOn, an open one must not have it`,
        `give due (a date) or when (checked: ${[...FOLLOW_UP_WHENS].join(' | ')}), not both. when: today and this-week also need validFrom`,
        'due, closedOn and validFrom are YYYY-MM-DD',
      ],
    },
    specimen: { oneOf: ['observed', 'expected'] },
  },
  rules: {},
  attributes: {},
  transitions: {},
  checks: {},
});

/** Nothing checks these two; a test keeps them equal to the Knowledge view's lists in kinds.ts. */
export const ASSERTION_KINDS = Object.freeze(['fact', 'observation', 'need', 'decision', 'rule', 'preference', 'goal', 'principle', 'risk', 'hypothesis', 'question']);
export const ASSERTION_CONFIDENCE = Object.freeze(['validated', 'hypothesis', 'guess']);

const list = (values) => [...values].join(' | ');
// Only `checked` lists are enforced. The audits and views read the others and store anything.
const VALUES = Object.freeze({
  items: {
    kind: list(ITEM_KINDS),
    mode: 'as_is | to_be',
    status: 'any word. An option is proposed | chosen | rejected, and the decision claim links it: predicate chooses, subjects [chosen], objects [rejected]',
  },
  claims: {
    kind: list(CLAIM_KINDS),
    'predicate (checked)': `${list(CANONICAL_PREDICATES)}, or one a rule with ruleKind: modeling_convention declares`,
    severity: list(Object.keys(SEVERITY_RANK)),
    status: `any word. A question, tension or risk is open until ${list(CLOSED_STATUSES)}. A decision is in force unless ${list(INACTIVE_DECISION_STATUSES)}`,
  },
  rules: { ruleKind: list(RULE_KINDS), severity: list(Object.keys(SEVERITY_RANK)) },
  attributes: { 'keyRole of a primary key': list(PK_KEY_ROLES) },
  transitions: {},
  checks: { checkKind: list(CHECK_KINDS), evalStatus: `passing is ${list(PASSING_EVAL_STATUSES)}; failing is ${list(FAILING_EVAL_STATUSES)}; anything else counts as not run` },
});

/** One small linked model. The tests apply it, so every example here is accepted. */
export const EXAMPLES = Object.freeze({
  items: [
    { id: 'wf-intake', kind: 'workflow', name: 'Client intake', products: ['core'] },
    { id: 'step-intake-01', kind: 'step', name: 'Check the request', parent: ['wf-intake'], order: 1, actor: 'Operations', enforces: ['rule-no-silent-drop'], products: ['core'] },
    { id: 'act-sam-lee', kind: 'actor', subkind: 'person', name: 'Sam Lee' },
    { id: 'ent-request', kind: 'entity', name: 'Request', products: ['core'] },
  ],
  claims: [
    { id: 'dec-keep-failed', kind: 'decision', headline: 'Failed requests are kept for a retry', status: 'active', decidedOn: '2026-12-04', deciders: ['Sam Lee'], subjects: ['wf-intake'], provenance: { source: 'src-intake-interview', locator: 'L3-L4', speaker: 'Sam Lee' }, products: ['core'] },
    { id: 'fu-sam-sends-sample', kind: 'follow-up', headline: 'Sam sends the team a sample export', status: 'open', owner: ['act-sam-lee'], due: '2026-12-09', validFrom: '2026-12-04', subjects: ['wf-intake'], provenance: { source: 'src-intake-interview', locator: 'L5', speaker: 'Sam Lee' }, products: ['core'] },
    { id: 'ten-manual-retry', kind: 'tension', headline: 'Nobody has agreed who retries a failed request', status: 'open', severity: 'high', subjects: ['step-intake-01'], provenance: { source: 'src-intake-interview', locator: 'L6' }, products: ['core'] },
    { id: 'spec-side-sheet', kind: 'specimen', headline: 'Operations tracks retries in a side sheet', observed: 'Retries are typed into a spreadsheet', expected: 'Failed requests are kept and retried', predicate: 'violates', subjects: ['step-intake-01'], objects: ['rule-no-silent-drop'], provenance: { source: 'src-intake-interview', locator: 'L7' }, products: ['core'] },
  ],
  rules: [{ id: 'rule-no-silent-drop', ruleKind: 'invariant', title: 'No failed request is lost', severity: 'high', condition: 'A request fails', action: 'Keep it and raise an alert', appliesTo: ['wf-intake'], products: ['core'] }],
  attributes: [{ id: 'attr-request-id', name: 'request_id', dataType: 'uuid', keyRole: 'pk', nullable: false, owner: ['ent-request'], products: ['core'] }],
  transitions: [{ id: 'tr-request-fails', transitionKind: 'state_transition', name: 'A request fails', behavior: ['wf-intake'], enforces: ['rule-no-silent-drop'], products: ['core'] }],
  checks: [{ id: 'chk-kept', checkKind: 'integration_test', title: 'A failed request is kept', evalStatus: 'pending', subjects: ['wf-intake'], verifies: ['rule-no-silent-drop'], products: ['core'] }],
});

const SOURCE_EXAMPLE = `---
id: src-intake-interview
name: "Intake interview"
headline: "Operations describes how failed requests are handled"
kind: interview
sourceDate: "2026-12-04"
locator_scheme: line
path: sources/_raw/intake.md
products: [core]
---
One paragraph on what the source holds. The original words stay in sources/_raw/.`;

export const ASSERTION_EXAMPLE = `---
id: a-failed-requests-kept
headline: "Failed requests are kept for a retry"
kind: decision
confidence: validated
status: active
validFrom: "2026-12-04"
createdAt: "2026-12-04T15:00:00Z"
updatedAt: "2026-12-04T15:00:00Z"
products: [core]
sensitivity: internal
provenance:
  source: src-intake-interview
  locator: L3-L4
  speaker: Sam Lee
  quote_hash: "sha256:..."
connections:
  supersedes: [a-failed-requests-dropped]
---
The team keeps every failed request and retries it. [[concepts/request]]`;

/** The keys a type's notes or records are written with, and the name a query uses where it differs. */
export function authoredKeys(type) {
  const dir = new URL('../../ontology/', import.meta.url);
  const sdl = ['modeling', 'assertions', 'sources-concepts'].map((name) => readFileSync(new URL(`${name}.graphql`, dir), 'utf8').replace(/"""[\s\S]*?"""/g, '')).join('\n');
  const body = new RegExp(`^type ${type} [\\s\\S]*?\\{\\n([\\s\\S]*?)^\\}`, 'm').exec(sdl)[1];
  const keys = new Map();
  for (const [, field, args] of body.matchAll(/^ {2}(\w+): .*?@field\(((?:source|sources|path): .*?)\)/gm)) {
    const [key, ...older] = [...args.matchAll(/"([^"]+)"/g)].map(([, name]) => name);
    keys.set(key, { fields: [...(keys.get(key)?.fields ?? []), field], older });
  }
  return keys;
}

const camel = (key) => key.replace(/[._-](\w)/g, (_, letter) => letter.toUpperCase());

/** Query names that the rule in the first lines of `schemaText` does not already give. */
const renamed = (type) => {
  const names = [...authoredKeys(type)]
    .filter(([key]) => key !== 'id' && !key.startsWith('connections.'))
    // A link's own name gives the records it resolves to, and its IDs follow the rule unless the plural differs.
    .map(([key, { fields, older }]) => [key, { older, fields: fields.includes(camel(key)) ? fields.filter((field) => ![camel(key), `${camel(key)}Ids`].includes(field)) : fields }])
    .filter(([, { fields }]) => fields.length)
    .map(([key, { fields, older }]) => `${[key, ...older].join(' or ')} -> ${fields.join(', ')}`);
  return names.length ? [`queried as: ${names.join('; ')}`] : [];
};

/** `toYaml` is the serializer `apply` writes with. */
export function schemaText(toYaml) {
  const out = [
    'This covers the YAML records and, at the end, Source, Concept and Assertion notes.',
    'YAML records live in model/<topic>.yaml or products/<slug>/model/<topic>.yaml. Write them with',
    '`kb-graph.mjs apply --file <that path> --input <file.json>`. The JSON has the shape of the examples: { "claims": [{ "id": ... }] }.',
    'apply replaces the whole record that has the same id, so send every field you want to keep.',
    'Every record needs an id that is unique in the KB. The other fields are optional, except where a kind below needs one.',
    '[] is a list. A link must name something that exists: a record id, or a note by its file name or id.',
    'Lists marked (checked) are the only values accepted. The others are the values the audits and views know.',
    'In queries id is kbId, extracted_by is extractedBy, provenance.source is provenanceSource, and a link such as parent also has parentIds.',
    `products holds product slugs, or "*" for all. Clients never see sensitivity ${list(RESTRICTED_SENSITIVITIES)}.`,
  ];
  for (const [collection, fields] of Object.entries(FIELD_SCHEMAS_BY_COLLECTION)) {
    const plain = (names) => names.filter((name) => name !== 'id' && !Object.hasOwn(fields.strictRefs, name));
    const links = new Map();
    for (const [name, { types }] of Object.entries(fields.strictRefs)) {
      const target = types?.join(' or ') ?? 'any record or note';
      links.set(target, [...(links.get(target) ?? []), fields.stringArray.includes(name) ? `${name}[]` : name]);
    }
    out.push('', `## ${collection} (${COLLECTION_TO_TYPE[collection]})`,
      `text: ${plain(fields.string).join(', ')}`,
      ...['integer', 'boolean'].filter((kind) => fields[kind].length).map((kind) => `${kind}: ${fields[kind].join(', ')}`),
      `lists: ${plain(fields.stringArray).map((name) => `${name}[]`).join(', ')}`,
      ...[...links].map(([target, names]) => `links to ${target}: ${names.join(', ')}`),
      ...(collection === 'claims' ? [`provenance: { ${PROVENANCE_FIELD_ORDER.join(', ')} }. apply fills in quote_hash`] : []),
      ...Object.entries(VALUES[collection]).map(([name, values]) => `${name}: ${values}`));
    for (const [kind, { required, oneOf, expected, also = [] }] of Object.entries(KIND_NEEDS[collection])) {
      const needs = [required && `needs ${required.join(', ')}`, oneOf && `needs ${oneOf.join(' or ')}`, expected && `should have ${expected.join(' and ')}, or apply warns`];
      out.push(`kind ${kind} ${needs.filter(Boolean).join('; ')}`, ...also.map((line) => `  ${line}`));
    }
    out.push(...renamed(COLLECTION_TO_TYPE[collection]), toYaml({ [collection]: EXAMPLES[collection] }).trimEnd());
  }
  for (const type of ['Source', 'Concept', 'Assertion']) {
    out.push('', `## ${type} (a note under ${type.toLowerCase()}s/)`,
      `frontmatter: ${[...authoredKeys(type).keys()].filter((key) => !key.startsWith('connections.')).join(', ')}`, ...renamed(type));
    if (type === 'Source') out.push('kind (any word; the views group these): meeting, interview, workshop, call, transcript | doc, notes, memo, report, spec, email | deck, slides', SOURCE_EXAMPLE);
    if (type === 'Assertion') {
      out.push(`kind: ${list(ASSERTION_KINDS)}`, `confidence: ${list(ASSERTION_CONFIDENCE)}`, `status (checked by assertions.mjs): ${list(ALLOWED_STATUSES)}`,
        `connections (checked by assertions.mjs; supports is queried as frontmatterSupports): ${list(ALLOWED_CONNECTION_PREDICATES)}`, ASSERTION_EXAMPLE);
    }
  }
  return `${out.join('\n')}\n`;
}
