// Curation's Gaps & drift tab: computed checks over the model, grouped by check, then the KB's
// structural gaps and sync drift. Every request names its records and goes to Rhizome's chat.
import { useState } from "react";
import type { ReactNode } from "react";
import { NodeLink, Section, SectionBody, sectionStatus } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ChatAction, SelectAll, SelectBox, SentMark, SeverityMark } from "./chat-action.tsx";
import type { ChatItem } from "./chat-action.tsx";
import { checkLabel, checkSentence, plural, surfaceLabel, words } from "./lib/labels.ts";
import { GAPS, gap } from "./lib/site.ts";
import type { Site } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import type { DeterministicFlag, NativeModelSnapshotResult } from "./lib/modeling.ts";
import { Incomplete, ListLink, useSite } from "./site/data.tsx";
import { Drift } from "./attention.tsx";
import { list, useReady } from "./review.tsx";
import "./knowledge.css";
import "./curation.css";

/** What each gap asks for, in the words a request sends. */
const GAP_ASK: Record<string, string> = {
  "assertion-no-concept":
    "Link each of these assertions to the concept it belongs to, or say why none fits",
  "concept-no-members": "Link member assertions to each of these concepts, or propose retiring it",
  "source-no-recorded-date":
    "Record an ISO sourceDate on each of these sources, from its file name or its text",
  "source-no-extraction":
    "Extract assertions from each of these sources and record extractedAssertionIds",
  "extraction-unresolved":
    "Fix the extractedAssertionIds in these sources that resolve to no assertion, or to several",
  "confidence-other":
    "Set the stored confidence on each of these assertions to validated, hypothesis, or guess",
  "kind-conflict": "Make kind and assertionKind agree on each of these assertions",
};
const gapRequest = (
  def: NonNullable<ReturnType<typeof gap>>,
  items: string[],
) =>
  `Using the kb skill (${def.command ?? "references/curate.md"}), ${GAP_ASK[def.id] ?? `close the gap "${def.label}"`} (gap: ${def.label}; rule: ${def.rule}):\n${list(items)}`;

function Gaps({ site }: { site: Site }) {
  const rows = GAPS.map((def) => gap(site, def.id)!).filter((g) => g.count > 0);
  return (
    <Section
      title="Gaps"
      count={rows.filter((g) => !g.sub).length}
      caption="Structural observations Rhizome can prove from the indexed records, each with its rule. A gap is not a defect or a recommendation."
      empty={rows.length ? undefined : "No gaps by these rules in the current index."}
    >
      <div className="ak-gaps">
        {rows.map((g) => (
          <div key={g.id} className={`ak-gap kb-chat-row${g.sub ? " ak-gap-sub" : ""}`}>
            <span className="ak-gap-count">{g.count.toLocaleString("en-US")}</span>
            <div>
              <ListLink view={`kb.${g.list}`} params={{ gap: g.id }} className="link-title">
                {g.label}
              </ListLink>
              <span className="ak-rule">{g.rule}</span>
              {"values" in g && g.values && Object.keys(g.values).length > 0 && (
                <span className="ak-rule">
                  Recorded values:{" "}
                  {Object.entries(g.values)
                    .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))
                    .map(([v, n]) => `${v} ${n}`)
                    .join(", ")}
                </span>
              )}
            </div>
            {!g.sub && <ChatAction variant="row" label="Fix" prompt={gapRequest(g, g.items)} />}
          </div>
        ))}
      </div>
    </Section>
  );
}

type Check = { flag: DeterministicFlag; name?: string; ref?: ViewNodeRef; item: ChatItem };
const SHOWN = 3;

type Native = NativeModelSnapshotResult;
const nameOfRow = (r: { name?: string | null; title?: string | null; headline?: string | null } | undefined) =>
  r?.name || r?.title || r?.headline || undefined;
const linkable = (ref: Partial<ViewNodeRef> | undefined) => (ref?.notePath && ref.kind ? (ref as ViewNodeRef) : undefined);

/** A check's one plain line: why a rule is broken, or the surfaces a rule is missing on. */
function detailLine(f: DeterministicFlag, native: Native): ReactNode {
  if (f.code === "VIOLATED_INVARIANT") {
    const n = Number(f.details?.violatingClaimCount ?? f.evidenceRefs.length);
    const claim = n === 1 ? native.byId.get(f.evidenceRefs[0] ?? "") : undefined;
    const ref = linkable(claim?.ref);
    if (claim && nameOfRow(claim))
      return <>Broken by {ref ? <NodeLink node={ref}>{nameOfRow(claim)}</NodeLink> : nameOfRow(claim)}</>;
    return `${plural(n, "claim")} ${n === 1 ? "breaks" : "break"} it`;
  }
  const missing = f.details?.missingSurfaces;
  return Array.isArray(missing) && missing.length
    ? `Missing on: ${missing.map((m) => surfaceLabel(String(m))).join(", ")}`
    : undefined;
}

