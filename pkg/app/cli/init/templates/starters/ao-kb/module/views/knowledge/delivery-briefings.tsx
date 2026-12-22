// Definition & delivery's Briefings tab: what an agent writes from the graph when asked, who each
// is for, and the last one written.
import { Fragment } from "react";
import {
  Answer,
  Ask,
  Band,
  Leaf,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  useLedgerSelection,
} from "@rhizome/kit";
import { FileText } from "lucide-react";
import { inProduct, slugOf } from "./lib/decisions.ts";
import { BRIEFINGS, OTHER_BRIEFS, REQUESTS, deliverables } from "./lib/delivery.ts";
import type { Art } from "./lib/delivery.ts";
import { plural } from "./lib/labels.ts";
import { scopeRows } from "./delivery-parts.tsx";
import type { K } from "./delivery-parts.tsx";
import { LeafLink } from "./leaves.tsx";
import { DateValue } from "./parts.tsx";
import { Tools } from "./sheet.tsx";

type Brief = { type: string; label: string; audience: string; prompt: string };

/** What the graph holds today that each briefing would draw on; only what has something in it. */
function drawsOn(k: K, artifacts: Art[], overdue: number): Record<string, string[]> {
  const { d, product } = k;
  const capabilities = scopeRows(k, "capability"),
    features = scopeRows(k, "feature");
  const calls = d.calls.filter(
    (s) => inProduct(s.products, product, k.includeUntagged) && !s.decision,
  ).length;
  const waiting = [...capabilities, ...features, ...scopeRows(k, "requirement")].filter(
    (r) => r.v.gated_by,
  ).length;
  const contested = capabilities.filter((r) => r.v.agreement === "contested").length;
  const notWritten =
    d.artifactsComplete && d.expected
      ? deliverables(d.expected, artifacts)
          .flatMap((g) => g.rows)
          .filter((r) => r.state !== "present").length
      : 0;
  const some = (...parts: (string | false)[]) => parts.filter((p) => p !== false);
  const open = calls > 0 && plural(calls, "open scope call");
  return {
    "definition-briefing": some(
      open,
      waiting > 0 && `${plural(waiting, "record")} waiting on a question`,
      notWritten > 0 && `${plural(notWritten, "deliverable")} not written`,
    ),
    "iteration-plan": some(
      features.length > 0 &&
        `${plural(features.length, "feature")} across ${plural(capabilities.length, "capability", "capabilities")}`,
      contested > 0 && `${plural(contested, "contested capability", "contested capabilities")}`,
    ),
    "iteration-review": some(
      !!d.state?.iterations && `${d.state.iterations} iterations completed so far`,
    ),
    "meeting-prep": some(open, overdue > 0 && plural(overdue, "overdue follow-up")),
  };
}

export function BriefingsTab({ k, overdue }: { k: K; overdue: number }) {
  const { d, product } = k;
  const artifacts = d.arts.filter((a) => inProduct(a.products, product));
  const draws = drawsOn(k, artifacts, overdue);
  const written = (type: string) =>
    artifacts
      .filter((a) => a.artifactType === type || slugOf(a.path).startsWith(type))
      .sort((a, b) => (b.graphSyncedAt ?? "").localeCompare(a.graphSyncedAt ?? ""));
  const bands: { title: string; rows: Brief[] }[] = [
    {
      title: "Every iteration",
      rows: BRIEFINGS.map((b) => ({ ...b, prompt: REQUESTS.briefing(b.ask, product) })),
    },
    {
      title: "When you need one",
      rows: OTHER_BRIEFS.map((b) => ({ ...b, prompt: REQUESTS.brief(b.label, product) })),
    },
  ];
  const all = bands.flatMap((b) => b.rows);
  const selection = useLedgerSelection({ ids: all.map((b) => b.type), param: "item" });
  const selected = all.find((b) => b.type === selection.selected);
  const { lastBriefing, lastBriefingTrack, next } = d.state ?? {};
  return (
    <Ledger
      label="Briefings"
      what="briefings"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[{ label: "Briefing" }, { label: "Last one", width: "220px", narrow: "hide" }]}
      answer={
        <>
          {(lastBriefing || next) && (
            <Answer
              mark={
                <Mark kind="commitment" fill={lastBriefing ? "done" : "ring"} label="Briefings" />
              }
              verdict={
                lastBriefing ? (
                  <>
                    The last briefing was <DateValue value={lastBriefing} />
                    {lastBriefingTrack && `, for the ${lastBriefingTrack} track`}.
                  </>
                ) : (
                  "No briefing has been written yet."
                )
              }
              after={next && `Next: ${next}`}
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      foot="An agent writes each one from the graph as it stands when you ask."
      leaf={
        selected && (
          <Leaf
            key={selected.type}
            kind={
              <>
                <BriefMark done={written(selected.type).length > 0} /> Briefing
              </>
            }
            title={selected.label}
            lead={selected.audience}
            actions={<Ask text={selected.prompt} label="Write it now" />}
          >
            {!!draws[selected.type]?.length && (
              <Section title="Would draw on today">
                <ul>
                  {draws[selected.type].map((line) => (
                    <LeafItem key={line}>{line}</LeafItem>
                  ))}
                </ul>
              </Section>
            )}
            <Section
              title="Written so far"
              count={written(selected.type).length || undefined}
              empty={
                written(selected.type).length
                  ? undefined
                  : d.artifactsComplete
                    ? "None yet."
                    : "Not every artifact could be read, so earlier ones may be missing here."
              }
            >
              {() => (
                <ul>
                  {written(selected.type).map((a) => (
                    <LeafItem
                      key={a.path}
                      note={a.graphSyncedAt && <DateValue value={a.graphSyncedAt} short />}
                    >
                      <LeafLink
                        record={k.site.byPath.get(a.path) ?? { path: a.path, title: a.path }}
                      />
                    </LeafItem>
                  ))}
                </ul>
              )}
            </Section>
          </Leaf>
        )
      }
    >
      {bands.map((band) => (
        <Fragment key={band.title}>
          <Band title={band.title} count={band.rows.length} />
          {band.rows.map((b) => {
            const last = written(b.type).at(0);
            return (
              <Row
                key={b.type}
                id={b.type}
                mark={<BriefMark done={!!last} />}
                title={b.label}
                detail={b.audience}
              >
                {last ? (
                  last.name || slugOf(last.path)
                ) : (
                  <span className="ak-none">
                    {d.artifactsComplete ? "None yet" : "Not verified"}
                  </span>
                )}
              </Row>
            );
          })}
        </Fragment>
      ))}
    </Ledger>
  );
}
const BriefMark = ({ done }: { done: boolean }) => (
  <FileText size={15} aria-label={done ? "Written before" : "Not written yet"} />
);
