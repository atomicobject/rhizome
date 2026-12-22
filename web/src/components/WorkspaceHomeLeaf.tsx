// What Home shows beside its list: a note with its fields and text, the notes
// saved together, or one kind of problem. Each reads only what it shows, once
// its row is open.
import {
  ArrowUpRight,
  Bookmark,
  BookmarkCheck,
  BookOpen,
  Check,
  FolderOpen,
  Layers2,
} from "lucide-react";
import { useMemo, type ReactNode } from "react";
import type { Components } from "react-markdown";

import { ApiError } from "../api/client";
import type { NodePreviewField, ValidationIssueGroup } from "../api/types";
import type { FileView } from "../api/types";
import { convertWikilinks, buildNoteWebHref, resolveRenderedLinkTarget } from "../lib/content";
import { typeAccentColor } from "../lib/typeAccent";
import { sendToChatPane } from "./ChatDrawer";
import { Ask, Leaf, LeafAction, Mark, SectionBody, sectionStatus } from "./ledger";
import { Markdown } from "./markdown/Markdown";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import { StatusIcon, StatusMark } from "./StatusMark";
import { useNoteFacts, useNoteText } from "./useWorkspaceHomeData";
import { checkLabel, issueHelp, issueLabel } from "./validation/issueLabels";
import type { HomeContext } from "./WorkspaceHome";
import {
  HomeIcon,
  NoteItems,
  NotePicker,
  TextButton,
  citeNote,
  folderOf,
  pinHint,
  pinsFull,
  type ListedNote,
} from "./WorkspaceHomeParts";
import {
  byType,
  clockTime,
  composition,
  noteText,
  plural,
  shortDate,
  type HomeNote,
  type SavedEvent,
} from "./workspaceHomeModel";

/** Fields a leaf shows; the note's own page has the rest. */
const FACTS = 6;

const isMarkdown = (path: string) => /\.(md|markdown)$/i.test(path);

/** One note: what it is, its summary and key fields, and the start of its text. */
export function NoteLeaf({
  note,
  guide = false,
  context,
  onPickGuide,
  onCaughtUp,
  children,
}: {
  note: ListedNote;
  guide?: boolean;
  context: HomeContext;
  /** Offers to choose the guide: another one here, or this note where the vault has none. */
  onPickGuide?: () => void;
  onCaughtUp?: () => void;
  /** Sections before the text, such as the areas inside an area. */
  children?: ReactNode;
}) {
  const { home, open, togglePin } = context;
  const { path, type } = note;
  const facts = useNoteFacts(type ? path : null);
  const file = useNoteText(isMarkdown(path) ? path : null);
  const gone = file.error instanceof ApiError && file.error.status === 404;
  const pinned = context.pinned.has(path);
  const typeLabel = facts.data?.typeLabel ?? home.typeLabel(type);
  const changed = note.updatedAt ?? (facts.data?.updatedAt ? facts.data.updatedAt * 1000 : null);

  return (
    <Leaf
      className="workspace-home__leaf"
      data-rhizome-cite={citeNote(note, typeLabel)}
      kind={
        guide ? (
          <>
            <HomeIcon icon={BookOpen} />
            Guide
            <code>{path}</code>
          </>
        ) : type ? (
          <>
            <Mark kind="type" color={typeAccentColor(type)} label={typeLabel ?? type} showLabel />
            {facts.data?.identifier && <code>{facts.data.identifier}</code>}
          </>
        ) : (
          <>
            {type === null && <Mark kind="type" fill="ring" label="No type" />}
            {folderOf(path) ? (
              <>
                Note in <code>{folderOf(path)}</code>
              </>
            ) : (
              "Note in the top folder"
            )}
          </>
        )
      }
      aside={
        changed !== null &&
        !home.fresh && (
          <time
            dateTime={new Date(changed).toISOString()}
            title={new Date(changed).toLocaleString()}
          >
            Changed {shortDate(changed, context.now)}
          </time>
        )
      }
      title={note.title}
      lead={facts.data?.summary}
      partial={facts.isError && "This note's fields could not be read."}
      onRetry={() => void facts.refetch()}
      facts={(facts.data?.fields ?? []).slice(0, FACTS).map((field) => ({
        label: field.label,
        value: <FieldValue field={field} from={path} context={context} />,
      }))}
      actions={
        <>
          <LeafAction
            icon={<HomeIcon icon={ArrowUpRight} />}
            shortcut="Enter"
            href={buildNoteWebHref(path)}
            onOpen={(options) => open(path, options)}
          >
            Open
          </LeafAction>
          {home.canPin && !guide && (
            <LeafAction
              icon={<Bookmark aria-hidden="true" fill={pinned ? "currentColor" : "none"} />}
              shortcut="P"
              disabled={!pinned && pinsFull(context)}
              onClick={() => togglePin(note)}
            >
              <span title={pinned ? undefined : pinHint(context)}>{pinned ? "Unpin" : "Pin"}</span>
            </LeafAction>
          )}
          {onCaughtUp && (
            <LeafAction icon={<HomeIcon icon={BookmarkCheck} />} shortcut="M" onClick={onCaughtUp}>
              <span title="You have read every change up to this one">Caught up</span>
            </LeafAction>
          )}
          {home.canPin && onPickGuide && (
            <LeafAction icon={<HomeIcon icon={BookOpen} />} onClick={onPickGuide}>
              {guide ? "Use another guide" : "Use as guide"}
            </LeafAction>
          )}
          <Ask text={`About "${note.title}" (${path}): `} send={sendToChatPane} />
        </>
      }
    >
      {children}
      {isMarkdown(path) ? (
        <SectionBody
          status={gone ? undefined : sectionStatus(file)}
          empty={gone && "This note is no longer in the vault. It may have moved."}
          what="the note's text"
        >
          {() => file.data && <NoteText file={file.data} context={context} />}
        </SectionBody>
      ) : (
        <p className="rz-quiet workspace-home__text">Open this page to read it.</p>
      )}
    </Leaf>
  );
}

