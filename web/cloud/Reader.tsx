import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowLeft, BookMarked, Eye, GitBranch, Search } from "lucide-react";
import { useCallback, useEffect, useId, useState } from "react";
import { FinderPalette, IS_MAC } from "../src/components/FinderPalette";
import { ActionLink, Glyph, ICON, Section } from "../src/components/WorkspaceHomeParts";
import { api, Failure, stableHandle, vaultPath, type Vault, type Status, type Note } from "./api";
import { ErrorNotice, useShortcut } from "./parts";

type Props = { vault: Vault; back: () => void; chatAvailable: boolean; save: (v: Vault) => void };

type Action = "search" | "read" | "chat" | "consent";

type Selection = {
  handle: string;
  path: string | null;
  generation: number;
  revision: string;
};

type SelectedNote = {
  handle: string;
  path: string | null;
};

function headingFromContent(text: string): string | null {
  let body = text.replace(/^\uFEFF/, "");

  if (body.startsWith("---\n") || body.startsWith("---\r\n")) {
    const close = body.search(/\r?\n---(?:\r?\n|$)/);

    if (close > 0) body = body.slice(close).replace(/^\r?\n---(?:\r?\n|$)/, "");
  }

  for (const line of body.split(/\r?\n/)) {
    const trimmed = line.trim();

    if (!trimmed) continue;
    const match = /^#\s+(.+)$/.exec(trimmed);

    if (!match) return null;
    const title = match[1].replace(/\s+#+$/, "").trim();

    return title && !/^#+$/.test(title) ? title : null;
  }

  return null;
}

export function Reader({ vault, back, chatAvailable, save }: Props) {
  const visit = useId();
  const [epoch, refresh] = useState(0);
  const [blocked, block] = useState<Failure | null>(null);
  const [selected, setSelected] = useState<Selection | null>(null);
  const [conflict, setConflict] = useState<{ generation: number; revision: string } | null>(null);
  const path = vaultPath(vault.id);

  const status = useQuery({
    queryKey: ["status", vault.id, visit, epoch],
    enabled: !blocked,
    queryFn: ({ signal }) => api<Status>(path + "/status", signal),
    refetchInterval: 5000,
    refetchOnWindowFocus: "always",
  });

  const invalidate = useCallback(
    (error: Failure, action: Action, failedGeneration: number, failedRevision: string) => {
      if (error.status === 409) {
        setConflict({ generation: failedGeneration, revision: failedRevision });
        refresh((n) => n + 1);

        return;
      }

      if (
        error.status === 403 ||
        (error.status === 404 && action !== "read" && action !== "chat")
      ) {
        setSelected(null);
        setConflict(null);
        block(error);
      }
    },
    [],
  );

  const selectNote = useCallback((next: Selection) => {
    setSelected(next);
    setConflict(null);
  }, []);

  const snapshot = status.data;
  const revision = snapshot?.revision ?? "";

  const authLost =
    !!blocked ||
    (status.isError &&
      status.error instanceof Failure &&
      (status.error.status === 401 || status.error.status === 403 || status.error.status === 404));

  const ready =
    !blocked && !status.isError && !!snapshot && !snapshot.stale && !!snapshot.generation;

  const sameConflicted =
    ready &&
    conflict !== null &&
    conflict.generation === snapshot.generation &&
    conflict.revision === revision;

  const activeSelection: SelectedNote | null =
    ready && selected && !sameConflicted
      ? {
          handle: selected.handle,
          path:
            selected.generation === snapshot.generation && selected.revision === revision
              ? selected.path
              : null,
        }
      : null;

  useEffect(() => {
    if (authLost) {
      setSelected(null);
      setConflict(null);

      return;
    }

    if (!ready) return;

    if (sameConflicted) {
      setSelected(null);
      setConflict(null);

      return;
    }

    if (conflict) setConflict(null);

    if (
      selected &&
      selected.path !== null &&
      (selected.generation !== snapshot.generation || selected.revision !== revision)
    ) {
      setSelected({
        handle: selected.handle,
        path: null,
        generation: snapshot.generation,
        revision,
      });
    }
  }, [authLost, ready, sameConflicted, conflict, selected, snapshot?.generation, revision]);

  return (
    <main className="workspace-home__body vault-reader">
      <div className="reader-nav">
        <ActionLink onClick={back}>
          <ArrowLeft {...ICON} /> My vaults
        </ActionLink>
        <span>
          <Eye {...ICON} /> Read-only
        </span>
      </div>
      <h1>
        <span className={"mark tone-" + (vault.id.charCodeAt(0) % 5)}>
          <Glyph icon={BookMarked} />
        </span>
        {vault.name}
      </h1>
      <div className="reader-source">
        <span>{vault.path}</span>
        <span>
          <GitBranch {...ICON} size={14} />
          {vault.branch}
        </span>
        {!blocked && status.isSuccess && <span>{snapshot?.revision?.slice(0, 8)}</span>}
      </div>
      {blocked || status.isError ? (
        <>
          <ErrorNotice error={blocked || status.error} />
          <ActionLink
            onClick={() => {
              block(null);
              refresh((n) => n + 1);
            }}
          >
            Retry
          </ActionLink>
        </>
      ) : !snapshot ? (
        <p role="status">Checking vault…</p>
      ) : snapshot.stale || !snapshot.generation ? (
        <p role="status">{snapshot.reason || "Waiting for the latest index…"}</p>
      ) : (
        <Snapshot
          key={snapshot.generation + ":" + revision}
          vault={vault}
          generation={snapshot.generation}
          revision={revision}
          note={activeSelection}
          onSelect={selectNote}
          invalidate={invalidate}
          chatAvailable={chatAvailable}
          save={save}
        />
      )}
    </main>
  );
}

type SnapshotProps = Omit<Props, "back"> & {
  generation: number;
  revision: string;
  note: SelectedNote | null;
  onSelect: (next: Selection) => void;
  invalidate: (error: Failure, action: Action, generation: number, revision: string) => void;
};

function Snapshot({
  vault,
  generation,
  revision,
  note,
  onSelect,
  invalidate,
  chatAvailable,
  save,
}: SnapshotProps) {
  const snapshotId = useId();
  const [finder, show] = useState(false);
  const [lifetime] = useState(() => new AbortController());
  useEffect(() => () => lifetime.abort(), [lifetime]);
  useShortcut("k", () => show(true));

  const request = useCallback(
    async <T,>(
      action: "search" | "read" | "chat",
      body: Record<string, string>,
      signal?: AbortSignal,
    ) => {
      const scope = signal ? AbortSignal.any([signal, lifetime.signal]) : lifetime.signal;

      try {
        const result = await api<T & { generation: number }>(
          vaultPath(vault.id) + "/" + action,
          scope,
          { generation, ...body },
        );

        scope.throwIfAborted();

        if (result.generation !== generation) throw new Failure(409);

        return result;
      } catch (error) {
        if (!scope.aborted && error instanceof Failure)
          invalidate(error, action, generation, revision);
        throw error;
      }
    },
    [vault.id, lifetime, generation, revision, invalidate],
  );

  const search = useCallback(
    async (query: string, signal: AbortSignal) => {
      if (!query.trim()) return [];

      const { results } = await request<{ results: Note[] }>(
        "search",
        { query: query.trim() },
        signal,
      );

      return (results ?? []).map((item) => ({
        ...item,
        id: item.handle,
        title: item.path.split("/").pop() || item.path,
        kind: "note" as const,
        titleMatches: [],
        pathMatches: [],
      }));
    },
    [request],
  );

  const content = useQuery({
    queryKey: ["read", snapshotId, note?.handle],
    enabled: !!note,
    queryFn: ({ signal }) =>
      request<{ content: string; path?: string }>("read", { handle: note?.handle ?? "" }, signal),
  });

  const consent = useMutation({
    mutationFn: () =>
      api<Vault>(vaultPath(vault.id) + "/consent", lifetime.signal, { enabled: !vault.chat }),
    onSuccess: (updated) => {
      if (!lifetime.signal.aborted) save(updated);
    },
    onError: (error) => {
      if (!lifetime.signal.aborted && error instanceof Failure)
        invalidate(error, "consent", generation, revision);
    },
  });

  const removed =
    content.isError && content.error instanceof Failure && content.error.status === 404;

  const title = content.isSuccess
    ? note?.path || content.data.path || headingFromContent(content.data.content)
    : null;

  return (
    <>
      <button className="button search-notes" onClick={() => show(true)}>
        <Search {...ICON} />
        Search notes <kbd>{IS_MAC ? "⌘K" : "Ctrl+K"}</kbd>
      </button>
      <FinderPalette
        open={finder}
        label="Search notes"
        placeholder="Search this vault…"
        search={search}
        emptyText={() => "No matching notes."}
        onOpen={(item) =>
          onSelect({
            handle: stableHandle(item.handle),
            path: item.path,
            generation,
            revision,
          })
        }
        onClose={() => show(false)}
      />
      {!note ? (
        <p>Search for a note to read it here.</p>
      ) : content.isPending ? (
        <p>Opening note…</p>
      ) : removed ? (
        <p role="status">This note is no longer available in this revision.</p>
      ) : content.isError ? (
        <>
          <ErrorNotice error={content.error} />
          <ActionLink onClick={() => content.refetch()}>Retry</ActionLink>
        </>
      ) : (
        <article>
          {title ? (
            <h2>{title}</h2>
          ) : (
            <p className="note-label" role="status">
              Note path unavailable for this revision.
            </p>
          )}
          <pre>{content.data.content}</pre>
        </article>
      )}
      {(chatAvailable || vault.chat) && (
        <Section
          title="Sol Medium"
          action={
            <button
              className="button"
              disabled={consent.isPending}
              onClick={() => consent.mutate()}
            >
              {vault.chat ? "Disable chat" : "Enable chat"}
            </button>
          }
        >
          <p>
            When you ask, Rhizome sends your question and the selected note to Sol Medium. Each
            question stands alone. Sol can’t use tools or change your vault. This setting applies
            only to you in this vault.
          </p>
          <ErrorNotice error={consent.error} />
          {!chatAvailable ? (
            <p>Chat is unavailable.</p>
          ) : (
            vault.chat &&
            !consent.isPending &&
            note &&
            content.isSuccess && (
              <Question
                key={note.handle}
                send={(question, signal) =>
                  request<{ answer: string }>("chat", { handle: note.handle, question }, signal)
                }
              />
            )
          )}
        </Section>
      )}
    </>
  );
}

function Question({
  send,
}: {
  send: (question: string, signal: AbortSignal) => Promise<{ answer: string }>;
}) {
  const [text, edit] = useState("");
  const [lifetime] = useState(() => new AbortController());
  useEffect(() => () => lifetime.abort(), [lifetime]);
  const chat = useMutation({ mutationFn: (question: string) => send(question, lifetime.signal) });

  return (
    <form
      className="question"
      onSubmit={(e) => {
        e.preventDefault();

        if (text.trim() && !chat.isPending) chat.mutate(text.trim());
      }}
    >
      <label>
        Ask about this note
        <textarea
          rows={3}
          disabled={chat.isPending}
          value={text}
          onChange={(e) => {
            chat.reset();
            edit(e.target.value);
          }}
        />
      </label>
      <button className="button button--primary" disabled={!text.trim() || chat.isPending}>
        {chat.isPending ? "Asking…" : "Ask Sol"}
      </button>
      {chat.error instanceof Failure && chat.error.status === 404 ? (
        <p role="alert">This note is no longer available in this revision.</p>
      ) : (
        <ErrorNotice error={chat.error} />
      )}
      {chat.isSuccess && <pre aria-live="polite">{chat.data.answer}</pre>}
    </form>
  );
}
