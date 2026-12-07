package init

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/actiondef"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestKbModelingCombinedSixStartersCompile(t *testing.T) {
	root := machineRunRepo(t)
	_, err := Apply(RunOptions{
		Dir:      root,
		Workflow: "complex-domain",
		Addons:   "action-items,compounding,kb",
		Search:   "off",
	})
	require.NoError(t, err)
	for _, starter := range []string{"core", "agentic-engineering", "complex-domain", "action-items", "compounding", "kb"} {
		require.DirExists(t, filepath.Join(root, ".rhizome", "modules", starter), "expected starter %s to be installed", starter)
	}

	compiled, err := schema.LoadSchema(root)
	require.NoError(t, err)

	executable, err := ontologyquery.BuildExecutableSchema(compiled)
	require.NoError(t, err)

	require.NotNil(t, executable.Schema.Query.Fields.ForName("kbEvidence"), "Query.kbEvidence must remain available")
	for _, rootField := range []string{"kbItem", "kbClaim", "kbRule", "kbAttribute", "kbTransition", "kbCheck"} {
		require.NotNil(t, executable.Schema.Query.Fields.ForName(rootField), "missing YAML RECORD query root %s", rootField)
		require.Contains(t, executable.RootTypes, rootField)
	}

	for _, ifaceName := range []string{"KbEndpoint", "KbEvidence", "KbGraphRecord"} {
		iface := compiled.Interfaces[ifaceName]
		require.NotNil(t, iface, "missing interface %s", ifaceName)
		require.Nil(t, schema.TitleField(iface.Fields), "interface %s must not carry @display(role: TITLE)", ifaceName)
	}
}

