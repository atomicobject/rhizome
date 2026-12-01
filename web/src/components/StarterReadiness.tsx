import { useMutation, useQuery } from "@tanstack/react-query";
import { type ReactNode, useEffect, useState } from "react";
import type { components } from "../api/generated";
import { fetchJSON } from "../api/client";
import { isJsonObject, isString } from "../api/parse";
import { queryKeys } from "../api/queryKeys";
import { subscribeVaultEvents } from "../query/vaultEvents";
import { clearBackgroundActivitiesByPrefix, setBackgroundActivity } from "./backgroundActivity";
import { offerChatDraft } from "./chat/chatSession";
import { showChatPane } from "./ChatDrawer";
import { DisclosureChevron } from "./DisclosureChevron";
import { inDesktop, requestDesktop } from "./desktopHost";
import { useLocationSnapshot } from "./locationStore";
import { StatusIcon, type StatusTone } from "./StatusMark";
import "./starterReadiness.css";

type Recovery = components["schemas"]["StarterRecovery"];

type ActionEnvelope = components["schemas"]["ActionEnvelope"];

export type StarterState = components["schemas"]["StarterReadiness"];

const key = [...queryKeys.all, "starter-readiness"];

const states: Record<StarterState["state"], { label: string; tone: StatusTone }> = {
  checking: { label: "Checking setup…", tone: "progress" },
  working: { label: "Setting up…", tone: "progress" },
  required_input: { label: "Setup needs your input", tone: "neutral" },
  blocked: { label: "Setup blocked", tone: "risk" },
  failed: { label: "Setup failed", tone: "risk" },
  ready: { label: "Ready", tone: "success" },
};

function find<K extends Recovery["kind"]>(item: StarterState, kind: K) {
  return item.recovery?.find((action): action is Recovery & { kind: K } => action.kind === kind);
}

/**
 * Raw reasons and file lists open as a small popover, so the notice stays one
 * line. Escape closes it and returns focus to its summary.
 */
function Details({ summary, children }: { summary: string; children: ReactNode }) {
  return (
    <details
      className="starter-readiness__details"
      onKeyDown={(event) => {
        if (event.key !== "Escape" || !event.currentTarget.open) return;
        event.currentTarget.open = false;
        event.currentTarget.querySelector("summary")?.focus();
      }}
    >
      <summary className="button button--ghost">
        {summary} <DisclosureChevron />
      </summary>
      <div className="starter-readiness__popover">{children}</div>
    </details>
  );
}

/**
 * Runs the module's engine compatibility action through the ordinary actions
 * API, which enforces trust. A missing pinned package can be prepared explicitly.
 */
async function runEngineAction(module: string, action: string, prepare: boolean) {
  const envelope = await fetchJSON<ActionEnvelope>(
    `/api/v1/actions/${encodeURIComponent(module)}/${encodeURIComponent(action)}`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ prepare }),
    },
  );

  if (envelope.status !== "ok")
    return { offerPrepare: false, message: envelope.reason || "The engine check did not run." };

  const result = isJsonObject(envelope.result) ? envelope.result : {};
  const status = isString(result.status) ? result.status : "";

  return {
    offerPrepare: !prepare && result.canPrepare === true,
    message: isString(result.message) ? result.message : status,
  };
}

