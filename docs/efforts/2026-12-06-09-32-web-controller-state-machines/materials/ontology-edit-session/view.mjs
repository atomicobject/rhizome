const seq = (s) => (Array.isArray(s) ? s : Object.values(s || {}));
const head = (v) => seq(v.c.queue)[0];
const has = (set, x) => seq(set).includes(x);

const heldSaveDoomed = (v) => {
  const p = v.c.pend;
  if (!p.has || p.exp === 0) return false;
  const receipt = seq(v.s.crc).some(
    (x) => x.req === p.req && x.sid === p.sid && x.exp === p.exp && x.ops === p.snap,
  );
  const sess = seq(v.s.sess)[p.sid - 1];
  const fits = sess.live ? sess.rev === p.exp : Math.max(1, p.srev) === p.exp;
  return !receipt && !fits;
};

const newestHidden = (v) => {
  const j = head(v);
  const restoring = j && j.k === "restore";
  const n = v.g.newest;
  if (restoring || n === 0 || has(v.g.refused, n) || has(v.g.discarded, n)) return false;
  return (v.c.vis !== 0 ? v.c.vis : v.s.disk) !== n;
};

const broken = (v) =>
  [
    v.g.adoptBad && "Saved without the typed edit",
    v.g.stale && "an edit was refused for a stale revision",
    heldSaveDoomed(v) && "the held Save can never succeed",
    newestHidden(v) && "your newest edit is hidden",
  ].filter(Boolean);

const base = (v) => {
  const j = head(v);
  if (j) {
    return {
      stage: "Staging an edit",
      commit: "Saving",
      discard: "Discarding",
      restore: "Restoring after a reload",
    }[j.k];
  }
  if (v.c.sid === 0) return v.c.lop !== 0 ? "Edits backed up but not shown" : "Nothing staged";
  if (v.c.pend.has) return "Save failed, held for retry";
  if (v.c.tdirty) return "Edits staged, server behind";
  return "Edits staged";
};

export const state = (v) => {
  const tags = broken(v);
  return tags.length ? `${base(v)}: ${tags.join(" and ")}` : base(v);
};

export const group = (v) => {
  const j = head(v);
  return j ? { stage: "Staging", commit: "Saving", discard: "Discarding", restore: "Reloading" }[j.k] : "Idle";
};

export const colors = {
  Idle: "blue",
  Staging: "teal",
  Saving: "orange",
  Discarding: "tan",
  Reloading: "purple",
};

export const title = "Ontology edit session: bug paths";

const kindWords = {
  create: "new session",
  stage: "edit",
  commit: "Save",
  preview: "session read",
  delete: "delete",
};

export const step = (action, from, to) => {
  const reply = from.net.st === "done" ? from.net.resp : null;
  const kind = kindWords[from.net.req.k] || "request";
  switch (action) {
    case "UserEdits":
      return from.c.discards > 0 ? "you edit [during Discard: refused]" : "you edit";
    case "UserSaves":
      return "you press Save";
    case "UserDiscards":
      return "you press Discard";
    case "UserReloads":
      return "you reload the page";
    case "ServerRestarts":
      return "the server restarts";
    case "StageRuns":
      return "the edit is sent";
    case "StageReplies":
      if (reply && reply.ok) return "the server accepts the edit";
      if (head(to) && head(to).step === "await2") return "the edit is resent with a snapshot";
      if (reply) return "the edit is refused and rolled back";
      return "the edit's request fails";
    case "CommitRuns":
      return from.c.tdirty && !from.c.pend.has ? "Save sends unsent edits first" : "Save is sent";
    case "CommitFlushReplies":
      return reply && reply.ok ? "Save is sent" : "Save fails";
    case "CommitReplies":
      return reply && reply.ok ? "Save succeeds" : "Save fails";
    case "DiscardRuns":
      return "Discard is sent";
    case "DiscardFinishes":
      return "Discard finishes";
    case "RestoreRuns":
      return from.c.pend.has ? "the restore resends the held Save" : "the restore reads the session";
    case "RestoreReplies":
      return reply && reply.ok ? "the restore succeeds" : "the restore fails";
    case "ServerHandles":
      return to.net.resp.code === "revision"
        ? `the server refuses the ${kind}: stale revision`
        : `the server applies the ${kind}`;
    case "RequestDropped":
      return `the ${kind} never reaches the server`;
    case "ResponseLost":
      return `the ${kind} lands but its reply is lost`;
    case "OrphanLands":
      return "the old page's request lands";
    case "OrphanLost":
      return "the old page's request is lost";
    case "Settled":
      return null;
    default:
      return action;
  }
};