func TestKbModelingFourArchetypeFixture(t *testing.T) {
	root := installStandaloneKbVault(t)

	// Markdown spine notes.
	writeTestFile(t, root, "sources/intake-interview.md", `---
id: s-intake-01
name: Intake Interview
headline: Finance intake interview
products:
  - core
---
# Intake Interview

Finance reported that failed intake records are occasionally dropped without an alert.
`)
	writeTestFile(t, root, "assertions/legacy-claim.md", `---
id: a-legacy-01
headline: Intake failures are retried manually each Friday
status: active
products:
  - core
---
# Legacy Claim

Operations manually reconciles failed intake batches every Friday afternoon.
`)
	writeTestFile(t, root, "concepts/customer.md", `---
id: cpt-customer
name: Customer
headline: Canonical customer entity
products:
  - core
---
# Customer

A customer account participating in billing and order fulfillment.
`)
	writeTestFile(t, root, "concepts/order.md", `---
id: cpt-order
name: Order
headline: Canonical order entity
products:
  - core
---
# Order

A purchase order owned by a customer.
`)
	writeTestFile(t, root, "artifacts/walkthrough.md", `---
id: art-walkthrough
name: Architecture Walkthrough
headline: Cross-surface walkthrough notes
products:
  - core
---
# Architecture Walkthrough

Summary of intake, migration, and MCP verification discussions.
`)

	// Archetype 1: CSS Phase 2 (workflow, ordered steps, hard rule, cross-layer violating claim with provenance).
	writeTestFile(t, root, "model/css-phase2.yaml", `items:
  - id: wf-intake
    kind: workflow
    name: Client Intake Workflow
    mode: as_is
    products: [core]
  - id: F01
    kind: step
    name: Receive intake submission
    parent: [wf-intake]
    order: 1
    products: [core]
  - id: F06
    kind: step
    name: Route failed intake record
    parent: [wf-intake]
    order: 6
    products: [core]

rules:
  - id: FIN-R01
    ruleKind: invariant
    title: No silent drop of failed intakes
    severity: hard
    condition: Intake validation or routing fails
    action: Persist dead-letter record and emit alert
    appliesToSurfaceKinds: [web_ui, mcp_server]
    appliesTo: [wf-intake, F06]
    products: [core]

claims:
  - id: clm-intake-gap
    kind: relation
    headline: Step F06 silently drops malformed intake records
    statement: Step F06 discards failed intake submissions without writing a dead-letter entry.
    predicate: violates
    status: active
    confidence: high
    attestation: direct
    subjects: [F06]
    objects: [FIN-R01]
    evidence: [intake-interview]
    provenance:
      source: intake-interview
      locator: L1-L4
      quote_hash: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
      speaker: Finance Lead
      speaker_role: stakeholder
    products: [core]
`)

	// Archetype 2: SalesBridge (options, hypothesis, competes_with relation, tension, claim disputing a claim + legacy Assertion).
	writeTestFile(t, root, "model/salesbridge.yaml", `items:
  - id: opt-unified
    kind: option
    name: Unified CRM
    optionGroup: crm-unification
    status: proposed
    products: [core]
  - id: opt-federated
    kind: option
    name: Federated CRM
    status: proposed
    products: [core]

claims:
  - id: clm-hyp-unified
    kind: hypothesis
    headline: Unified CRM eliminates duplicate customer records
    optionGroup: crm-unification
    validFrom: "2026-03-01"
    validUntil: "2026-12-31"
    status: open
    confidence: medium
    subjects: [opt-unified]
    objects: [opt-federated]
    evidence: [intake-interview]
    products: [core]
  - id: clm-compete
    kind: relation
    headline: Unified and Federated CRM options are mutually exclusive
    predicate: competes_with
    subjects: [opt-unified]
    objects: [opt-federated]
    products: [core]
  - id: clm-tension
    kind: tension
    headline: Unified migration schedule conflicts with Q3 release
    severity: high
    subjects: [opt-unified, customer]
    objects: [opt-federated]
    products: [core]
  - id: clm-dispute
    kind: relation
    headline: Legacy manual Friday retry challenges the silent-drop claim
    predicate: challenges
    status: active
    subjects: [legacy-claim]
    objects: [clm-intake-gap]
    evidence: [legacy-claim, walkthrough]
    products: [core]
`)

	// Archetype 3: Data Migration (components, logical attribute with Concept owner & FK, specimen claim, reconciliation check).
	writeTestFile(t, root, "model/data-migration.yaml", `items:
  - id: comp-legacy-erp
    kind: component
    name: Legacy ERP
    surfaceKind: legacy_system
    products: [core]
  - id: comp-target-db
    kind: component
    name: Target Cloud DB
    surfaceKind: database
    products: [core]

attributes:
  - id: attr-order-customer-id
    name: customer_id
    summary: Foreign key from Order to Customer
    dataType: uuid
    cardinality: many_to_one
    keyRole: foreign_key
    nullable: false
    sourceSystems: [comp-legacy-erp]
    sourceColumns: ["ERP_ORD.CUST_NO"]
    owner: [order]
    referencesEntity: [customer]
    products: [core]

claims:
  - id: clm-specimen-orphan
    kind: specimen
    headline: Sample export contains orphan ERP_ORD.CUST_NO keys
    observed: 14 orphan CUST_NO rows in staging snapshot
    expected: 0 orphan customer keys
    subjects: [attr-order-customer-id, comp-legacy-erp]
    objects: [comp-target-db]
    evidence: [intake-interview]
    products: [core]

checks:
  - id: chk-reconcile
    checkKind: reconciliation
    title: Order-to-Customer FK reconciliation
    method: SQL anti-join count
    targetBar: "0 orphan rows"
    observed: "0 orphan rows after backfill"
    evalStatus: passing
    subjects: [comp-target-db, attr-order-customer-id]
    verifies: [FIN-R01]
    evidence: [intake-interview]
    products: [core]
`)

	// Archetype 4: MCP + TLA+ (MCP server, behavior, states/events, transition, TLA+ proof check).
	writeTestFile(t, root, "model/mcp-tla.yaml", `items:
  - id: comp-mcp
    kind: component
    name: Order MCP Server
    surfaceKind: mcp_server
    enforces: [FIN-R01]
    concept: [order]
    products: [core]
  - id: beh-order-fsm
    kind: behavior
    name: Order Approval State Machine
    formalSpecRefs: ["specs/Order.tla"]
    products: [core]
  - id: st-pending
    kind: state
    name: Pending
    parent: [beh-order-fsm]
    products: [core]
  - id: st-approved
    kind: state
    name: Approved
    parent: [beh-order-fsm]
    products: [core]
  - id: ev-approve
    kind: event
    name: ApproveOrder
    parent: [beh-order-fsm]
    products: [core]

transitions:
  - id: tr-approve
    transitionKind: state_transition
    name: Approve pending order
    guard: order.status == Pending && !intakeFailed
    effect: order.status = Approved
    behavior: [beh-order-fsm]
    fromState: [st-pending]
    event: [ev-approve]
    toState: [st-approved]
    handledBy: [comp-mcp]
    enforces: [FIN-R01]
    products: [core]

checks:
  - id: chk-tla
    checkKind: tla_proof
    title: Order FSM TLA+ invariant proof
    method: TLC model check
    evalStatus: passing
    verifiedCommit: abc1234
    formalSpecRef: "specs/Order.tla#InvNoSilentDrop"
    codeRefs: ["specs/Order.tla"]
    subjects: [beh-order-fsm, comp-mcp]
    verifies: [FIN-R01]
    products: [core]
`)

	vault := obsidian.VaultDefinition{
		Name:     "modeling-4-archetypes",
		Root:     root,
		Path:     root,
		Includes: []string{"**/*.md", "model/**/*.yaml", ".kb/curation/_conflicts.md"},
		Links:    obsidian.LinkTypeBoth,
	}
	metadata := testkit.NoteMetadataIndexer(t)
	runtime, cleanup, err := ontologytest.Open(context.Background(), metadata, vault, &obsidian.Note{})
	require.NoError(t, err)
	defer cleanup()
	require.True(t, runtime.Ready)

	executable, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)
	formats, err := metadata.FormatRuntime()
	require.NoError(t, err)
	deps := ontologyquery.Deps{VaultDef: vault, NoteReader: &obsidian.Note{}, NoteFormats: formats, Store: runtime.Store}

	execQuery := func(t *testing.T, q string) map[string]any {
		t.Helper()
		prepared, errs := ontologyquery.Prepare(executable, q)
		require.Empty(t, errs, "prepare errors for query:\n%s", q)
		result := ontologyquery.ExecutePrepared(context.Background(), deps, runtime.Schema, executable, prepared)
		require.Empty(t, result.Errors, "execution errors for query:\n%s", q)
		return result.Data
	}

	t.Run("polymorphic KbClaim resolves YAML RECORDs and Markdown spine notes in one query", func(t *testing.T) {
		data := execQuery(t, `{
			gap: kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-intake-gap" }]) {
				kbId
				predicate
				passageLocator
				provenanceSource
				provenanceQuoteHash
				subjectIds
				objectIds
				evidenceIds
				subjects {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
				objects {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
				evidence {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
			}
			dispute: kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-dispute" }]) {
				kbId
				predicate
				subjects {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
				objects {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
				evidence {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { ref notePath } }
				}
			}
		}`)

		gapRows := aoRows(data["gap"])
		require.Len(t, gapRows, 1)
		gap := gapRows[0]
		require.Equal(t, "violates", gap["predicate"])
		require.Equal(t, "L1-L4", gap["passageLocator"])
		require.Equal(t, "intake-interview", gap["provenanceSource"])
		require.Contains(t, gap["provenanceQuoteHash"], "sha256:")
		require.Equal(t, []string{"F06"}, aoStrings(gap["subjectIds"]))
		require.Equal(t, []string{"FIN-R01"}, aoStrings(gap["objectIds"]))
		require.Equal(t, []string{"intake-interview"}, aoStrings(gap["evidenceIds"]))

		gapSubjects := aoRows(gap["subjects"])
		require.Len(t, gapSubjects, 1)
		require.Equal(t, "KbItem", gapSubjects[0]["__typename"])
		require.Equal(t, "F06", gapSubjects[0]["kbId"])
		require.Equal(t, "model/css-phase2.yaml", aoMap(gapSubjects[0]["ref"])["notePath"])

		gapObjects := aoRows(gap["objects"])
		require.Len(t, gapObjects, 1)
		require.Equal(t, "KbRule", gapObjects[0]["__typename"])
		require.Equal(t, "FIN-R01", gapObjects[0]["kbId"])
		require.Equal(t, "No silent drop of failed intakes", gapObjects[0]["title"])

		gapEvidence := aoRows(gap["evidence"])
		require.Len(t, gapEvidence, 1)
		require.Equal(t, "Source", gapEvidence[0]["__typename"])
		require.Equal(t, "s-intake-01", gapEvidence[0]["kbId"])
		require.Equal(t, "sources/intake-interview.md", aoMap(gapEvidence[0]["ref"])["notePath"])

		// Second KbClaim disputing the first KbClaim AND citing a legacy Markdown Assertion + Artifact.
		disputeRows := aoRows(data["dispute"])
		require.Len(t, disputeRows, 1)
		dispute := disputeRows[0]
		require.Equal(t, "challenges", dispute["predicate"])

		disputeSubjects := aoRows(dispute["subjects"])
		require.Len(t, disputeSubjects, 1)
		require.Equal(t, "Assertion", disputeSubjects[0]["__typename"])
		require.Equal(t, "a-legacy-01", disputeSubjects[0]["kbId"])
		require.Equal(t, "assertions/legacy-claim.md", aoMap(disputeSubjects[0]["ref"])["notePath"])

		disputeObjects := aoRows(dispute["objects"])
		require.Len(t, disputeObjects, 1)
		require.Equal(t, "KbClaim", disputeObjects[0]["__typename"])
		require.Equal(t, "clm-intake-gap", disputeObjects[0]["kbId"])

		disputeEvidence := aoRows(dispute["evidence"])
		require.Len(t, disputeEvidence, 2)
		evidenceTypes := map[string]string{}
		for _, row := range disputeEvidence {
			evidenceTypes[aoString(row["__typename"])] = aoString(row["kbId"])
		}
		require.Equal(t, map[string]string{
			"Assertion": "a-legacy-01",
			"Artifact":  "art-walkthrough",
		}, evidenceTypes)
	})

	t.Run("KbAttribute resolves Markdown Concept owner and FK referencesEntity", func(t *testing.T) {
		data := execQuery(t, `{
			kbAttribute(filters: [{ field: "kbId", op: eq, value: "attr-order-customer-id" }]) {
				kbId
				name
				sourceColumns
				ownerIds
				referencesEntityIds
				owner {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { notePath } }
				}
				referencesEntity {
					__typename
					... on KbEndpoint { kbId }
					... on Node { title ref { notePath } }
				}
			}
		}`)

		rows := aoRows(data["kbAttribute"])
		require.Len(t, rows, 1)
		attr := rows[0]
		require.Equal(t, []string{"ERP_ORD.CUST_NO"}, aoStrings(attr["sourceColumns"]))
		require.Equal(t, []string{"order"}, aoStrings(attr["ownerIds"]))
		require.Equal(t, []string{"customer"}, aoStrings(attr["referencesEntityIds"]))

		owners := aoRows(attr["owner"])
		require.Len(t, owners, 1)
		require.Equal(t, "Concept", owners[0]["__typename"])
		require.Equal(t, "cpt-order", owners[0]["kbId"])
		require.Equal(t, "concepts/order.md", aoMap(owners[0]["ref"])["notePath"])

		refs := aoRows(attr["referencesEntity"])
		require.Len(t, refs, 1)
		require.Equal(t, "Concept", refs[0]["__typename"])
		require.Equal(t, "cpt-customer", refs[0]["kbId"])
		require.Equal(t, "concepts/customer.md", aoMap(refs[0]["ref"])["notePath"])
	})

	t.Run("MCP and TLA+ items transitions and checks resolve cleanly", func(t *testing.T) {
		data := execQuery(t, `{
			kbItem(filters: [{ field: "kbId", op: eq, value: "comp-mcp" }]) {
				kbId
				surfaceKind
				enforces { kbId title }
				concept { kbId path }
			}
			kbTransition(filters: [{ field: "kbId", op: eq, value: "tr-approve" }]) {
				kbId
				behavior { kbId }
				fromState { ... on KbEndpoint { kbId } }
				event { ... on KbEndpoint { kbId } }
				toState { ... on KbEndpoint { kbId } }
				handledBy { ... on KbEndpoint { kbId } }
				enforces { kbId }
			}
			kbCheck(filters: [{ field: "checkKind", op: eq, value: "tla_proof" }]) {
				kbId
				title
				codeRefs
				verifies { __typename ... on KbEndpoint { kbId } }
			}
		}`)

		mcp := aoRows(data["kbItem"])[0]
		require.Equal(t, "mcp_server", mcp["surfaceKind"])
		require.Equal(t, "FIN-R01", aoRows(mcp["enforces"])[0]["kbId"])
		require.Equal(t, "cpt-order", aoRows(mcp["concept"])[0]["kbId"])

		tr := aoRows(data["kbTransition"])[0]
		require.Equal(t, "beh-order-fsm", aoRows(tr["behavior"])[0]["kbId"])
		require.Equal(t, "st-pending", aoRows(tr["fromState"])[0]["kbId"])
		require.Equal(t, "ev-approve", aoRows(tr["event"])[0]["kbId"])
		require.Equal(t, "st-approved", aoRows(tr["toState"])[0]["kbId"])
		require.Equal(t, "comp-mcp", aoRows(tr["handledBy"])[0]["kbId"])
		require.Equal(t, "FIN-R01", aoRows(tr["enforces"])[0]["kbId"])

		chk := aoRows(data["kbCheck"])[0]
		require.Equal(t, "chk-tla", chk["kbId"])
		require.Equal(t, "Order FSM TLA+ invariant proof", chk["title"])
		require.Equal(t, []string{"specs/Order.tla"}, aoStrings(chk["codeRefs"]))
		require.Equal(t, "KbRule", aoRows(chk["verifies"])[0]["__typename"])
		require.Equal(t, "FIN-R01", aoRows(chk["verifies"])[0]["kbId"])
	})

	t.Run("neighborhood on YAML KbClaim returns authored edges to both YAML and Markdown endpoints", func(t *testing.T) {
		data := execQuery(t, `{
			kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-intake-gap" }]) {
				kbId
				neighborhood(direction: BOTH, first: 50) {
					truncated
					nodes {
						__typename
						... on KbEndpoint { kbId }
						... on Node { ref { notePath } }
					}
					edges {
						direction
						relation
						source { notePath typeName }
						target { notePath typeName }
					}
				}
			}
		}`)

		neighborhood := aoMap(aoRows(data["kbClaim"])[0]["neighborhood"])
		require.Equal(t, false, neighborhood["truncated"])

		gotNodes := map[string]string{}
		for _, node := range aoRows(neighborhood["nodes"]) {
			gotNodes[aoString(node["kbId"])] = aoString(node["__typename"])
		}
		require.Equal(t, "KbItem", gotNodes["F06"], "outbound YAML KbItem subject")
		require.Equal(t, "KbRule", gotNodes["FIN-R01"], "outbound YAML KbRule object")
		require.Equal(t, "Source", gotNodes["s-intake-01"], "outbound Markdown Source evidence")
		require.Equal(t, "KbClaim", gotNodes["clm-dispute"], "inbound disputing YAML KbClaim")

		gotRelations := map[string]bool{}
		for _, edge := range aoRows(neighborhood["edges"]) {
			gotRelations[aoString(edge["direction"])+":"+aoString(edge["relation"])] = true
		}
		require.True(t, gotRelations["OUTBOUND:subjects"], "missing outbound subjects edge: %+v", gotRelations)
		require.True(t, gotRelations["OUTBOUND:objects"], "missing outbound objects edge: %+v", gotRelations)
		require.True(t, gotRelations["OUTBOUND:evidence"], "missing outbound evidence edge: %+v", gotRelations)
		require.True(t, gotRelations["INBOUND:objects"], "missing inbound disputing objects edge: %+v", gotRelations)
	})

	t.Run("kb-hypothesis-lineage returns optionGroup KbItems and validFrom/validUntil KbClaims", func(t *testing.T) {
		recipes, loadIssues := queryrecipe.LoadPath(filepath.Join(root, ".rhizome", "modules", "kb", "recipes", "kb-modeling.yaml"))
		require.Empty(t, loadIssues)
		var lineage queryrecipe.Recipe
		found := false
		for _, r := range recipes {
			if r.ID == "kb-hypothesis-lineage" {
				lineage = r
				found = true
				break
			}
		}
		require.True(t, found, "kb-hypothesis-lineage recipe must exist")
		compiled, compileIssues := queryrecipe.Compile(lineage, executable, map[string]string{"group": "crm-unification"})
		require.Empty(t, compileIssues)
		res := ontologyquery.ExecutePrepared(context.Background(), deps, runtime.Schema, executable, compiled.Prepared)
		require.Empty(t, res.Errors)

		options := aoRows(res.Data["options"])
		require.Len(t, options, 1)
		require.Equal(t, "opt-unified", aoString(options[0]["kbId"]))
		require.Equal(t, "crm-unification", aoString(options[0]["optionGroup"]))

		claims := aoRows(res.Data["kbClaim"])
		require.Len(t, claims, 1)
		require.Equal(t, "clm-hyp-unified", aoString(claims[0]["kbId"]))
		require.Equal(t, "crm-unification", aoString(claims[0]["optionGroup"]))
		require.Equal(t, "2026-03-01", aoString(claims[0]["validFrom"]))
		require.Equal(t, "2026-12-31", aoString(claims[0]["validUntil"]))
		// Legacy options without optionGroup on KbItem still hydrate via ... on KbItem in objects/subjects.
		claimObjects := aoRows(claims[0]["objects"])
		require.Len(t, claimObjects, 1)
		require.Equal(t, "opt-federated", aoString(claimObjects[0]["kbId"]))
		require.Equal(t, "option", aoString(claimObjects[0]["kind"]))
		require.Equal(t, "Federated CRM", aoString(claimObjects[0]["name"]))
		require.Equal(t, "proposed", aoString(claimObjects[0]["status"]))
	})

	t.Run("INVARIANT_COVERAGE_QUERY from modeling.ts compiles and executes cleanly against the 4-archetype fixture", func(t *testing.T) {
		query := loadInvariantCoverageQuery(t)
		data := execQuery(t, query)

		rules := aoRows(data["kbRule"])
		require.NotEmpty(t, rules)
		require.Equal(t, "FIN-R01", rules[0]["kbId"])

		components := aoRows(data["components"])
		require.NotEmpty(t, components)
		componentIDs := make([]string, 0, len(components))
		for _, c := range components {
			componentIDs = append(componentIDs, aoString(c["kbId"]))
		}
		require.Contains(t, componentIDs, "comp-mcp")
		require.Contains(t, componentIDs, "comp-target-db")

		transitions := aoRows(data["kbTransition"])
		require.NotEmpty(t, transitions)
		require.Equal(t, "tr-approve", transitions[0]["kbId"])

		checks := aoRows(data["kbCheck"])
		require.NotEmpty(t, checks)
		checkIDs := make([]string, 0, len(checks))
		for _, chk := range checks {
			checkIDs = append(checkIDs, aoString(chk["kbId"]))
		}
		require.Contains(t, checkIDs, "chk-reconcile")
		require.Contains(t, checkIDs, "chk-tla")

		claims := aoRows(data["kbClaim"])
		require.NotEmpty(t, claims)
		claimIDs := make([]string, 0, len(claims))
		for _, clm := range claims {
			claimIDs = append(claimIDs, aoString(clm["kbId"]))
		}
		require.Contains(t, claimIDs, "clm-intake-gap")
	})

	t.Run("Batch 1-Go localGraph and embedded text search work live on the 4-archetype fixture", func(t *testing.T) {
		lgData := execQuery(t, `{
			kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-intake-gap" }]) {
				kbId
				title
				localGraph {
					nodes { id nodeKind typeName notePath title }
					edges { source target kind relation }
				}
			}
		}`)
		claims := aoRows(lgData["kbClaim"])
		require.Len(t, claims, 1)
		claimTitle := aoString(claims[0]["title"])
		lg := aoMap(claims[0]["localGraph"])

		nodesByID := map[string]map[string]any{}
		var claimGraphID string
		for _, n := range aoRows(lg["nodes"]) {
			id := aoString(n["id"])
			nodesByID[id] = n
			if aoString(n["typeName"]) == "KbClaim" && aoString(n["title"]) == claimTitle {
				claimGraphID = id
			}
		}
		require.NotEmpty(t, claimGraphID, "localGraph must contain the center clm-intake-gap node")
		outboundRelations := map[string]map[string]any{}
		inboundRelations := map[string]map[string]any{}
		for _, edge := range aoRows(lg["edges"]) {
			if aoString(edge["kind"]) != "ontology" {
				continue
			}
			src := aoString(edge["source"])
			dst := aoString(edge["target"])
			rel := aoString(edge["relation"])
			if src == claimGraphID {
				outboundRelations[rel] = nodesByID[dst]
			} else if dst == claimGraphID {
				inboundRelations[rel] = nodesByID[src]
			}
		}
		require.Contains(t, outboundRelations, "subjects", "localGraph must include outbound subjects @references edge")
		require.Equal(t, "KbItem", aoString(outboundRelations["subjects"]["typeName"]))
		require.Contains(t, outboundRelations, "objects", "localGraph must include outbound objects @references edge")
		require.Equal(t, "KbRule", aoString(outboundRelations["objects"]["typeName"]))
		require.Contains(t, outboundRelations, "evidence", "localGraph must include outbound evidence @references edge")
		require.Equal(t, "Source", aoString(outboundRelations["evidence"]["typeName"]))
		require.Equal(t, "sources/intake-interview.md", aoString(outboundRelations["evidence"]["notePath"]))
		require.Contains(t, inboundRelations, "objects", "localGraph must include inbound disputing objects @references edge")
		require.Equal(t, "KbClaim", aoString(inboundRelations["objects"]["typeName"]))

		textData := execQuery(t, `{
			exact: kbClaim(text: "malformed intake", first: 10) {
				kbId
				headline
			}
			broad: kbClaim(text: "orphan", first: 10) {
				kbId
				headline
			}
		}`)
		exactHits := aoRows(textData["exact"])
		require.NotEmpty(t, exactHits, "kbClaim(text:) must return ranked hits for malformed intake")
		require.Equal(t, "clm-intake-gap", aoString(exactHits[0]["kbId"]))

		broadHits := aoRows(textData["broad"])
		require.NotEmpty(t, broadHits, "kbClaim(text:) must return ranked hits for orphan")
		require.Equal(t, "clm-specimen-orphan", aoString(broadHits[0]["kbId"]))
	})

	t.Run("ontology validation passes on valid fixture and catches record_reference_unresolved on dangling target", func(t *testing.T) {
		validRes, _, err := validate.RunSuiteOncePrepared(context.Background(), validate.ScanOptions{
			Checks:    []string{validate.CheckOntology},
			MaxIssues: 100,
			RunContext: &validate.RunContext{
				VaultDef:     vault,
				VaultPath:    root,
				NoteReader:   &obsidian.Note{},
				NoteMetadata: metadata,
				MaxIssues:    100,
			},
		}, runtime, nil)
		require.NoError(t, err)
		require.True(t, validRes.OK, "valid 4-archetype fixture should pass ontology validation: %+v", validRes.Checks)
		require.Zero(t, validRes.IssueCount)

		// Add a broken KbClaim referencing a nonexistent target ID.
		writeTestFile(t, root, "model/broken.yaml", `claims:
  - id: clm-dangling
    kind: relation
    headline: Broken reference
    predicate: violates
    subjects: [nonexistent-target-999]
    objects: [FIN-R01]
`)
		brokenRuntime, brokenCleanup, err := ontologytest.Open(context.Background(), metadata, vault, &obsidian.Note{})
		require.NoError(t, err)
		defer brokenCleanup()

		brokenRes, _, err := validate.RunSuiteOncePrepared(context.Background(), validate.ScanOptions{
			Checks:    []string{validate.CheckOntology},
			MaxIssues: 100,
			RunContext: &validate.RunContext{
				VaultDef:     vault,
				VaultPath:    root,
				NoteReader:   &obsidian.Note{},
				NoteMetadata: metadata,
				MaxIssues:    100,
			},
		}, brokenRuntime, nil)
		require.NoError(t, err)
		require.False(t, brokenRes.OK, "dangling strict reference must fail ontology validation")
		require.Len(t, brokenRes.Checks, 1)

		foundUnresolved := false
		for _, issue := range brokenRes.Checks[0].Issues {
			if issue.Code == "record_reference_unresolved" && issue.Path == "model/broken.yaml" {
				foundUnresolved = true
				break
			}
		}
		require.True(t, foundUnresolved, "expected record_reference_unresolved issue on model/broken.yaml, got: %+v", brokenRes.Checks[0].Issues)
	})
}

