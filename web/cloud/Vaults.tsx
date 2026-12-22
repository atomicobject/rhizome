import { useMutation, useQuery } from "@tanstack/react-query";
import {
  AlignJustify,
  BookMarked,
  Check,
  ChevronRight,
  Eye,
  GitBranch,
  Globe,
  LockKeyhole,
  Minus,
  Plus,
  Rows3,
} from "lucide-react";
import { useState } from "react";
import { createPortal } from "react-dom";
import { ViewHeader, useViewHeaderSlotRefs } from "../src/components/ConfiguredViewHeader";
import { Empty, Ledger, Row, sectionStatus, type LedgerColumn } from "../src/components/ledger";
import { api, vaultPath, type Repository, type Vault } from "./api";
import { ErrorNotice, Filter, ICON, Menu, Sheet, TextButton } from "./parts";

type Choose = (v: Vault) => void;

const VAULT_COLUMNS: LedgerColumn[] = [
  { label: "Vault" },
  { label: "Branch", width: "minmax(0, 210px)" },
  { name: "Options", width: "28px", align: "end" },
];

const REPOSITORY_COLUMNS: LedgerColumn[] = [{}, { width: "auto", align: "end" }];

export function Library({
  vaults,
  open,
  add,
  remove,
}: {
  vaults: Vault[];
  open: Choose;
  add: () => void;
  remove: Choose;
}) {
  const { slots, toolsRef } = useViewHeaderSlotRefs();
  const [query, search] = useState("");
  const [compact, density] = useState(false);
  const [sort, order] = useState("name");

  const matches = vaults.filter((v) =>
    (v.name + " " + v.path + " " + v.branch).toLowerCase().includes(query.trim().toLowerCase()),
  );

  matches.sort((a, b) =>
    sort === "name" ? a.name.localeCompare(b.name) : a.path.localeCompare(b.path),
  );

  return (
    <>
      <ViewHeader title="My vaults" count={vaults.length} toolsRef={toolsRef} />
      {slots.tools &&
        createPortal(
          <button className="button button--primary" onClick={add}>
            <Plus />
            Add vault
          </button>,
          slots.tools,
        )}
      <main className="library">
        {vaults.length > 0 && (
          <div className="line filters">
            <Filter value={query} change={search} placeholder="Find a vault" />
            <select aria-label="Sort vaults" value={sort} onChange={(e) => order(e.target.value)}>
              <option value="name">Name</option>
              <option value="path">Repository</option>
            </select>
            <div className="segmented" role="group" aria-label="Row density">
              <button
                aria-label="Comfortable"
                aria-pressed={!compact}
                onClick={() => density(false)}
              >
                <Rows3 {...ICON} />
              </button>
              <button aria-label="Compact" aria-pressed={compact} onClick={() => density(true)}>
                <AlignJustify {...ICON} />
              </button>
            </div>
          </div>
        )}
        <Ledger label="Vaults" columns={vaults.length ? VAULT_COLUMNS : [{}]}>
          {matches.map((v) => (
            <Row
              key={v.id}
              id={v.id}
              mark={<BookMarked {...ICON} className={"tone-" + (v.id.charCodeAt(0) % 5)} />}
              title={v.name}
              detail={!compact && v.path}
              onOpen={() => open(v)}
            >
              <span className="branch" title={v.branch}>
                <GitBranch {...ICON} size={14} />
                <span>{v.branch}</span>
              </span>
              <Menu label={"Options for " + v.name}>
                <button onClick={() => remove(v)}>
                  <Minus {...ICON} />
                  Remove from list
                </button>
              </Menu>
            </Row>
          ))}
          {!vaults.length ? (
            <Empty title="Add your first vault">
              Choose a GitHub repository and branch to read here.
            </Empty>
          ) : (
            !matches.length && (
              <Empty title="No vaults match your search.">
                <TextButton onClick={() => search("")}>Clear search</TextButton>
              </Empty>
            )
          )}
        </Ledger>
      </main>
    </>
  );
}

export function RemoveVault({
  vault,
  close,
  remove,
}: {
  vault: Vault;
  close: () => void;
  remove: Choose;
}) {
  const action = useMutation({
    mutationFn: () => api(vaultPath(vault.id) + "/remove", undefined, {}),
    onSuccess: () => remove(vault),
  });

  return (
    <Sheet title="Remove from My vaults?" close={action.isPending ? undefined : close}>
      <p>
        This removes <strong>{vault.name}</strong> from your list only. The GitHub repository and
        other readers’ lists stay unchanged.
      </p>
      <ErrorNotice error={action.error} />
      <div className="actions">
        <button className="button" disabled={action.isPending} onClick={close}>
          Cancel
        </button>
        <button
          className="button button--primary"
          disabled={action.isPending}
          onClick={() => action.mutate()}
        >
          Remove from list
        </button>
      </div>
    </Sheet>
  );
}