function CheckGroup({ code, checks, native }: { code: string; checks: Check[]; native: NativeModelSnapshotResult }) {
  const [open, setOpen] = useState(false);
  const shown = open ? checks : checks.slice(0, SHOWN);
  return (
    <div className="akc-group">
      <h3 className="akc-group-head" title={code}>
        {checkLabel(code)} <span className="akc-group-count">{checks.length}</span>
      </h3>
      <p className="akc-why">{checkSentence(code)}</p>
      <ul className="akc-checks">
        {shown.map(({ flag: f, name, ref, item }, index) => {
          const title = name ?? checkLabel(f.code);
          const line = detailLine(f, native);
          return (
            <li key={index} className="akc-check">
              <SelectBox item={item} />
              <div>
                <div className="akc-line">
                  {ref ? (
                    <NodeLink node={ref} className="link-title">{title}</NodeLink>
                  ) : (
                    <span className="link-title" title={f.subjectRef}>{title}</span>
                  )}
                </div>
                <div className="akc-meta" title={f.message}>
                  <SeverityMark value={f.severity} />
                  {line && <span>{line}</span>}
                  <SentMark id={item.id} />
                </div>
              </div>
              <ChatAction variant="row" label="Investigate" prompt={item.prompt} item={item} />
            </li>
          );
        })}
      </ul>
      {checks.length > SHOWN && (
        <button type="button" className="akc-more" onClick={() => setOpen(!open)}>
          {open ? "Show fewer" : `Show ${checks.length - SHOWN} more`}
        </button>
      )}
    </div>
  );
}

function ComputedChecksSection({ native }: { native: NativeModelSnapshotResult }) {
  const findings = native.thinIce?.findings;
  if (!findings) return null;
  const checks = findings.map((f): Check => {
    // A finding grouped over several records has no record of its own: name the one it covers,
    // or count them.
    const subject = native.byId.get(f.subjectRef) ?? (f.evidenceRefs.length === 1 ? native.byId.get(f.evidenceRefs[0]) : undefined);
    const paths = Array.isArray(f.details?.samplePaths) ? (f.details.samplePaths as string[]) : [];
    const count = Number(f.details?.count ?? f.evidenceRefs.length);
    const name =
      nameOfRow(subject) ??
      (native.byId.has(f.subjectRef) || !count
        ? undefined
        : count === 1 && paths.length === 1
          ? paths[0].split("/").pop()!.replace(/\.md$/, "")
          : `${plural(count, "record")}${f.details?.scheme ? ` cite passages by ${words(String(f.details.scheme))}` : ""}`);
    return {
      flag: f,
      name,
      ref: linkable(subject?.ref),
      item: {
        // The model dedupes findings on this key, so it names one finding.
        id: `${f.code}|${f.subjectRef}|${f.rule}|${f.message}`,
        title: name ?? checkLabel(f.code),
        task: checkLabel(f.code),
        prompt: `Using the kb skill (references/challenge.md), investigate deterministic finding ${f.code} on ${f.subjectRef}: ${f.message}. Propose a fix and write nothing until I confirm.`,
      },
    };
  });
  const groups = new Map<string, Check[]>();
  for (const c of checks) groups.set(c.flag.code, [...(groups.get(c.flag.code) ?? []), c]);
  return (
    <Section
      title="Computed checks"
      count={findings.length}
      caption="Rule-based checks over the model records, kept apart from authored truth and judge verdicts."
      controls={<SelectAll items={checks.map((c) => c.item)} />}
      empty={findings.length ? undefined : "No computed check finds anything in the current model."}
    >
      {() => [...groups].map(([code, rows]) => <CheckGroup key={code} code={code} checks={rows} native={native} />)}
    </Section>
  );
}

/** `native` is the page's model snapshot: read and audited once for the tab and its count. */
export function GapsTab({ native }: { native: NativeModelSnapshotResult }) {
  const { query, site } = useSite();
  useReady(!!site && !native.loading);
  return (
    <main className="ak-page ak-site akc-tab">
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      <SectionBody status={sectionStatus(query)} what="the KB's gaps">
        {() =>
          site && (
            <>
              <Incomplete site={site} />
              {native.hasNativeRecords && <ComputedChecksSection native={native} />}
              <Gaps site={site} />
            </>
          )
        }
      </SectionBody>
      <Drift />
    </main>
  );
}