function FieldValue({
  field,
  from,
  context,
}: {
  field: NodePreviewField;
  from: string;
  context: HomeContext;
}) {
  if (field.kind === "enum" && /status|stage|state/i.test(field.name) && field.values.length === 1)
    return <StatusMark label={sentenceCase(field.values[0].text)} />;

  return (
    <>
      {field.values.map((value, index) => (
        <span key={`${value.text}-${index}`}>
          {index > 0 && ", "}
          {field.kind === "link" && value.target ? (
            <NoteLinkPreview
              target={value.target}
              from={from}
              open={(target, mode) => context.open(target, { beside: mode === "beside" })}
            >
              {value.text}
            </NoteLinkPreview>
          ) : (
            value.text
          )}
        </span>
      ))}
      {field.truncated ? ` and ${field.truncated} more` : null}
    </>
  );
}

const sentenceCase = (word: string) =>
  word.charAt(0).toUpperCase() + word.slice(1).replace(/[-_]/g, " ").toLowerCase();

// Rhizome resolves note links itself. Module-level so the memoized Markdown sees a stable prop.
const keepUrl = (url: string) => url;

/** Where a link in a note's text leads: another note, or a heading in the note itself. */
function linkTarget(href: string | undefined, file: FileView, wholeNotesOnly: boolean) {
  const target = href?.startsWith("#")
    ? `${file.path}${href}`
    : resolveRenderedLinkTarget(href, file);

  // A vault without a schema opens whole notes only, so a heading there would open an error.
  return target && wholeNotesOnly ? target.split("#")[0] : target;
}

/** The start of a note as it reads, with its links working. */
function NoteText({ file, context }: { file: FileView; context: HomeContext }) {
  const { open } = context;
  const { wholeNotesOnly } = context.home;
  const { text, cut } = useMemo(() => noteText(file.content ?? ""), [file.content]);
  const markdown = useMemo(() => convertWikilinks(text), [text]);

  const components = useMemo<Components>(
    () => ({
      // The leaf's title is the h2 above these.
      h1: "h3",
      h2: "h3",
      h3: "h4",
      h4: "h5",
      // A relative image has no address here; the note's own page shows it.
      img: () => null,
      a: ({ href, children }) => {
        const target = linkTarget(href, file, wholeNotesOnly);

        if (target)
          return (
            <NoteLinkPreview
              target={target}
              from={file.path}
              open={(path, mode) => open(path, { beside: mode === "beside" })}
            >
              {children}
            </NoteLinkPreview>
          );

        return /^[a-z][a-z0-9+.-]*:/i.test(href ?? "") ? (
          <a href={href} target="_blank" rel="noreferrer">
            {children}
          </a>
        ) : (
          <>{children}</>
        );
      },
    }),
    [file, open, wholeNotesOnly],
  );

  if (!markdown) return <p className="rz-quiet workspace-home__text">This note has no text yet.</p>;

  return (
    <div className="workspace-home__text">
      <Markdown urlTransform={keepUrl} components={components} skipHtml>
        {markdown}
      </Markdown>
      {cut && (
        <p className="rz-quiet">
          The note goes on.{" "}
          <TextButton onClick={() => open(file.path, { beside: false })}>Read the rest</TextButton>
        </p>
      )}
    </div>
  );
}

/** How many saved notes a chat request names. */
const ASK_NOTES = 20;

