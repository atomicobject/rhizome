// The notes outside a group's records that link with them, as Overview lists them.
import { openNote } from "@rhizome/kit";

import type { Boundary } from "./activity.ts";
import { outsideLabel, plural, readableTitle } from "./briefing-parts.tsx";
import type { GroupModel } from "./model.ts";

export { outsideLabel };

const folderOf = (path: string) => path.split("/").slice(0, -1).join("/");

/** A label at the start of a line, in sentence case: "Technical spec". */
const sentence = (label: string) => label.charAt(0).toUpperCase() + label.slice(1);

export type OutsideNotesProps = {
  model: GroupModel;
  outside: Boundary;
  title: string;
  info: string;
  empty: string;
  /** Notes listed before "Show N more". */
  limit?: number;
};

export function OutsideNoteRows({ model, notes }: { model: GroupModel; notes: Boundary["notes"] }) {
  return (
    <ul className="gv-list gv-changes">
      {notes.map((note) => {
        // A timestamped file name reads by its slug; the file name stays as evidence.
        const readable = readableTitle(note.title);
        const folder = folderOf(note.path);

        return (
          <li key={note.path} className="gv-change">
            <span className="gv-change-main">
              <button
                type="button"
                className="gv-inline gv-change-title"
                title={note.path}
                onClick={() => openNote(note.path)}
              >
                {readable ?? note.title}
              </button>
              <span className="gv-change-meta">
                {sentence(outsideLabel(model, note.type, 1))}
                {(readable || folder) && (
                  <>
                    {" · "}
                    <span className="gv-path">{readable ? note.path : `${folder}/`}</span>
                  </>
                )}
              </span>
            </span>
            <span className="gv-change-age">
              {note.touches.length}
              <span className="sr-only">
                {" "}
                linked {plural(note.touches.length, "record", "records")}
              </span>
            </span>
          </li>
        );
      })}
    </ul>
  );
}
