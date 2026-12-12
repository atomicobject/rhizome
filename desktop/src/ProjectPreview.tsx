import { useEffect, useMemo, useState } from "react";
import { failure, request, type Failure, type PreviewNote, type ProjectSnapshot } from "./api";
import "./ProjectPreview.css";

type State =
  | { phase: "loading" }
  | { phase: "untrusted" }
  | { phase: "failed"; failure: Failure }
  | { phase: "ready"; snapshot: ProjectSnapshot };

/** The text around the first match of `query`, or the start of the note. */
function excerpt(note: PreviewNote, query: string) {
  const at = query ? note.text.toLowerCase().indexOf(query) : -1;
  const start = Math.max(0, at - 40);
  return (start > 0 ? "…" : "") + note.text.slice(start, start + 120).replace(/\s+/g, " ");
}

/** A read-only look at a worktree's own notes and the local files they link
 * to, before any setup. The snapshot lives in this component's state and is
 * gone when it unmounts. Setup and comparison stay available in every state. */
export function ProjectPreview({
  repository,
  worktree,
  onSetup,
  onCompare,
  onTrusted,
}: {
  /** The saved repository's id. */
  repository: string;
  /** The worktree's canonical path. */
  worktree: string;
  onSetup: () => void;
  onCompare: () => void;
  /** Called after the user trusts the folder here, so the caller can refresh. */
  onTrusted?: () => void;
}) {
  const [state, setState] = useState<State>({ phase: "loading" });
  const [attempt, setAttempt] = useState(0);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState("");
  const name = worktree.split(/[\\/]/).filter(Boolean).pop() ?? worktree;

  useEffect(() => {
    let current = true;
    setState({ phase: "loading" });
    request("preview", { id: repository, worktree }).then(
      (snapshot) => {
        if (!current) return;
        setState({ phase: "ready", snapshot });
        setSelected(
          (
            snapshot.notes.find((note) => note.links?.some((link) => link.kind === "code")) ??
            snapshot.notes.find((note) => note.links?.length) ??
            snapshot.notes[0]
          )?.path ?? "",
        );
      },
      (error: unknown) => {
        if (!current) return;
        const problem = failure(error);
        setState(
          problem.code === "trust_required"
            ? { phase: "untrusted" }
            : { phase: "failed", failure: problem },
        );
      },
    );
    return () => {
      current = false;
    };
  }, [repository, worktree, attempt]);

  const notes = state.phase === "ready" ? state.snapshot.notes : undefined;
  const needle = query.trim().toLowerCase();
  const visible = useMemo(
    () =>
      (notes ?? []).filter((note) =>
        `${note.title}\n${note.path}\n${note.text}`.toLowerCase().includes(needle),
      ),
    [notes, needle],
  );
  const note = visible.find((candidate) => candidate.path === selected) ?? visible[0];

  function trust() {
    setState({ phase: "loading" });
    request("trust", { id: repository, worktree }).then(
      () => {
        onTrusted?.();
        setAttempt((count) => count + 1);
      },
      (error: unknown) => setState({ phase: "failed", failure: failure(error) }),
    );
  }

  return (
    <section className="project-preview" aria-labelledby="project-preview-title">
      <header className="preview-bar">
        <div className="preview-identity">
          <h1 id="project-preview-title">{name}</h1>
          <p className="path">{worktree}</p>
        </div>
        <span className="preview-badge">Read-only preview</span>
        <input
          type="search"
          aria-label={`Search notes in ${name}`}
          placeholder="Search notes"
          spellCheck={false}
          disabled={!notes?.length}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      </header>

      {state.phase === "loading" && (
        <p className="preview-message" role="status">
          Reading notes in {name}…
        </p>
      )}
      {state.phase === "untrusted" && (
        <div className="preview-message">
          <h2>Trust {name}?</h2>
          <p>
            Rhizome can run the version this folder selects. Only continue if you trust its source.
          </p>
          <p className="hint">
            This computer remembers your choice for this copy of {name}. The preview reads notes and
            code locally without changing project files.
          </p>
          <button className="primary" onClick={trust}>
            Trust and preview
          </button>
        </div>
      )}
      {state.phase === "failed" && (
        <div className="preview-message" role="alert">
          <h2>The preview is unavailable</h2>
          <p>{state.failure.message}</p>
          <p className="hint">No files changed. You can still set up search or compare starters.</p>
          <button onClick={() => setAttempt((count) => count + 1)}>Try again</button>
        </div>
      )}
      {notes?.length === 0 &&
        state.phase === "ready" &&
        (state.snapshot.truncated ? (
          <div className="preview-message">
            <h2>Preview incomplete</h2>
            <p>
              Rhizome couldn’t finish reading this folder. Check file access or try a smaller
              folder.
            </p>
            <button onClick={() => setAttempt((count) => count + 1)}>Try again</button>
          </div>
        ) : (
          <div className="preview-message">
            <h2>No notes found in {name}</h2>
            <p>
              Rhizome looked for Markdown files outside hidden and ignored folders and found none.
              Setup still works, and search fills in as you add notes.
            </p>
          </div>
        ))}
      {state.phase === "ready" && notes && notes.length > 0 && (
        <div className="preview-columns">
          <nav aria-label="Notes">
            <p className="hint" aria-live="polite">
              {needle
                ? `${visible.length} of ${notes.length} notes match`
                : `${notes.length} ${notes.length === 1 ? "note" : "notes"}`}
              {state.snapshot.truncated && ". Preview incomplete. Some files may be missing."}
            </p>
            <ul>
              {visible.map((candidate) => (
                <li key={candidate.path}>
                  <button
                    aria-current={candidate === note ? "true" : undefined}
                    onClick={() => setSelected(candidate.path)}
                  >
                    <strong>{candidate.title}</strong>
                    <span className="path">{candidate.path}</span>
                    {needle && (
                      <span className="preview-excerpt">{excerpt(candidate, needle)}</span>
                    )}
                  </button>
                </li>
              ))}
            </ul>
          </nav>
          {note ? (
            <>
              <article aria-labelledby="project-preview-note">
                <h2 id="project-preview-note">{note.title}</h2>
                <p className="path">{note.path}</p>
                <pre className="preview-text">{note.text}</pre>
                {note.clipped && <p className="hint">This is the start of a longer note.</p>}
              </article>
              <aside aria-labelledby="project-preview-links">
                <h2 id="project-preview-links">Connections</h2>
                {note.linksClipped && (
                  <p className="hint">Showing the first {note.links?.length} connections.</p>
                )}
                {note.links?.length ? (
                  <ul>
                    {note.links.map((link) => {
                      const target = notes.find((candidate) => candidate.path === link.path);
                      return (
                        <li key={link.path}>
                          {target ? (
                            <button
                              className="link-button"
                              onClick={() => {
                                setQuery("");
                                setSelected(target.path);
                              }}
                            >
                              {target.title}
                            </button>
                          ) : null}
                          <span className="path">
                            {link.path}
                            {link.line ? `:${link.line}` : ""}
                          </span>
                          {link.snippet && <pre className="preview-snippet">{link.snippet}</pre>}
                          {link.kind === "code" && !link.snippet && (
                            <span className="hint">Code unavailable in this preview.</span>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                ) : (
                  <p className="hint">
                    No connections found in this preview. Rhizome follows Markdown links and
                    wikilinks to files it can read here.
                  </p>
                )}
              </aside>
            </>
          ) : (
            <p className="preview-message" role="status">
              No notes match “{query.trim()}”.
            </p>
          )}
        </div>
      )}

      <footer className="preview-foot">
        <div>
          <h2>Keep search up to date</h2>
          <p>
            {notes
              ? "Search notes and code as they change, or compare ways to organize knowledge and plan changes."
              : "Start with local search or compare Knowledge Base and Agentic Engineering. Review the files before setup."}
          </p>
        </div>
        <button className="primary" onClick={onSetup}>
          Review setup…
        </button>
        <button onClick={onCompare}>Compare starters</button>
      </footer>
    </section>
  );
}
