export const title = "Vault invalidation bridge";

const stream = (v) => {
  if (v.link === "stopped") return "Stopped";
  if (v.link === "open") {
    const inFlight = [v.qIdx > 0 && "index", v.qVal > 0 && "validation"].filter(Boolean);
    return inFlight.length ? `Stream open, ${inFlight.join(" + ")} event in flight` : "Stream open";
  }
  if (v.pristine) return "First connect";
  const where = v.link === "down" ? "Down, reopening in 3 s" : "Reconnecting";
  return v.connected ? where : `${where} (never opened)`;
};

const index = (v) => (!v.win ? "No window" : v.pending ? "Window, refetch pending" : "Window open");

export const state = (v) => ({
  Stream: stream(v),
  Index: index(v),
  Graph: v.gTimer ? "Graph refresh due" : "Graph idle",
});

const labels = {
  ServerChangesIndex: "the server changes the index",
  ServerChangesValidation: "the server changes validation",
  ClientGetsIndexEvent: "an index event arrives",
  ClientGetsValidationEvent: "a validation event arrives",
  IndexWindowCloses: "the 750 ms window closes",
  GraphTimerFires: "the 5 s graph timer fires",
  StreamBreaks: "the connection drops",
  StreamRefused: "the server refuses the stream",
  ReopenTimerFires: "the 3 s reopen timer fires",
  Unmount: "the app unmounts the bridge",
};

export const step = (action, from) => {
  if (action === "StreamOpens") return from.connected ? "the stream reopens [refresh all]" : "the stream opens [no refresh]";
  if (action === "IndexWindowCloses") return from.pending ? "the 750 ms window closes [refetch]" : "the 750 ms window closes";
  return labels[action] ?? action;
};