/** Notes saved together, each a link, by type. Only file times put them here. */
export function TogetherLeaf({
  event,
  context,
  onCaughtUp,
}: {
  event: SavedEvent;
  context: HomeContext;
  onCaughtUp?: () => void;
}) {
  const { home, open, now } = context;
  const { notes } = event;
  const when = event.at === null ? "" : `${shortDate(event.at, now)}, ${clockTime(event.at)}`;
  const typed = notes.some((note) => note.type);

  return (
    <Leaf
      className="workspace-home__leaf"
      kind={
        <>
          <HomeIcon icon={Layers2} />
          Saved together
        </>
      }
      aside={when}
      sentence
      title={`${plural(notes.length, "note")} saved together`}
      lead={
        <span className="workspace-home__muted">
          {typed && `${sentenceStart(composition(notes, home.names))}. `}
          Their files were saved within a minute of each other, as a commit, a pull or a formatter
          does.
        </span>
      }
      facts={byType(notes).map(([type, members]) => ({
        label: type === null ? "No type" : sentenceStart(home.names.get(type)?.plural ?? type),
        count: members.length,
        value: <NoteItems notes={members} context={context} />,
      }))}
      actions={
        <>
          <LeafAction
            icon={<HomeIcon icon={ArrowUpRight} />}
            shortcut="Enter"
            href={buildNoteWebHref(notes[0].path)}
            onOpen={(options) => open(notes[0].path, options)}
          >
            Open the first
          </LeafAction>
          {onCaughtUp && (
            <LeafAction icon={<HomeIcon icon={BookmarkCheck} />} shortcut="M" onClick={onCaughtUp}>
              <span title="You have read every change up to this one">Caught up</span>
            </LeafAction>
          )}
          <Ask
            text={[
              `What changed in these notes, saved together on ${when}?`,
              ...notes.slice(0, ASK_NOTES).map((note) => `- ${note.path}`),
              ...(notes.length > ASK_NOTES ? [`and ${notes.length - ASK_NOTES} more`] : []),
            ].join("\n")}
            label="Ask what changed"
            send={sendToChatPane}
          />
        </>
      }
    />
  );
}

const sentenceStart = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

/** One kind of problem the last check found. */
export type Finding = ValidationIssueGroup & { id: string; title: string };

export const findingOf = (group: ValidationIssueGroup): Finding => ({
  ...group,
  id: `problem:${[group.check, group.code ?? "", group.variant?.key ?? ""].join("/")}`,
  title: [issueLabelOf(group), group.variant?.label].filter(Boolean).join(": "),
});

const issueLabelOf = (group: ValidationIssueGroup) =>
  group.code ? issueLabel(group.code) : sentenceStart(checkLabel(group.check));

export function FindingLeaf({
  finding,
  checked,
  context,
}: {
  finding: Finding;
  checked: string;
  context: HomeContext;
}) {
  const help = issueHelp(finding.code);

  return (
    <Leaf
      className="workspace-home__leaf"
      kind={
        <>
          <StatusIcon tone="risk" />
          Problem
        </>
      }
      aside={checked}
      sentence
      title={finding.title}
      lead={help?.meaning}
      facts={[
        { label: "Found", value: plural(finding.issueCount, "problem") },
        { label: "Where", value: plural(finding.affectedFileCount, "file") },
        { label: "To fix", value: help?.fix },
        {
          label: "Ready fixes",
          value:
            finding.applicableRepairCount > 0 &&
            `Problems can apply ${finding.applicableRepairCount === finding.issueCount ? "all of them" : `${finding.applicableRepairCount} of them`} for you.`,
        },
      ]}
      actions={
        <>
          <LeafAction
            icon={<HomeIcon icon={ArrowUpRight} />}
            shortcut="Enter"
            onClick={() =>
              context.services.onOpenIssues?.({
                kind: "group",
                check: finding.check,
                code: finding.code ?? "",
                variant: finding.variant?.key ?? "",
              })
            }
          >
            Open in Problems
          </LeafAction>
          <Ask
            text={`How should we fix the ${plural(finding.issueCount, "problem")} of the kind "${finding.title}" in this vault? `}
            label="Ask how to fix"
            send={sendToChatPane}
          />
        </>
      }
    />
  );
}

/** Chooses the note that introduces the vault. */
export function GuidePicker({
  current,
  onChoose,
  onCancel,
}: {
  current: HomeNote | null;
  /** Null turns the guide off. */
  onChoose: (note: HomeNote | null) => void;
  onCancel: () => void;
}) {
  return (
    <Leaf
      className="workspace-home__leaf"
      kind={
        <>
          <HomeIcon icon={BookOpen} />
          Guide
        </>
      }
      sentence
      title="Choose the note that introduces this vault"
      lead={
        <span className="workspace-home__muted">
          It stays first on Home, for you. Everyone else keeps their own.
        </span>
      }
      actions={
        <>
          <LeafAction icon={<HomeIcon icon={Check} />} onClick={onCancel}>
            {current ? `Keep ${current.title}` : "Cancel"}
          </LeafAction>
          {current && (
            <LeafAction icon={<HomeIcon icon={FolderOpen} />} end onClick={() => onChoose(null)}>
              Use no guide
            </LeafAction>
          )}
        </>
      }
    >
      <NotePicker label="Find a note to introduce this vault" onChoose={onChoose} />
    </Leaf>
  );
}