func TestKbModelingTier2ProjectLocalExtension(t *testing.T) {
	root := installStandaloneKbVault(t)

	writeTestFile(t, root, ".rhizome/ontology/project.graphql", `type MigrationTable implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "migrationTables[]"
    key: {field: "id"}
    title: ["name", "id"]
    space: "kb"
    logicalKind: "migration_table"
  )
  @display(group: "Knowledge Base", singular: "Migration table", plural: "Migration tables", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  name: String @field(path: "name")
  sourceSystem: String @field(path: "sourceSystem")
}
`)

	writeTestFile(t, root, "sources/intake-interview.md", `---
id: s-intake-01
name: Intake Interview
headline: Migration scope interview
---
# Intake Interview

Legacy ERP orders live in ERP_ORDERS.
`)
	writeTestFile(t, root, "model/migration.yaml", `migrationTables:
  - id: tbl-legacy-orders
    name: Legacy ERP Orders
    sourceSystem: ERP-v2

claims:
  - id: clm-maps-table
    kind: relation
    headline: Intake interview documents Legacy ERP Orders table
    predicate: maps_to
    subjects: [intake-interview]
    objects: [tbl-legacy-orders]
`)

	compiled, err := schema.LoadSchema(root)
	require.NoError(t, err)

	tree := viewconfig.DisplayTree(compiled)
	require.Contains(t, tree.Roots["Knowledge Base"], "KbEndpoint")
	require.Contains(t, tree.Children("KbEndpoint"), "KbGraphRecord")
	require.Contains(t, tree.Children("KbGraphRecord"), "MigrationTable")

	vault := obsidian.VaultDefinition{
		Name:     "tier2-extension",
		Root:     root,
		Path:     root,
		Includes: []string{"**/*.md", "model/**/*.yaml"},
		Links:    obsidian.LinkTypeBoth,
	}
	metadata := testkit.NoteMetadataIndexer(t)
	runtime, cleanup, err := ontologytest.Open(context.Background(), metadata, vault, &obsidian.Note{})
	require.NoError(t, err)
	defer cleanup()
	require.True(t, runtime.Ready)

	executable, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)
	formats, err := metadata.FormatRuntime()
	require.NoError(t, err)
	deps := ontologyquery.Deps{VaultDef: vault, NoteReader: &obsidian.Note{}, NoteFormats: formats, Store: runtime.Store}

	prepared, errs := ontologyquery.Prepare(executable, `{
		kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-maps-table" }]) {
			kbId
			predicate
			subjects {
				__typename
				... on KbEndpoint { kbId }
			}
			objects {
				__typename
				... on KbEndpoint { kbId }
				... on Node { title }
				... on MigrationTable { name sourceSystem }
			}
		}
	}`)
	require.Empty(t, errs)

	result := ontologyquery.ExecutePrepared(context.Background(), deps, runtime.Schema, executable, prepared)
	require.Empty(t, result.Errors)

	claims := aoRows(result.Data["kbClaim"])
	require.Len(t, claims, 1)
	objects := aoRows(claims[0]["objects"])
	require.Len(t, objects, 1)
	require.Equal(t, "MigrationTable", objects[0]["__typename"])
	require.Equal(t, "tbl-legacy-orders", objects[0]["kbId"])
	require.Equal(t, "Legacy ERP Orders", objects[0]["title"])
	require.Equal(t, "Legacy ERP Orders", objects[0]["name"])
	require.Equal(t, "ERP-v2", objects[0]["sourceSystem"])

	t.Run("kbGraphRecord interface root returns both built-in YAML RECORD types and Tier 2 MigrationTable", func(t *testing.T) {
		ifacePrepared, ifaceErrs := ontologyquery.Prepare(executable, `{
			kbGraphRecord(first: 50) {
				__typename
				kbId
				... on Node { title ref { notePath } }
				... on MigrationTable { name sourceSystem }
			}
		}`)
		require.Empty(t, ifaceErrs)
		ifaceRes := ontologyquery.ExecutePrepared(context.Background(), deps, runtime.Schema, executable, ifacePrepared)
		require.Empty(t, ifaceRes.Errors)

		records := aoRows(ifaceRes.Data["kbGraphRecord"])
		byID := map[string]map[string]any{}
		for _, rec := range records {
			byID[aoString(rec["kbId"])] = rec
		}
		require.Contains(t, byID, "clm-maps-table", "kbGraphRecord must include built-in YAML RECORD KbClaim")
		require.Equal(t, "KbClaim", aoString(byID["clm-maps-table"]["__typename"]))
		require.Contains(t, byID, "tbl-legacy-orders", "kbGraphRecord must include Tier 2 MigrationTable")
		require.Equal(t, "MigrationTable", aoString(byID["tbl-legacy-orders"]["__typename"]))
		require.Equal(t, "ERP-v2", aoString(byID["tbl-legacy-orders"]["sourceSystem"]))
	})

	valRes, _, err := validate.RunSuiteOncePrepared(context.Background(), validate.ScanOptions{
		Checks:    []string{validate.CheckOntology},
		MaxIssues: 100,
		RunContext: &validate.RunContext{
			VaultDef:     vault,
			VaultPath:    root,
			NoteReader:   &obsidian.Note{},
			NoteMetadata: metadata,
			MaxIssues:    100,
		},
	}, runtime, nil)
	require.NoError(t, err)
	require.True(t, valRes.OK, "Tier 2 project-local MigrationTable fixture should pass ontology validation: %+v", valRes.Checks)
}

