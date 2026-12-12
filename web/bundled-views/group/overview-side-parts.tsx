import { openNote, openSearch, openView } from "@rhizome/kit";
import { OutsideNoteRows, outsideLabel, type OutsideNotesProps } from "./briefing-activity.tsx";
import { Block, MoreToggle, plural } from "./briefing-parts.tsx";
import type { GroupModel } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

export function OutsideNotes({ model, outside, title, info, empty, limit = 3 }: OutsideNotesProps) {
  const expanded = useRememberedOpen("briefing.expanded");
  const open = expanded.isOpen("outside", false);
  const setOpen = (next: boolean) => expanded.setOpen("outside", next);
  const shown = open ? outside.notes : outside.notes.slice(0, limit);

  return (
    <Block
      title={title}
      count={`${outside.incomplete ? "at least " : ""}${outside.notes.length} ${plural(outside.notes.length, "note", "notes")}`}
      info={{
        text: `${info}${
          outside.incomplete
            ? " More notes may link to this group than are listed. Viewed records and their links are limited."
            : ""
        }`,
        display: "title",
      }}
    >
      {outside.byType.length > 0 && (
        <p className="gv-outsum">
          {outside.byType.map((entry) => (
            <span key={entry.type ?? ""}>
              <b>{entry.count}</b> {outsideLabel(model, entry.type, entry.count)}
            </span>
          ))}
        </p>
      )}
      {outside.notes.length === 0 && <p className="gv-quiet">{empty}</p>}
      <OutsideNoteRows model={model} notes={shown} />
      <div className="gv-outside-actions">
        {outside.notes.length > limit &&
          (!open && limit === 0 ? (
            <button type="button" className="gv-link" onClick={() => setOpen(true)}>
              Show {outside.notes.length} {plural(outside.notes.length, "note", "notes")}
            </button>
          ) : (
            <MoreToggle
              hidden={outside.notes.length - limit}
              open={open}
              onToggle={() => setOpen(!open)}
            />
          ))}
        {outside.incomplete && (
          <>
            {outside.notes.length > limit && <span aria-hidden="true"> · </span>}
            <button type="button" className="gv-link" onClick={() => openSearch({ folder: "" })}>
              Search all notes
            </button>
          </>
        )}
      </div>
    </Block>
  );
}

export function GuideAndViews({ model }: { model: GroupModel }) {
  const { guide, views } = model;

  return (
    <Block title="Guide and views" className="gv-overview-guide">
      {!guide && !views.length && (
        <span className="gv-quiet">No guide note or authored views.</span>
      )}
      {guide && (
        <>
          <button
            type="button"
            className="gv-link"
            title={guide.summary || undefined}
            onClick={() => openNote(guide.path)}
          >
            {guide.title}
          </button>
          <span className="gv-sub">
            Guide shared by {guide.sharedBy} of {model.members.length}{" "}
            {plural(model.members.length, "type", "types")}
          </span>
        </>
      )}
      {views.map((view) => (
        <button
          key={view.id}
          type="button"
          className="gv-link"
          title={view.description || undefined}
          onClick={() => openView(view.id, { kind: "group", group: model.name })}
        >
          {view.name}
        </button>
      ))}
    </Block>
  );
}
