// Plain-English chart for NoteTabs.tla (useNoteTabs vault-load race).
const has = (set, x) => set.includes(x);
const pages = (set) => set.filter((x) => x !== "a");

export const title = "Notes tabs while the vault name loads";

export const state = (v) => {
  if (v.phase === "loading")
    return v.touched ? "Vault loading, you used a tab command" : "Vault loading, no tab command yet";
  if (v.phase === "dropped") return "Vault name gone after loading";
  const lostPage = pages(v.lost).length > 0;
  const backPage = pages(v.revived).length > 0;
  if (lostPage && backPage) return "Loaded, your page replaced by one you left";
  if (lostPage) return "Loaded, the page you had open is gone";
  if (backPage) return "Loaded, a page you left is back";
  if (has(v.lost, "a")) return "Loaded, the note tab you had open is gone";
  if (has(v.revived, "a")) return "Loaded, a note you closed is back";
  return "Loaded";
};

export const group = (v) => (v.phase === "loaded" ? "Loaded" : "Waiting");
export const colors = { Waiting: "blue", Loaded: "teal" };

const where = (url) => (url === "home" ? "Home" : url === "a" ? "the note" : "a view");

export const step = (action, from, to) => {
  if (action === "TheVaultLoads") return "the vault name arrives";
  if (action === "TheVaultGoesAway") return "the vault name goes away";
  if (action === "TheVaultComesBack") return "the vault name comes back";
  if (from.phase === "loaded") return "you keep using the tabs";
  switch (action) {
    case "YouOpenTheNote":
      return "you open the note";
    case "YouOpenTheNoteBeside":
      return "you open the note beside";
    case "YouOpenAPage":
      return "you open a view";
    case "YouCloseATab":
      return "you close a tab";
    case "YouSwitchTabs":
      return `you click the ${to.url === "home" ? "Home" : "other"} tab`;
    case "TheURLChangesElsewhere":
      return `Back or a link goes to ${where(to.url)}`;
    default:
      return action;
  }
};
