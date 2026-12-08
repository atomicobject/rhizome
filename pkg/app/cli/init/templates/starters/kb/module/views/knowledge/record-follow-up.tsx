// A follow-up's page: what was promised and by whom, when it is owed, the transcript lines where it
// was promised, what it advances, and the passage that closed it. Requests stay requests: checking
// whether it is done and drafting a reminder go to an agent; the page never marks anything done.
import { RecordPage, sectionStatus } from "@rhizome/kit";
import { bucketOf, isOpen, meetingName, orgShort, owedLabel, owedToUs, shortDay } from "./lib/follow-ups.ts";
import type { Closing, FollowUp, Meeting } from "./lib/follow-ups.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import { idOf } from "./lib/records.ts";
import type { KbClaimRow } from "./lib/modeling.ts";
import { ClaimCard } from "./record-evidence.tsx";
import { Block, Shell } from "./record-ui.tsx";
import { Link, REQUESTS, useFollowUps } from "./follow-ups.tsx";
import { ChatAction } from "./chat-action.tsx";
import { ListLink } from "./site/data.tsx";
import "./follow-ups.css";

/** A closing record's passage, read the way a claim's is. */
const asCited = (c: Closing) => ({ provenanceSource: c.source, passageLocator: c.locator }) as KbClaimRow;
/** The meeting a passage is from, as its card's title: "Weekly Check-in, Dec 7". */
const meetingLabel = (m?: Meeting, fallback?: string) =>
  m ? `${meetingName(m)}${m.date || fallback ? `, ${shortDay(m.date ?? fallback)}` : ""}` : undefined;

function Body({ snap, found, f, today }: { snap: Snapshot; found: FoundRecord & { type: "claim" }; f: FollowUp; today: string }) {
  const owed = owedLabel(f, today);
  const open = isOpen(f);
  const overdue = open && bucketOf(f, today) === "overdue";
  const undated = open && bucketOf(f, today) === "undated";
  const remind = REQUESTS.remind(f, today),
    close = REQUESTS.close(f);
  const remindBtn = <ChatAction key="r" label="Draft reminder" prompt={remind} item={{ id: f.id, title: f.headline, task: "Draft reminder", prompt: remind }} />;
  const checkBtn = <ChatAction key="c" label="Check if done" prompt={close} item={{ id: f.id, title: f.headline, task: "Check if done", prompt: close }} />;
  return (
    <Shell
      snap={snap}
      found={found}
      crumbs={
        <nav className="rp-crumbs" aria-label="Where this lives">
          <ListLink view="kb.delivery" params={{ tab: "followups" }}>
            Definition &amp; delivery
          </ListLink>
          <span aria-hidden>›</span>
          <ListLink view="kb.delivery" params={{ tab: "followups" }}>
            Follow-ups
          </ListLink>
        </nav>
      }
      chip="Follow-up"
      tone={overdue ? "risk" : "claim"}
      title={f.headline}
      facts={[
        <span key="w" className={owed.risk ? "ak-fu-risk" : undefined}>{undated ? "No date set" : owed.text}</span>,
        f.owners.length > 0 && (
          <span key="o">
            Owed by{" "}
            {f.owners.map((o, i) => (
              <span key={o.id}>
                {i > 0 && " and "}
                <Link to={o.ref} className="rp-link">
                  {o.name}
                </Link>
                <span className="rp-faint">, {orgShort(o.orgName)}</span>
              </span>
            ))}
          </span>
        ),
        f.promisedOn && `Promised ${shortDay(f.promisedOn)}`,
      ]}
      summary={f.statement && f.statement !== f.headline ? f.statement : undefined}
      action={{ label: "Check if done", ask: close }}
      actions={
        open ? (
          // What someone else owes leads with the reminder; the home organization's own leads with the check.
          <span className="ak-fu-btns">{owedToUs(f) ? [remindBtn, checkBtn] : [checkBtn, remindBtn]}</span>
        ) : (
          <span />
        )
      }
      evidence={false}
      asideTopCount={f.ticket ? 1 : 0}
      asideTop={
        f.ticket && (
          <section className="rp-aside-sec">
            <h3 className="rp-aside-h">Tracking</h3>
            <ul className="rp-alist">
              <li>
                Ticket <code>{f.ticket}</code>
              </li>
            </ul>
          </section>
        )
      }
    >
      {f.closings.length > 0 && (
        <Block title={f.status === "open" ? "Closing evidence" : f.status === "dropped" ? "Dropped" : "Done"} note={f.closedOn ? `Closed ${shortDay(f.closedOn)}` : undefined}>
          {f.closings.map((c) => (
            <div key={c.id} className="ak-fu-closing">
              <Link to={c.ref} className="rp-title-link">
                {c.title}
              </Link>
              {c.source && <ClaimCard claim={asCited(c)} bare label={meetingLabel(c.meeting)} />}
            </div>
          ))}
        </Block>
      )}
      <Block title="Promised" note={f.speaker && `By ${f.speaker}`}>
        <ClaimCard claim={found.row} bare label={meetingLabel(f.meeting, f.promisedOn)} />
      </Block>
      {f.advances.length > 0 && (
        <Block title="Advances" count={f.advances.length}>
          <ul className="rp-rows">
            {f.advances.map((a) => (
              <li key={a.id}>
                <Link to={a.ref} className="rp-link">
                  {a.title}
                </Link>
                <span className="rp-faint"> · {a.kind.toLowerCase()}</span>
              </li>
            ))}
          </ul>
        </Block>
      )}
    </Shell>
  );
}

/** No `fields`: the page says every field it has in words, so it has no "All fields" row. */
export function FollowUpRecord({ snap, found }: { snap: Snapshot; found: FoundRecord & { type: "claim" } }) {
  const { query, list, today } = useFollowUps();
  const f = list?.find((x) => x.id === idOf(found.row));
  if (f) return <Body snap={snap} found={found} f={f} today={today} />;
  return (
    <main className="ak-page">
      <RecordPage title={found.row.headline ?? "Follow-up"} status={sectionStatus(query)} what="the follow-up">
        {() => <p>This follow-up did not come back from the follow-ups read.</p>}
      </RecordPage>
    </main>
  );
}
