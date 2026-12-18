import { QueryClient } from "@tanstack/react-query";
import type { ReleaseManifest } from "./e2e.mjs";

export type Account = {
  email: string;
  login: string;
  linked: boolean;
  chatAvailable: boolean;
  e2e?: boolean;
  bundleDigest?: string;
  releaseVerifierPubKey?: string;
};

export type Repository = { id: number; path: string; private: boolean; defaultBranch: string };

export type Vault = { id: string; name: string; path: string; branch: string; chat: boolean };

export type Status = {
  generation: number;
  revision: string;
  stale?: boolean;
  reason?: string;
  ready?: boolean;
  manifest?: ReleaseManifest;
};

export type Note = { handle: string; path: string };

const NOTE_HANDLE = /^n_[0-9a-f]{32}_([0-9a-f]{32})$/;

export function stableHandle(handle: string): string {
  const match = NOTE_HANDLE.exec(handle);

  return match ? "s_" + match[1] : handle;
}

export const client = new QueryClient({
  defaultOptions: {
    mutations: { gcTime: 0, networkMode: "always" },
    queries: { networkMode: "always", retry: false, gcTime: 0, refetchOnWindowFocus: false },
  },
});

export class Failure extends Error {
  constructor(readonly status: number) {
    super(
      status === 403 || status === 404
        ? "Access is unavailable. Check your GitHub permissions."
        : status === 409
          ? "The vault changed. Please try again."
          : status === 429
            ? "Too many requests. Try again shortly."
            : status === 503
              ? "Service temporarily unavailable. Try again shortly."
              : "Request failed. Please try again.",
    );
  }
}

export const vaultPath = (id: string) => "/vaults/" + encodeURIComponent(id);

export function post(data: Record<string, string | number | boolean>): RequestInit {
  return {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(data),
  };
}

export async function api<T>(
  path: string,
  signal?: AbortSignal,
  body?: Record<string, string | number | boolean>,
): Promise<T> {
  const response = await fetch("/api" + path, {
    signal,
    cache: "no-store",
    mode: "same-origin",
    redirect: "error",
    ...(body && post(body)),
  });

  signal?.throwIfAborted();

  if (response.status === 401) {
    void client.cancelQueries({ predicate: (query) => query.queryKey[0] !== "me" });
    client.removeQueries({ predicate: (query) => query.queryKey[0] !== "me" });

    if (path !== "/me") {
      void client.cancelQueries({ queryKey: ["me"] });
      client.setQueryData(["me"], null);
    }
  }

  if (!response.ok) throw new Failure(response.status);

  return response.json();
}

export async function apiJSON<T, TBody = unknown>(
  path: string,
  body: TBody,
  signal?: AbortSignal,
  credentials: RequestCredentials = "same-origin",
): Promise<T> {
  const response = await fetch("/api" + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
    cache: "no-store",
    credentials,
    mode: "same-origin",
    redirect: "error",
  });

  signal?.throwIfAborted();

  if (response.status === 401) {
    void client.cancelQueries({ predicate: (query) => query.queryKey[0] !== "me" });
    client.removeQueries({ predicate: (query) => query.queryKey[0] !== "me" });
    void client.cancelQueries({ queryKey: ["me"] });
    client.setQueryData(["me"], null);
  }

  if (!response.ok) throw new Failure(response.status);

  return response.json();
}
