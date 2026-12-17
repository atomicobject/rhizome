import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowLeft, BookMarked, Eye, GitBranch, Search } from "lucide-react";
import { useCallback, useEffect, useId, useState } from "react";
import { FinderPalette, IS_MAC } from "../src/components/FinderPalette";
import { ActionLink, Glyph, ICON, Section } from "../src/components/WorkspaceHomeParts";
import { api, Failure, vaultPath, type Vault, type Status, type Note } from "./api";
import { ErrorNotice, useShortcut } from "./parts";

type Props = { vault: Vault; back: () => void; chatAvailable: boolean; save: (v: Vault) => void };

export function Reader({ vault, back, chatAvailable, save }: Props) {
  const visit = useId();
  const [epoch, refresh] = useState(0);
  const [blocked, block] = useState<Failure | null>(null);
  const path = vaultPath(vault.id);

  const status = useQuery({
    queryKey: ["status", vault.id, visit, epoch],
    enabled: !blocked,
    queryFn: ({ signal }) => api<Status>(path + "/status", signal),
    refetchInterval: 5000,
    refetchOnWindowFocus: "always",
  });

  const invalidate = useCallback((error: Failure) => {
    if (error.status === 409) refresh((n) => n + 1);

    if (error.status === 403 || error.status === 404) block(error);
  }, []);

  const snapshot = status.data;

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
          key={snapshot.generation}
          vault={vault}
          generation={snapshot.generation}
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
  invalidate: (error: Failure) => void;
};

function Snapshot({ vault, generation, invalidate, chatAvailable, save }: SnapshotProps) {
  const snapshotId = useId();
  const [finder, show] = useState(false);
  const [note, select] = useState<Note | null>(null);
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
        if (!scope.aborted && error instanceof Failure) invalidate(error);
        throw error;
      }
    },
    [vault.id, lifetime, generation, invalidate],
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
      request<{ content: string }>("read", { handle: note?.handle ?? "" }, signal),
  });

  const consent = useMutation({
    mutationFn: () =>
      api<Vault>(vaultPath(vault.id) + "/consent", lifetime.signal, { enabled: !vault.chat }),
    onSuccess: (updated) => {
      if (!lifetime.signal.aborted) save(updated);
    },
    onError: (error) => {
      if (!lifetime.signal.aborted && error instanceof Failure) invalidate(error);
    },
  });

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
        onOpen={(item) => select(item)}
        onClose={() => show(false)}
      />
      {!note ? (
        <p>Search for a note to read it here.</p>
      ) : content.isPending ? (
        <p>Opening note…</p>
      ) : content.isError ? (
        <>
          <ErrorNotice error={content.error} />
          <ActionLink onClick={() => content.refetch()}>Retry</ActionLink>
        </>
      ) : (
        <article>
          <h2>{note.path}</h2>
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
      <ErrorNotice error={chat.error} />
      {chat.isSuccess && <pre aria-live="polite">{chat.data.answer}</pre>}
    </form>
  );
}
