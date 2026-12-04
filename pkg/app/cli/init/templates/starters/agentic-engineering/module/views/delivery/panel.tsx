// The Delivery panel (SPEC-0143 D2): find a spec, story, or effort by id or title; a context block
// only on spec and effort pages; Recent after visits; and one closed Browse disclosure. It never
// repeats the sidebar's area list. Recent lives in sessionStorage keyed by vault and experience.
import { useEffect, useMemo, useState } from "react";
import { getViewInvocation, useMarkReady, usePageNavigation, useViewLocation } from "@rhizome/kit";
import { gateTrack, ledgerRows } from "./lib/model.mjs";
import { useDelivery, type Context } from "./data.tsx";
import { GateTrack, STATE_LABEL, STATE_ORDER, VIEW, day, noteRef, plural } from "./parts.tsx";
import "./panel.css";

/** An effort's opening day from its id (EFF-2026-12-04-00-41 → 4 Dec), which is shorter than the id. */
const effortDay = (id: string) => {
  const m = /^EFF-(\d{4}-\d{2}-\d{2})/.exec(id);
  return m ? day(m[1]) : id;
};

type Hit = {
  key: string;
  path: string;
  id: string;
  title: string;
  kind: "spec" | "story" | "effort";
  story?: string;
};

function recentKey() {
  const { vaultKey, view } = getViewInvocation();
  return JSON.stringify(["agentic-engineering", "recent", vaultKey, view.experienceKey ?? view.id]);
}

function readRecent(key: string): string[] {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(key) ?? "[]");
    return Array.isArray(value)
      ? value.filter((v): v is string => typeof v === "string").slice(0, 8)
      : [];
  } catch {
    return [];
  }
}

function index(ctx: Context): Hit[] {
  return [
    ...ctx.portfolio.specs.map((s) => ({
      key: s.path,
      path: s.path,
      id: s.id,
      title: s.title,
      kind: "spec" as const,
    })),
    ...ctx.efforts
      .filter((e) => e.onDefault)
      .map((e) => ({
        key: e.path,
        path: e.path,
        id: e.id,
        title: e.name,
        kind: "effort" as const,
      })),
    ...ctx.portfolio.stories.map((s) => ({
      key: s.id,
      path: s.path,
      id: s.id,
      title: s.title,
      kind: "story" as const,
      story: s.id,
    })),
  ];
}

function SpecContext({ ctx, path }: { ctx: Context; path: string }) {
  const row = ledgerRows(ctx).find((r) => r.path === path);
  if (!row) return null;
  const counts = STATE_ORDER.map(
    (k) => [k, row.stories.filter((s) => s.state.key === k).length] as const,
  ).filter(([, n]) => n);
  return (
    <>
      <p className="aep-note">
        {row.id} · {row.status || "no status"} · {plural(row.stories.length, "story", "stories")}
      </p>
      {counts.length > 0 && (
        <p className="aep-note">
          {counts.map(([k, n]) => `${n} ${STATE_LABEL[k].toLowerCase()}`).join(", ")}
        </p>
      )}
    </>
  );
}

function EffortContext({ ctx, path }: { ctx: Context; path: string }) {
  const effort = ctx.effortsByPath.get(path);
  if (!effort) return null;
  const position = ctx.positions.get(path);
  return (
    <>
      <p className="aep-note">
        {effort.id} · {position?.label ?? effort.status}
      </p>
      <div className="aep-gates">
        <GateTrack gates={gateTrack(effort, ctx)} next />
      </div>
    </>
  );
}