export function AddVault({
  vaults,
  close,
  add,
  open,
}: {
  vaults: Vault[];
  close: () => void;
  add: Choose;
  open: Choose;
}) {
  const [repo, pick] = useState<Repository | null>(null);
  const [owner, filter] = useState("");
  const [query, search] = useState("");
  const [branch, choose] = useState("");
  const [name, rename] = useState("");

  const repos = useQuery({
    queryKey: ["repositories"],
    queryFn: ({ signal }) => api<{ repositories: Repository[] }>("/repositories", signal),
  });

  const branches = useQuery({
    queryKey: ["branches", repo?.id],
    enabled: !!repo,
    queryFn: ({ signal }) =>
      api<{ branches: string[] }>("/repositories/" + repo?.id + "/branches", signal),
  });

  const submit = useMutation({
    mutationFn: (repoId: number) =>
      api<Vault>("/vaults", undefined, { repoId, branch, name: name.trim() }),
    onSuccess: add,
  });

  const options = repos.data?.repositories ?? [];
  const owners = new Set(options.map((r) => r.path.split("/")[0]));

  const matches = options.filter(
    (r) =>
      (!owner || r.path.startsWith(owner + "/")) &&
      r.path.toLowerCase().includes(query.trim().toLowerCase()),
  );

  const existing = repo && vaults.find((v) => v.path === repo.path && v.branch === branch);
  const available = branches.data?.branches ?? [];
  const valid = available.includes(branch) && (existing || name.trim());

  function back() {
    pick(null);
    submit.reset();
  }

  return (
    <Sheet title="Add vault" close={submit.isPending ? undefined : close}>
      {!repo ? (
        <>
          <p>Choose a GitHub repository to add to My vaults.</p>
          <div className="line picker">
            <Filter value={query} change={search} placeholder="Search repositories" />
            <select
              aria-label="Repository owner"
              value={owner}
              onChange={(e) => filter(e.target.value)}
            >
              <option value="">All owners</option>
              {[...owners].map((o) => (
                <option key={o}>{o}</option>
              ))}
            </select>
          </div>
          <div className="repo-list">
            <Ledger
              label="Repositories"
              columns={REPOSITORY_COLUMNS}
              status={sectionStatus(repos)}
              what="repositories"
            >
              {matches.map((r) => (
                <Row
                  key={r.id}
                  id={String(r.id)}
                  mark={
                    r.private ? (
                      <LockKeyhole {...ICON} aria-label="Private" aria-hidden={false} />
                    ) : (
                      <Globe {...ICON} aria-label="Public" aria-hidden={false} />
                    )
                  }
                  title={
                    <>
                      <span className="owner">{r.path.split("/")[0]}/</span>
                      {r.path.split("/")[1]}
                    </>
                  }
                  onOpen={() => {
                    pick(r);
                    choose(r.defaultBranch);
                    rename(r.path.split("/")[1]);
                  }}
                >
                  <span className="saved">
                    {vaults.some((v) => v.path === r.path) && (
                      <>
                        <Check {...ICON} /> Added
                      </>
                    )}
                    <ChevronRight {...ICON} />
                  </span>
                </Row>
              ))}
              {!matches.length && (
                <Empty title="No matching repositories.">
                  <TextButton
                    onClick={() => {
                      search("");
                      filter("");
                    }}
                  >
                    Clear filters
                  </TextButton>
                </Empty>
              )}
            </Ledger>
          </div>
          <p className="helper">
            Missing a repository? Check your GitHub permissions and the Rhizome GitHub App’s access.
          </p>
        </>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();

            if (!valid || submit.isPending) return;

            if (existing) open(existing);
            else submit.mutate(repo.id);
          }}
        >
          <div className="repo-choice">
            <BookMarked {...ICON} />
            <strong>{repo.path}</strong>
          </div>
          <label>
            Branch
            <select
              disabled={submit.isPending || !available.length}
              value={branch}
              onChange={(e) => choose(e.target.value)}
            >
              {!available.includes(branch) && (
                <option value={branch} disabled>
                  {branches.isPending
                    ? "Loading branches…"
                    : available.length
                      ? "Choose branch"
                      : "No branches"}
                </option>
              )}
              {available.map((b) => (
                <option value={b} key={b}>
                  {b}
                  {b === repo.defaultBranch ? " (default)" : ""}
                </option>
              ))}
            </select>
          </label>
          {existing ? (
            <p role="status">
              You already added this branch as <strong>{existing.name}</strong>.
            </p>
          ) : (
            <>
              <label>
                Vault name
                <input
                  type="text"
                  maxLength={60}
                  required
                  disabled={submit.isPending}
                  value={name}
                  onChange={(e) => rename(e.target.value)}
                />
              </label>
              <div className="notice">
                <Eye {...ICON} />
                <span>
                  Read-only. Rhizome indexes Markdown on this branch and follows new commits. Your
                  repository stays unchanged.
                </span>
              </div>
            </>
          )}
          <ErrorNotice error={branches.error || submit.error} />
          <div className="actions">
            <button type="button" className="button" disabled={submit.isPending} onClick={back}>
              Back
            </button>
            <button
              type="submit"
              className="button button--primary"
              disabled={!valid || submit.isPending}
            >
              {existing ? "Open vault" : "Add vault"}
            </button>
          </div>
        </form>
      )}
    </Sheet>
  );
}