function StarterRow({ item }: { item: StarterState }) {
  const [value, setValue] = useState("");
  const { pathname } = useLocationSnapshot();

  const mutation = useMutation({
    mutationFn: (request: { kind: "retry" } | { kind: "choice"; value: string }) =>
      fetchJSON(`/api/v1/starter-readiness/${encodeURIComponent(item.module)}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(request),
      }),
  });

  const engineCheck = useMutation({
    mutationFn: ({ action, prepare }: { action: string; prepare: boolean }) =>
      runEngineAction(item.module, action, prepare),
  });

  const desktop = inDesktop();
  const state = states[item.state];
  const title = item.title || "Starter";
  const trust = find(item, "trust");
  const install = find(item, "install");
  const review = find(item, "review");
  const choice = find(item, "choice");
  const engine = find(item, "engine");
  // The Agent page has no right pane; it is the full chat.
  const repair = pathname.startsWith("/agent") ? undefined : find(item, "repair");
  const engineResult = engine ? engineCheck.data : undefined;
  // Trust is part of readiness, so trusting the repository resumes setup on its own.
  const retry = trust ? undefined : find(item, "retry");
  const settings = desktop ? (trust ?? install) : undefined;

  // One plain sentence stays visible. A problem keeps its full reason in
  // Details too, since a long reason is cut at two lines.
  const firstLine = item.reason?.split("\n")[0];

  const sentence: ReactNode = trust ? (
    desktop ? (
      "This repository isn't trusted yet."
    ) : (
      <>
        Setup continues after you run <code>rzm trust</code> in this repository.
      </>
    )
  ) : item.state === "failed" ? null : (
    firstLine
  );

  const problem = item.state === "blocked" || item.state === "failed";

  const hint =
    install && !desktop
      ? "Run rzm init in this repository to review its installation."
      : review
        ? "Resolve the reported conflict in these files, then retry setup."
        : undefined;

  const pending = mutation.isPending;

  return (
    <div className="starter-readiness__row" role="group" aria-label={`${title} setup`}>
      <StatusIcon tone={state.tone} />
      <p className="starter-readiness__text" role="status">
        <span className="starter-readiness__subject">{title}</span>
        <span className="starter-readiness__state"> · {state.label}</span>
        {sentence ? <span className="starter-readiness__sentence"> {sentence}</span> : null}
      </p>
      <div className="starter-readiness__actions">
        {choice ? (
          <select
            aria-label={choice.label}
            value={value}
            disabled={pending}
            onChange={(event) => setValue(event.target.value)}
          >
            <option value="">Choose a product</option>
            {choice.choices.map((option) => (
              <option key={option}>{option}</option>
            ))}
          </select>
        ) : null}
        {(item.reason && (problem || item.reason !== firstLine)) || review || hint ? (
          <Details summary={review?.label ?? "Details"}>
            {item.reason ? <p className="starter-readiness__reason">{item.reason}</p> : null}
            {review?.paths?.length ? (
              <ul className="starter-readiness__paths" aria-label="Files">
                {review.paths.map((path) => (
                  <li key={path}>
                    <code>{path}</code>
                  </li>
                ))}
              </ul>
            ) : null}
            {hint ? <p className="starter-readiness__hint">{hint}</p> : null}
          </Details>
        ) : null}
        {engine ? (
          <button
            type="button"
            className="button button--ghost"
            disabled={engineCheck.isPending}
            onClick={() => engineCheck.mutate({ action: engine.action, prepare: false })}
          >
            {engine.label}
          </button>
        ) : null}
        {engine && engineResult?.offerPrepare ? (
          <button
            type="button"
            className="button button--ghost"
            disabled={engineCheck.isPending}
            onClick={() => engineCheck.mutate({ action: engine.action, prepare: true })}
          >
            Prepare pinned engine
          </button>
        ) : null}
        {repair ? (
          <button
            type="button"
            className="button button--ghost"
            title="Drafts a repair request in Chat for you to edit and send"
            onClick={() => {
              offerChatDraft(repair.prompt);
              showChatPane();
            }}
          >
            {repair.label}
          </button>
        ) : null}
        {retry ? (
          <button
            type="button"
            className={settings ? "button button--ghost" : "button"}
            disabled={pending}
            onClick={() => mutation.mutate({ kind: "retry" })}
          >
            {pending ? "Retrying…" : retry.label}
          </button>
        ) : null}
        {choice ? (
          <button
            type="button"
            className="button"
            disabled={pending || !value}
            onClick={() => mutation.mutate({ kind: "choice", value })}
          >
            {pending ? "Applying…" : "Use this product"}
          </button>
        ) : null}
        {settings ? (
          <button
            type="button"
            className="button"
            onClick={() => requestDesktop({ action: "openRepositorySettings" })}
          >
            {settings.label}
          </button>
        ) : null}
      </div>
      {mutation.error ? (
        <p className="starter-readiness__error" role="alert">
          {mutation.error.message}
        </p>
      ) : null}
      {engine && (engineCheck.isPending || engineResult || engineCheck.error) ? (
        <p className="starter-readiness__engine" aria-live="polite">
          {engineCheck.isPending
            ? engineCheck.variables.prepare
              ? "Preparing the engine…"
              : "Checking the engine…"
            : (engineResult?.message ?? engineCheck.error?.message)}
        </p>
      ) : null}
    </div>
  );
}

export function StarterReadiness() {
  const query = useQuery({
    queryKey: key,
    queryFn: () => fetchJSON<StarterState[]>("/api/v1/starter-readiness"),
    refetchInterval: 5000,
  });

  useEffect(
    () =>
      subscribeVaultEvents(({ event }) => {
        if (event === "starter-readiness.changed" || event === "stream.reconnected")
          void query.refetch();
      }),
    [query.refetch],
  );

  const data = query.isError ? undefined : query.data;

  // Routine checking/working states report into the top-bar activity indicator
  // so they never push workspace content down. Blocking/actionable states
  // (required_input, blocked, failed, or status errors) stay in the banner.
  useEffect(() => {
    const active = (data ?? []).filter(
      (item) => item.state === "checking" || item.state === "working",
    );

    clearBackgroundActivitiesByPrefix("starter:");

    for (const item of active) {
      const firstLine = item.reason?.split("\n")[0]?.trim();

      setBackgroundActivity(`starter:${item.module}`, {
        title: item.title.trim() || "Starter",
        detail: firstLine || states[item.state].label,
        source: "starter",
      });
    }
  }, [data]);

  useEffect(() => () => clearBackgroundActivitiesByPrefix("starter:"), []);

  if (query.isError)
    return (
      <aside className="starter-readiness" aria-label="Starter setup">
        <div className="starter-readiness__card">
          <div className="starter-readiness__row" role="alert">
            <StatusIcon tone="warning" />
            <p className="starter-readiness__text">
              <span className="starter-readiness__subject">Setup status unavailable</span>
              <span className="starter-readiness__sentence">
                {" "}
                Checking again every few seconds.
              </span>
            </p>
            <div className="starter-readiness__actions">
              <Details summary="Details">
                <p className="starter-readiness__reason">{query.error.message}</p>
              </Details>
              <button type="button" className="button" onClick={() => void query.refetch()}>
                Retry now
              </button>
            </div>
          </div>
        </div>
      </aside>
    );

  const items =
    data?.filter(
      (item) => item.state !== "ready" && item.state !== "checking" && item.state !== "working",
    ) ?? [];

  if (!items.length) return null;

  return (
    <aside className="starter-readiness" aria-label="Starter setup">
      <div className="starter-readiness__card">
        {items.map((item) => (
          <StarterRow key={item.module} item={item} />
        ))}
      </div>
    </aside>
  );
}
