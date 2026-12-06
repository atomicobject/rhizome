export const title = "Note tab pane stack (usePaneStack + NoteTab)";
const panesOf = (v) => Object.values(v.stack).map((id) => v.pane[id]);
const crumb = (p, i) => {
  const name = p.t === "none" ? "" : p.t === "N" ? (i === 0 ? "Note" : "Note again") : `#${p.t}`;
  // The old code cleared a deleted pane's target; the fixed machine keeps it.
  if (p.e !== "deleted") return name;
  return name ? `${name} deleted` : i === 0 ? "deleted note" : "deleted";
};
export const state = (v) => {
  const panes = panesOf(v);
  const top = panes[panes.length - 1];
  // Under a deleted root the tab opens no new pane, so the top pane's read status is not split out.
  const rootGone = panes[0].e === "deleted" && panes.length > 1;
  const pending = !rootGone && top.e !== "deleted" && (top.l || top.e === "failed");
  return panes.map(crumb).join(" › ") + (pending ? " (loading or failed)" : "");
};
export const group = (v) => (v.processed === v.url ? "caught up with URL" : "URL change pending");
export const colors = { "caught up with URL": "teal", "URL change pending": "orange" };
const names = {
  ReadSucceeds: "the read returns",
  ReadFails: "the read fails",
  NodeDeleted: "the node is deleted on disk",
  UserRetries: "you press Retry",
  NoteChangesOnDisk: "the file changes on disk",
  IndexAdvances: "the index advances",
  IndexRetries: "the index retries a failed pane",
  SessionChanges: "the edit session changes",
  NodeMoves: "the node moves to another file",
};
export const step = (action, from, to) => {
  if (action === "UrlChanges") return to.url === "N" ? "you go back to the bare note" : `you go to #${to.url}`;
  if (action === "SyncToUrl") {
    const before = Object.values(from.stack).length;
    const after = Object.values(to.stack).length;
    if (after < before) return "the tab closes panes to match the URL";
    if (after > before) return `the tab opens #${to.url} from the URL`;
    return "the tab follows the URL";
  }
  return names[action] ?? action;
};
