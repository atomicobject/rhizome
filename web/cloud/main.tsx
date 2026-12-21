import { QueryClientProvider, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { ArrowRight, ChevronDown, Contrast, LibraryBig, LogOut } from "lucide-react";
import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import logo from "../../docs/brand/rhizome-wordmark-reversed.svg";
import { AppearanceControls } from "../src/components/AppearanceMenu";
import { FinderPalette, IS_MAC } from "../src/components/FinderPalette";
import { ICON } from "../src/components/WorkspaceHomeParts";
import { applyStored } from "../src/lib/appearance";
import { api, client, Failure, post, type Account, type Vault } from "./api";
import { ErrorNotice, Menu, Sheet, useShortcut } from "./parts";
import { Library, AddVault, RemoveVault } from "./Vaults";
import { Reader } from "./Reader";
import "../src/base.css";
import "../src/note-page.css";
import "../src/changes.css";
import "../src/atlas.css";
import "../src/type-detail.css";
import "../src/configured-view.css";
import "../src/workbench.css";
import "../src/panel-resize.css";
import "../src/notes-shell.css";
import "../src/notes-rail.css";
import "../src/ledger.css";
import "../src/workspace-home.css";
import "../src/note-reader.css";
import "../src/explorer-graph.css";
import "../src/finder.css";
import "../src/compact-content.css";
import { SidebarToggle } from "../src/components/WorkbenchSidebar";
import "./cloud.css";
import "./reader.css";
import "./browse.css";

function Switcher({
  vaults,
  active,
  close,
  open,
  add,
}: {
  vaults: Vault[];
  active?: Vault;
  close: () => void;
  open: (vault: Vault) => void;
  add: () => void;
}) {
  async function find(query: string) {
    const q = query.toLowerCase().trim();

    const choices = vaults
      .map((v) => ({
        id: "vault-" + v.id,
        vault: v,
        title: v.name,
        path: v.path,
        detail: (v === active ? "Current · " : "") + v.branch,
      }))
      .sort((a, b) => Number(a.vault === active) - Number(b.vault === active));

    return [
      ...choices,
      { id: "add", title: "Add vault…", path: "GitHub", detail: "", vault: null },
    ].flatMap((item) => {
      const ranges = (s: string) => {
        const start = s.toLowerCase().indexOf(q);

        return !q || start < 0 ? [] : [[start, start + q.length]];
      };

      const titleMatches = ranges(item.title),
        pathMatches = ranges(item.path);

      if (q && !titleMatches.length && !pathMatches.length && !ranges(item.detail).length)
        return [];

      return [{ ...item, kind: "note" as const, titleMatches, pathMatches }];
    });
  }

  return (
    <FinderPalette
      open
      label="Switch vault"
      placeholder="Switch vault…"
      search={find}
      recentHeading="My vaults"
      emptyText={() => "No matching vaults."}
      hue={(item) => (item.vault ? "var(--wh-tone-0)" : "var(--text-faint)")}
      onOpen={(item) => (item.vault ? open(item.vault) : add())}
      onClose={close}
    />
  );
}

function SignIn({ account }: { account?: Account | null }) {
  return (
    <main className="login">
      <LibraryBig strokeWidth={1.4} size={34} />
      <h2>{account ? "Link your GitHub account" : "Sign in to Rhizome Cloud"}</h2>
      <p>
        {account
          ? "Choose GitHub repositories to read and search as vaults."
          : "Use your Atomic Object Google account to continue."}
      </p>
      <a className="button button--primary" href={account ? "/auth/github" : "/auth/google"}>
        {account ? "Link GitHub" : "Continue with Google"} <ArrowRight />
      </a>
    </main>
  );
}

type Overlay = { kind: "switch" | "add" | "appearance" } | { kind: "remove"; vault: Vault } | null;

function Cloud() {
  const me = useQuery({
    queryKey: ["me"],
    refetchOnWindowFocus: true,
    queryFn: async ({ signal }) => {
      try {
        return await api<Account>("/me", signal);
      } catch (error) {
        if (error instanceof Failure && error.status === 401) return null;
        throw error;
      }
    },
  });

  return <Session key={JSON.stringify([me.data?.email, me.data?.login])} me={me} />;
}

function Session({ me }: { me: UseQueryResult<Account | null> }) {
  const [activeId, select] = useState<string | null>(null);
  const [readerReady, setReaderReady] = useState(false);
  const [overlay, show] = useState<Overlay>(null);
  const [logout, setLogout] = useState<"pending" | "failed" | null>(null);

  const account = me.data;
  const listKey = ["vaults", account?.email, account?.login];

  const list = useQuery({
    queryKey: listKey,
    enabled: !!account?.linked && !logout,
    queryFn: ({ signal }) => api<{ vaults: Vault[] }>("/vaults", signal),
  });

  const vaults = list.data?.vaults ?? [];
  const active = vaults.find((v) => v.id === activeId);

  const [visit] = useState(() => crypto.randomUUID());
  useEffect(() => {
    function pop(event: PopStateEvent) {
      if (event.state?.rhizomeOverlay) return;
      select(event.state?.visit === visit ? event.state.vault : null);
      show(null);
    }

    window.addEventListener("popstate", pop);

    return () => window.removeEventListener("popstate", pop);
  }, [visit]);

  function open(vault?: Vault) {
    const nextId = vault?.id ?? null;

    if (nextId !== activeId) window.history.pushState({ visit, vault: nextId }, "", location.href);
    select(nextId);
    show(null);
  }

  function save(vault: Vault) {
    client.setQueryData<{ vaults: Vault[] }>(listKey, (old) => ({
      vaults: [vault, ...(old?.vaults ?? []).filter((v) => v.id !== vault.id)],
    }));
  }

  function remove(vault: Vault) {
    client.setQueryData(listKey, { vaults: vaults.filter((v) => v.id !== vault.id) });
    open();
  }

  async function signOut() {
    setLogout("pending");
    open();
    void client.cancelQueries({ predicate: (query) => query.queryKey[0] !== "me" });
    client.removeQueries({ predicate: (query) => query.queryKey[0] !== "me" });

    try {
      const result = await fetch("/auth/logout", {
        ...post({}),
        mode: "same-origin",
        redirect: "manual",
      });

      if (result.type !== "opaqueredirect" && !result.ok && result.status !== 401)
        throw new Failure(result.status);
      window.location.replace("/");
    } catch {
      setLogout("failed");
    }
  }

  const ready = me.isSuccess && account?.linked && list.isSuccess;
  useShortcut("o", () => {
    if (ready) show({ kind: "switch" });
  });

  if (logout)
    return (
      <main className="login">
        {logout === "pending" ? (
          "Signing out…"
        ) : (
          <>
            <p>Sign out failed.</p>
            <button className="button" onClick={signOut}>
              Try again
            </button>
          </>
        )}
      </main>
    );
  const error = me.error || (account?.linked && list.error);
  const close = () => show(null);

  return (
    <>
      <header className="chrome">
        <div className="bar">
          {active && ready && readerReady && <SidebarToggle />}
          <button className="brand" aria-label="Rhizome Cloud home" onClick={() => open()}>
            <img src={logo} alt="Rhizome" />
            <span>Cloud</span>
          </button>
          {ready && (
            <button
              className="switch"
              aria-label="Switch vault"
              onClick={() => show({ kind: "switch" })}
            >
              <LibraryBig {...ICON} />
              <span>{active?.name || "Switch vault"}</span>
              <kbd>{IS_MAC ? "⌘O" : "Ctrl+O"}</kbd>
            </button>
          )}
          {account && (
            <Menu
              label="Account"
              trigger={
                <>
                  <span className="avatar">{account.email.slice(0, 2).toUpperCase()}</span>
                  <span className="username">{account.login || account.email}</span>
                  <ChevronDown {...ICON} size={14} />
                </>
              }
            >
              <div className="identity">
                <strong>{account.email}</strong>
                {account.linked && "GitHub · @" + account.login}
              </div>
              <button onClick={() => show({ kind: "appearance" })}>
                <Contrast {...ICON} />
                Appearance
              </button>
              <button onClick={signOut}>
                <LogOut {...ICON} />
                Sign out
              </button>
            </Menu>
          )}
        </div>
      </header>
      <div className={"workspace-home cloud" + (active ? " reading" : "")}>
        {error ? (
          <main className="login">
            {me.error instanceof Failure && me.error.status === 403 ? (
              <>
                <p role="alert">Sign in with an Atomic Object account.</p>
                <button className="button" onClick={signOut}>
                  Sign out
                </button>
              </>
            ) : (
              <ErrorNotice error={error} />
            )}
            <button className="button" onClick={() => window.location.reload()}>
              Retry
            </button>
          </main>
        ) : me.isPending || (account?.linked && list.isPending) ? (
          <p className="empty">Loading…</p>
        ) : !account?.linked ? (
          <SignIn account={account} />
        ) : active ? (
          <Reader
            key={active.id}
            vault={active}
            back={() => open()}
            save={save}
            chatAvailable={account.chatAvailable}
            releaseVerifierPubKey={account.releaseVerifierPubKey}
            onReadyChange={setReaderReady}
          />
        ) : (
          <Library
            vaults={vaults}
            open={open}
            add={() => show({ kind: "add" })}
            remove={(v) => show({ kind: "remove", vault: v })}
          />
        )}
        {account && overlay?.kind === "appearance" && (
          <Sheet title="Display settings" close={close}>
            <AppearanceControls />
          </Sheet>
        )}
        {ready && overlay?.kind === "switch" && (
          <Switcher
            vaults={vaults}
            active={active}
            close={() => show((current) => (current?.kind === "switch" ? null : current))}
            open={open}
            add={() => show({ kind: "add" })}
          />
        )}
        {ready && overlay?.kind === "add" && (
          <AddVault
            vaults={vaults}
            close={close}
            add={(v) => {
              save(v);
              open(v);
            }}
            open={open}
          />
        )}
        {ready && overlay?.kind === "remove" && (
          <RemoveVault vault={overlay.vault} close={close} remove={remove} />
        )}
      </div>
    </>
  );
}

window.addEventListener("pageshow", (event) => {
  if (event.persisted) window.location.reload();
});

applyStored();

const root = document.getElementById("root");

if (root)
  createRoot(root).render(
    <QueryClientProvider client={client}>
      <Cloud />
    </QueryClientProvider>,
  );