func TestKbModelingTier2NonNullSensitivityHydrateAlias(t *testing.T) {
	root := installStandaloneKbVault(t)

	writeTestFile(t, root, ".rhizome/ontology/project.graphql", `type CustomTier2 implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "customTier2[]"
    key: {field: "id"}
    title: ["name", "id"]
    space: "kb"
    logicalKind: "custom_tier2"
  )
  @display(group: "Knowledge Base", singular: "Custom tier2", plural: "Custom tier2s", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  name: String @field(path: "name")
  sensitivity: String! @field(path: "sensitivity")
}
`)

	compiled, err := schema.LoadSchema(root)
	require.NoError(t, err)
	executable, err := ontologyquery.BuildExecutableSchema(compiled)
	require.NoError(t, err)

	// Bare `sensitivity` on CustomTier2 (String!) conflicts with KbItem.sensitivity (String)
	// under GraphQL FieldsInSetCanMerge validation.
	_, conflictErrs := ontologyquery.Prepare(executable, `{
		kbClaim(first: 5) {
			kbId
			objects {
				... on KbEndpoint { kbId }
				... on KbItem { sensitivity }
				... on CustomTier2 { sensitivity }
			}
		}
	}`)
	require.NotEmpty(t, conflictErrs, "unaliased Tier 2 non-null sensitivity must conflict under FieldsInSetCanMerge")

	// Aliasing Tier 2 sensitivity as `projectSensitivity: sensitivity` avoids any merge conflict.
	_, aliasErrs := ontologyquery.Prepare(executable, `{
		kbClaim(first: 5) {
			kbId
			objects {
				... on KbEndpoint { kbId }
				... on Node { title ref { ref notePath } }
				... on Source { sensitivity }
				... on Assertion { sensitivity }
				... on Artifact { sensitivity }
				... on KbItem { sensitivity }
				... on KbClaim { sensitivity }
				... on KbRule { sensitivity }
				... on KbAttribute { sensitivity }
				... on KbTransition { sensitivity }
				... on KbCheck { sensitivity }
				... on CustomTier2 { projectSensitivity: sensitivity }
			}
		}
	}`)
	require.Empty(t, aliasErrs, "aliased projectSensitivity: sensitivity must validate cleanly against CustomTier2.sensitivity: String!")
}