export default function DeliveryPanel() {
  const location = useViewLocation();
  const nav = usePageNavigation();
  const context = location.context;
  const path = context.kind === "node" ? context.ref.notePath : null;
  const isEffort = context.kind === "node" && /^Effort(Note|Workspace)$/.test(context.type ?? "");
  const { ctx, query } = useDelivery({ live: isEffort, history: false });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const [find, setFind] = useState("");
  const [key] = useState(recentKey);
  const [recent, setRecent] = useState(() => readRecent(key));
  const hits = useMemo(() => (ctx ? index(ctx) : []), [ctx]);
  const byKey = useMemo(() => new Map(hits.map((h) => [h.key, h])), [hits]);
  const here = path ? byKey.get(path) : undefined;
  useEffect(() => {
    if (!here) return;
    setRecent((prev) => {
      const next = [here.key, ...prev.filter((k) => k !== here.key)].slice(0, 8);
      try {
        sessionStorage.setItem(key, JSON.stringify(next));
      } catch {
        // Recent stays in this panel when browser storage is unavailable.
      }
      return next;
    });
  }, [here, key]);
  const q = find.trim().toLowerCase();
  const matches = q
    ? hits.filter((h) => `${h.id} ${h.title}`.toLowerCase().includes(q)).slice(0, 10)
    : [];
  const open = (h: Hit) => {
    const spec =
      h.kind === "story" ? ctx?.specsById.get(ctx.storiesById.get(h.id)?.specId ?? "") : null;
    if (spec) {
      const view = {
        ProcessSpec: "process",
        ProductSpec: "product",
        TechnicalSpec: "technical",
        ExperienceSpec: "experience",
        OperationsSpec: "operations",
      }[spec.kind];
      if (view)
        return nav.openView(
          `agentic-engineering.spec.${view}`,
          { kind: "node", type: spec.kind, ref: noteRef(spec.path) },
          { story: h.id },
        );
    }
    nav.openNode(noteRef(h.path));
  };
  const Row = ({ h }: { h: Hit }) => (
    <li>
      <button
        type="button"
        className="aep-row"
        aria-current={h.key === path ? "page" : undefined}
        onClick={() => open(h)}
      >
        <span className="aep-name">{h.title}</span>
        <span className="aep-aside">{h.kind === "effort" ? effortDay(h.id) : h.id}</span>
      </button>
    </li>
  );
  const shownRecent = recent
    .map((k) => byKey.get(k))
    .filter((h): h is Hit => !!h && h.key !== path);
  return (
    <aside className="aep-panel" aria-label="Delivery">
      <form
        className="aep-find"
        role="search"
        onSubmit={(e) => (e.preventDefault(), matches[0] && open(matches[0]))}
      >
        <input
          className="aep-input"
          type="search"
          placeholder="Find a spec, story, or effort"
          aria-label="Find a spec, story, or effort by id or title"
          value={find}
          onChange={(e) => setFind(e.target.value)}
          onKeyDown={(e) => e.key === "Escape" && setFind("")}
        />
      </form>
      {query.error && (
        <p className="aep-note">Could not read the portfolio: {query.error.message}</p>
      )}
      {q && (
        <section className="aep-section" aria-label="Matches">
          <h2 className="aep-head">Matches {matches.length}</h2>
          {matches.length ? (
            <ul className="aep-list">
              {matches.map((h) => (
                <Row key={`${h.kind}:${h.key}`} h={h} />
              ))}
            </ul>
          ) : (
            <p className="aep-note">Nothing matches “{find.trim()}”.</p>
          )}
        </section>
      )}
      {ctx && here && (
        <section className="aep-section" aria-label="This record">
          <h2 className="aep-head">This {here.kind}</h2>
          {here.kind === "spec" ? (
            <SpecContext ctx={ctx} path={here.path} />
          ) : (
            <EffortContext ctx={ctx} path={here.path} />
          )}
          <ul className="aep-list">
            <li>
              <button
                type="button"
                className="aep-row"
                onClick={() =>
                  nav.openView(VIEW.trace, { kind: "standalone" }, { path: here.path })
                }
              >
                <span className="aep-name">Trace</span>
              </button>
            </li>
          </ul>
        </section>
      )}
      {shownRecent.length > 0 && (
        <section className="aep-section" aria-label="Recent">
          <h2 className="aep-head">Recent</h2>
          <ul className="aep-list">
            {shownRecent.map((h) => (
              <Row key={h.key} h={h} />
            ))}
          </ul>
        </section>
      )}
      <details className="aep-group">
        <summary>
          <svg className="aep-caret" viewBox="0 0 16 16" aria-hidden="true">
            <path d="M6 4l4 4-4 4" />
          </svg>
          Browse
        </summary>
        <ul className="aep-list">
          {(
            [
              ["SpecLike", "Specs", ctx?.portfolio.specs.length],
              ["UserStory", "User stories", ctx?.portfolio.stories.length],
              ["Effort", "Efforts", ctx?.efforts.filter((e) => e.onDefault).length],
              ["Decision", "Decisions", ctx?.portfolio.decisions.length],
            ] as const
          ).map(([type, label, n]) => (
            <li key={type}>
              <button type="button" className="aep-row" onClick={() => nav.openCollection(type)}>
                <span className="aep-name">{label}</span>
                {n != null && <span className="aep-aside">{n}</span>}
              </button>
            </li>
          ))}
        </ul>
      </details>
    </aside>
  );
}
