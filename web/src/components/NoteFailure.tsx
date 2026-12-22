import { CircleAlert, FileText, RotateCw } from "lucide-react";

type What = "note" | "record" | "section";

type FailureWords = { title: string; body: string };

/** What a target names. A record has a block id or a place in the file, and a section its heading. */
function targetKind(target: string): What {
  const [, fragment] = target.split("#", 2);

  if (!fragment) return "note";

  return /^(\^|item-|struct:|record)/.test(fragment) ? "record" : "section";
}

/** What went wrong, in the reader's words. The server's own words wait behind Details. */
export function failureWords(error: string, target: string): FailureWords {
  const what = targetKind(target);

  if (/ambiguous source span/i.test(error))
    return {
      title: "This link matches more than one record",
      body: "Two or more records in the note read the same, so Rhizome did not pick one for you. Open the note to find the one you want. A block id on the record gives it a link of its own.",
    };

  if (/did not resolve|not found|no such|404/i.test(error))
    return {
      title: `This ${what} is not here`,
      body: `Rhizome finds no ${what} at this address. It may have been moved, renamed, or deleted.`,
    };

  return {
    title: `This ${what} could not be opened`,
    body: "Rhizome could not read it. Nothing in the file has changed.",
  };
}

/** Why an edit was not saved, in the reader's words, where the server names its own parts. */
export function conflictWords(message: string): string {
  return /structural fingerprint|ambiguous source span/i.test(message)
    ? "This record changed in the file after you opened it, so the change was not saved."
    : message;
}

/** A note or a record that could not be read, and the ways on from here. */
export function NoteFailure({
  error,
  target,
  onRetry,
  onOpenNote,
}: {
  error: string;
  /** Where it was looked for: a note's path, and the part of it. */
  target: string;
  onRetry?: () => void;
  /** Opens the note the record is part of. */
  onOpenNote?: () => void;
}) {
  const { title, body } = failureWords(error, target);

  return (
    <div className="note-failure" role="alert">
      <h2 className="note-failure__title">
        <CircleAlert size={18} aria-hidden="true" />
        {title}
      </h2>
      <p>{body}</p>
      {target && <p className="note-failure__path">{target}</p>}
      <div className="note-failure__actions">
        {onRetry && (
          <button type="button" className="button" onClick={onRetry}>
            <RotateCw size={14} aria-hidden="true" />
            Retry
          </button>
        )}
        {onOpenNote && (
          <button type="button" className="button" onClick={onOpenNote}>
            <FileText size={14} aria-hidden="true" />
            Open the note
          </button>
        )}
      </div>
      <details className="note-failure__details">
        <summary>Details</summary>
        <code>{error}</code>
      </details>
    </div>
  );
}