func TestKbGraphActionContractAndExecution(t *testing.T) {
	root := installStandaloneKbVault(t)

	actions, problems, err := actiondef.Load(root)
	require.NoError(t, err)
	require.Empty(t, problems)

	var kbGraphAction actiondef.Action
	var migrateAction actiondef.Action
	found := false
	foundMigrate := false
	for _, a := range actions {
		switch a.ID {
		case "kb/kb-graph":
			kbGraphAction = a
			found = true
		case "kb/migrate-from-ao-kb":
			migrateAction = a
			foundMigrate = true
		}
	}
	require.True(t, found, "expected kb/kb-graph action to be declared")
	require.Empty(t, actiondef.MissingPaths(root, kbGraphAction))
	require.True(t, foundMigrate, "expected kb/migrate-from-ao-kb action to be declared")
	require.Empty(t, actiondef.MissingPaths(root, migrateAction))
	for _, name := range []string{"apply", "dry-run", "json"} {
		require.Contains(t, migrateAction.Inputs, name, "kb/migrate-from-ao-kb must declare input %q", name)
	}

	for _, name := range []string{
		"command", "file", "input", "batch", "expected-hash", "recompute-hashes",
		"id", "from", "predicate", "to", "kind", "headline", "statement", "confidence",
		"old", "new", "reason", "text", "type", "status", "hops", "depth", "direction",
		"product", "source", "locator", "verify-quotes", "packet", "packet-only",
		"emit-judge-packet", "verbose", "limit",
	} {
		require.Contains(t, kbGraphAction.Inputs, name, "kb/kb-graph must declare input %q", name)
	}

	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later for kb/kb-graph action execution: %v", err)
		}
		t.Skipf("kb/kb-graph action execution needs Node 22 or later: %v", err)
	}

	runAction := func(t *testing.T, action actiondef.Action, payload map[string]any) map[string]any {
		t.Helper()
		require.NoError(t, action.CheckInput(payload))
		body, err := json.Marshal(payload)
		require.NoError(t, err)
		cmdParts := action.Command()
		cmd := exec.Command(cmdParts[0], cmdParts[1:]...)
		cmd.Dir = root
		cmd.Stdin = bytes.NewReader(body)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "action %s failed:\n%s", action.ID, out)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(out, &decoded), "invalid action JSON output:\n%s", out)
		return decoded
	}

	applyPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			{"id": "wf-action", "kind": "workflow", "name": "Action Flow"},
		},
		"claims": []map[string]any{
			{"id": "cl-v1", "kind": "assertion", "headline": "Initial claim", "status": "active", "subjects": []string{"wf-action"}},
			{"id": "cl-v2", "kind": "assertion", "headline": "Updated claim", "status": "active", "subjects": []string{"wf-action"}},
		},
	})
	require.NoError(t, err)

	applied := runAction(t, kbGraphAction, map[string]any{
		"command":       "apply",
		"file":          "model/action-test.yaml",
		"input":         string(applyPayload),
		"expected-hash": "empty",
	})
	require.Equal(t, true, applied["ok"])
	revHash, ok := applied["revisionHash"].(string)
	require.True(t, ok)
	require.NotEmpty(t, revHash)

	superseded := runAction(t, kbGraphAction, map[string]any{
		"command":       "supersede",
		"file":          "model/action-test.yaml",
		"old":           "cl-v1",
		"new":           "cl-v2",
		"reason":        "Superseded through module action contract",
		"expected-hash": revHash,
	})
	require.Equal(t, true, superseded["ok"])
	require.Equal(t, true, superseded["oldClaimMarkedSuperseded"])
	require.Equal(t, "cl-v1", superseded["oldId"])
	require.Equal(t, "cl-v2", superseded["newId"])

	migrated := runAction(t, migrateAction, map[string]any{
		"dry-run": true,
		"json":    true,
	})
	require.Equal(t, true, migrated["ok"])
	require.Equal(t, "dry-run", migrated["mode"])
	require.Equal(t, false, migrated["detected"])
}

func installStandaloneKbVault(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	env := testkit.Env(t)
	opts := RunOptions{
		Env:           env,
		Dir:           root,
		Workflow:      "none",
		Addons:        "kb",
		Agents:        "none",
		Hooks:         "off",
		Search:        "off",
		BinaryManager: "external",
		Stdout:        io.Discard,
		Stderr:        io.Discard,
	}
	require.NoError(t, Run(opts))
	// Core's managed guide declares `type: ReferenceDoc`, which is defined by
	// agentic-engineering rather than standalone kb; remove it so standalone
	// vault validation inspects only KB notes and YAML model records.
	require.NoError(t, os.Remove(filepath.Join(root, "docs", "reference", "guides", "core-identity.md")))
	return root
}

func loadInvariantCoverageQuery(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later for modeling.ts: %v", err)
		}
		t.Skipf("loading INVARIANT_COVERAGE_QUERY from modeling.ts needs Node 22 or later: %v", err)
	}
	module, err := filepath.Abs("templates/starters/kb/module/views/knowledge/lib/modeling.ts")
	require.NoError(t, err)
	script := `const m = await import((await import("node:url")).pathToFileURL(process.argv[1]).href); console.log(JSON.stringify(m.INVARIANT_COVERAGE_QUERY));`
	out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, module).CombinedOutput()
	require.NoError(t, err, "failed to load INVARIANT_COVERAGE_QUERY from modeling.ts:\n%s", out)
	var q string
	require.NoError(t, json.Unmarshal(out, &q), "invalid JSON query output: %s", out)
	require.NotEmpty(t, q)
	return q
}
